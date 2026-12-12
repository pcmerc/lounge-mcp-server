package videogen

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Workflow is a ComfyUI prompt in API format: node id → {class_type, inputs}.
// A link to another node's output is [node id, output index].
type Workflow map[string]Node

type Node struct {
	ClassType string         `json:"class_type"`
	Inputs    map[string]any `json:"inputs"`
}

func link(id string, out int) []any { return []any{id, out} }

// Job is everything a workflow needs for one clip.
type Job struct {
	Prompt, Negative string
	Image            string // uploaded picture's name on the ComfyUI machine; empty = text to video
	Width, Height    int
	Frames, FPS      int
	Steps            int
	CFG              float64
	Seed             int64
	Prefix           string            // output file name prefix
	Files            map[string]string // model files for custom workflows' placeholders ("{{vae}}" → name)
	Numbers          map[string]any    // more number placeholders ("{{lora_strength}}")
}

// fileJob adds the generator's model files to a job, for custom workflows.
func (c *Config) fileJob(j Job) Job {
	j.Files = map[string]string{"{{checkpoint}}": c.Checkpoint, "{{model}}": c.Model, "{{text_encoder}}": c.TextEncoder, "{{vae}}": c.VAE,
		"{{upscale_model}}": c.UpscaleModel, "{{latent_upscale_model}}": c.LatentUpscaleModel,
		"{{audio_encoder}}": c.AudioEncoder, "{{clip_vision}}": c.CLIPVision, "{{controlnet}}": c.ControlNet, "{{lora}}": ""}
	j.Numbers = map[string]any{"{{lora_strength}}": 1.0, "{{upscale_factor}}": max(1, c.UpscaleFactor)}
	if len(c.Loras) > 0 {
		j.Files["{{lora}}"] = c.Loras[0].Name
		j.Numbers["{{lora_strength}}"] = c.Loras[0].Strength
	}
	return j
}

// buildWorkflow returns the workflow for a job.
func (c *Config) buildWorkflow(j Job) (Workflow, error) {
	switch c.Preset {
	case PresetLTX:
		return c.ltxWorkflow(j), nil
	case PresetWan22:
		return c.wanWorkflow(j), nil
	}
	src := c.Workflow
	if j.Image != "" {
		src = c.ImageWorkflow
	}
	if src == "" {
		if j.Image != "" {
			return nil, errors.New("this generator has no workflow for animating pictures")
		}
		return nil, errors.New("this generator only animates pictures")
	}
	return fillWorkflow(src, c.fileJob(j))
}

// ltxWorkflow follows ComfyUI's LTX-Video example: T5 text encoder,
// LTXVConditioning with the frame rate, LTXVScheduler and SamplerCustom.
// Animating a picture swaps the empty latent for LTXVImgToVideo.
func (c *Config) ltxWorkflow(j Job) Workflow {
	w0 := Workflow{}
	w := Workflow{
		"1": {"CheckpointLoaderSimple", map[string]any{"ckpt_name": c.Model}},
		"2": {"CLIPLoader", map[string]any{"clip_name": c.TextEncoder, "type": "ltxv"}},
		"3": {"CLIPTextEncode", map[string]any{"text": j.Prompt, "clip": link("2", 0)}},
		"4": {"CLIPTextEncode", map[string]any{"text": j.Negative, "clip": link("2", 0)}},
		"7": {"LTXVScheduler", map[string]any{"steps": j.Steps, "max_shift": 2.05, "base_shift": 0.95, "stretch": true, "terminal": 0.1}},
		"8": {"KSamplerSelect", map[string]any{"sampler_name": "euler"}},
		"9": {"SamplerCustom", map[string]any{"model": c.modelChain(w0, link("1", 0), 20), "add_noise": true, "noise_seed": j.Seed, "cfg": j.CFG,
			"positive": link("6", 0), "negative": link("6", 1), "sampler": link("8", 0), "sigmas": link("7", 0)}},
		"13": {"VAEDecode", map[string]any{"samples": link("9", 0), "vae": link("1", 2)}},
	}
	var latent []any
	if j.Image == "" {
		w["5"] = Node{"EmptyLTXVLatentVideo", map[string]any{"width": j.Width, "height": j.Height, "length": j.Frames, "batch_size": 1}}
		w["6"] = Node{"LTXVConditioning", map[string]any{"positive": link("3", 0), "negative": link("4", 0), "frame_rate": float64(j.FPS)}}
		latent = link("5", 0)
	} else {
		w["10"] = Node{"LoadImage", map[string]any{"image": j.Image}}
		w["11"] = Node{"LTXVPreprocess", map[string]any{"image": link("10", 0), "img_compression": 35}}
		w["12"] = Node{"LTXVImgToVideo", map[string]any{"positive": link("3", 0), "negative": link("4", 0), "vae": link("1", 2),
			"image": link("11", 0), "width": j.Width, "height": j.Height, "length": j.Frames, "batch_size": 1, "strength": 1.0}}
		w["6"] = Node{"LTXVConditioning", map[string]any{"positive": link("12", 0), "negative": link("12", 1), "frame_rate": float64(j.FPS)}}
		latent = link("12", 2)
	}
	w["7"].Inputs["latent"] = latent
	w["9"].Inputs["latent_image"] = latent
	for id, n := range w0 {
		w[id] = n
	}
	addSave(w, c.upscaleStep(w, "13", j), j)
	return w
}

// wanWorkflow follows ComfyUI's Wan 2.2 TI2V 5B template: one model does
// both text-to-video and image-to-video; Wan22ImageToVideoLatent takes an
// optional start image.
func (c *Config) wanWorkflow(j Job) Workflow {
	w0 := Workflow{}
	// The model, text encoder and VAE: each from its own file, or from the
	// checkpoint (MODEL, CLIP, VAE outputs) when it has none.
	unet, clip, vae := link("1", 0), link("2", 0), link("3", 0)
	if c.Checkpoint != "" {
		w0["60"] = Node{"CheckpointLoaderSimple", map[string]any{"ckpt_name": c.Checkpoint}}
	}
	if c.Model != "" {
		w0["1"] = Node{"UNETLoader", map[string]any{"unet_name": c.Model, "weight_dtype": "default"}}
	} else {
		unet = link("60", 0)
	}
	if c.TextEncoder != "" {
		w0["2"] = Node{"CLIPLoader", map[string]any{"clip_name": c.TextEncoder, "type": "wan"}}
	} else {
		clip = link("60", 1)
	}
	if c.VAE != "" {
		w0["3"] = Node{"VAELoader", map[string]any{"vae_name": c.VAE}}
	} else {
		vae = link("60", 2)
	}
	latent := map[string]any{"vae": vae, "width": j.Width, "height": j.Height, "length": j.Frames, "batch_size": 1}
	model := c.modelChain(w0, unet, 20)
	w := Workflow{
		"4": {"ModelSamplingSD3", map[string]any{"model": model, "shift": 8.0}},
		"5": {"CLIPTextEncode", map[string]any{"text": j.Prompt, "clip": clip}},
		"6": {"CLIPTextEncode", map[string]any{"text": j.Negative, "clip": clip}},
		"7": {"Wan22ImageToVideoLatent", latent},
		"8": {"KSampler", map[string]any{"model": link("4", 0), "seed": j.Seed, "steps": j.Steps, "cfg": j.CFG,
			"sampler_name": "uni_pc", "scheduler": "simple", "positive": link("5", 0), "negative": link("6", 0),
			"latent_image": link("7", 0), "denoise": 1.0}},
		"9": {"VAEDecode", map[string]any{"samples": link("8", 0), "vae": vae}},
	}
	if j.Image != "" {
		w["10"] = Node{"LoadImage", map[string]any{"image": j.Image}}
		latent["start_image"] = link("10", 0)
	}
	for id, n := range w0 {
		w[id] = n
	}
	addSave(w, c.upscaleStep(w, "9", j), j)
	return w
}

// addSave turns decoded frames into an MP4 with ComfyUI's core video nodes.
func addSave(w Workflow, frames string, j Job) {
	w["50"] = Node{"CreateVideo", map[string]any{"images": link(frames, 0), "fps": float64(j.FPS)}}
	w["51"] = Node{"SaveVideo", map[string]any{"video": link("50", 0), "filename_prefix": j.Prefix, "format": "auto", "codec": "auto"}}
}

// checkWorkflow makes sure a pasted workflow is API format and usable.
func checkWorkflow(src string, needsImage bool) error {
	if len(src) > maxWorkflowLen {
		return errors.New("the workflow is too large")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(src), &raw); err != nil {
		return errors.New("it isn't valid JSON")
	}
	if _, ok := raw["nodes"]; ok {
		if _, ok := raw["links"]; ok {
			return errors.New("that's the editor format; in ComfyUI use Workflow → Export (API) instead")
		}
	}
	if len(raw) == 0 {
		return errors.New("it has no nodes")
	}
	for id, v := range raw {
		var n Node
		if err := json.Unmarshal(v, &n); err != nil || n.ClassType == "" {
			return fmt.Errorf("node %q has no class_type (export it with Workflow → Export (API))", id)
		}
	}
	if !strings.Contains(src, "{{prompt}}") {
		return errors.New(`put "{{prompt}}" where the prompt text goes`)
	}
	if needsImage && !strings.Contains(src, "{{image}}") {
		return errors.New(`put "{{image}}" as the image of a LoadImage node`)
	}
	if !needsImage && strings.Contains(src, "{{image}}") {
		return errors.New(`"{{image}}" belongs in the animate workflow`)
	}
	return nil
}

// fillWorkflow replaces the placeholders in a custom workflow.
func fillWorkflow(src string, j Job) (Workflow, error) {
	var w Workflow
	if err := json.Unmarshal([]byte(src), &w); err != nil {
		return nil, fmt.Errorf("custom workflow: %w", err)
	}
	nums := map[string]any{
		"{{seed}}": j.Seed, "{{width}}": j.Width, "{{height}}": j.Height, "{{frames}}": j.Frames,
		"{{fps}}": j.FPS, "{{steps}}": j.Steps, "{{cfg}}": j.CFG, "{{seconds}}": float64(j.Frames-1) / float64(max(1, j.FPS)),
	}
	for k, v := range j.Numbers {
		nums[k] = v
	}
	pairs := []string{"{{prompt}}", j.Prompt, "{{negative}}", j.Negative, "{{image}}", j.Image, "{{prefix}}", j.Prefix}
	for k, v := range j.Files {
		pairs = append(pairs, k, v)
	}
	text := strings.NewReplacer(pairs...)
	for id, n := range w {
		for k, v := range n.Inputs {
			n.Inputs[k] = fillValue(v, nums, text)
		}
		w[id] = n
	}
	return w, nil
}

func fillValue(v any, nums map[string]any, text *strings.Replacer) any {
	switch t := v.(type) {
	case string:
		if n, ok := nums[strings.TrimSpace(t)]; ok {
			return n
		}
		if strings.Contains(t, "{{") {
			for k, n := range nums { // a number inside longer text
				t = strings.ReplaceAll(t, k, fmt.Sprint(n))
			}
			return text.Replace(t)
		}
		return t
	case []any:
		for i := range t {
			t[i] = fillValue(t[i], nums, text)
		}
		return t
	case map[string]any:
		for k := range t {
			t[k] = fillValue(t[k], nums, text)
		}
		return t
	}
	return v
}

// nodeTypes lists the node classes a workflow uses.
func (w Workflow) nodeTypes() []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range w {
		if !seen[n.ClassType] {
			seen[n.ClassType] = true
			out = append(out, n.ClassType)
		}
	}
	return out
}
