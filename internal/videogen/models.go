package videogen

// Model files on the ComfyUI machine, by kind: what the admin screen offers
// in its drop-downs, and what a generator can use. ComfyUI lists each
// folder with GET /models/<folder> (newer versions); older ones only show
// the files as each loader node's choices in /object_info, so that's the
// fallback.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// ModelKind is one kind of model file.
type ModelKind struct {
	ID     string `json:"id"`     // the folder under ComfyUI's models/
	Label  string `json:"label"`  // for people
	Node   string `json:"node"`   // the loader node that lists them
	Input  string `json:"input"`  // its file input
	Custom string `json:"custom"` // the placeholder custom workflows use
}

// ModelKinds are the kinds the admin screen offers.
var ModelKinds = []ModelKind{
	{"checkpoints", "Checkpoints", "CheckpointLoaderSimple", "ckpt_name", "{{model}}"},
	{"diffusion_models", "Diffusion models", "UNETLoader", "unet_name", "{{model}}"},
	{"text_encoders", "Text encoders", "CLIPLoader", "clip_name", "{{text_encoder}}"},
	{"vae", "VAEs", "VAELoader", "vae_name", "{{vae}}"},
	{"loras", "LoRAs", "LoraLoaderModelOnly", "lora_name", "{{lora}}"},
	{"upscale_models", "Upscale models", "UpscaleModelLoader", "model_name", "{{upscale_model}}"},
	{"latent_upscale_models", "Latent upscale models", "LatentUpscaleModelLoader", "model_name", "{{latent_upscale_model}}"},
	{"audio_encoders", "Audio encoders", "AudioEncoderLoader", "audio_encoder_name", "{{audio_encoder}}"},
	{"clip_vision", "CLIP vision", "CLIPVisionLoader", "clip_name", "{{clip_vision}}"},
	{"controlnet", "ControlNets", "ControlNetLoader", "control_net_name", "{{controlnet}}"},
}

// Lora is a LoRA applied to the video model, at a strength (1 = as trained).
type Lora struct {
	Name     string  `json:"name"`
	Strength float64 `json:"strength"`
}

const (
	maxLoras        = 4
	maxUpscaledSide = 3840
)

// checkModels tidies and checks the model settings beyond the main three.
func (c *Config) checkModels() error {
	names := []*string{&c.UpscaleModel, &c.LatentUpscaleModel, &c.AudioEncoder, &c.CLIPVision, &c.ControlNet}
	if len(c.Loras) > maxLoras {
		return fmt.Errorf("at most %d LoRAs", maxLoras)
	}
	loras := c.Loras[:0]
	for _, l := range c.Loras {
		l.Name = strings.TrimSpace(l.Name)
		if l.Name == "" {
			continue
		}
		if l.Strength == 0 {
			l.Strength = 1
		}
		if l.Strength < -4 || l.Strength > 4 || math.IsNaN(l.Strength) {
			return errors.New("LoRA strengths must be between -4 and 4")
		}
		loras = append(loras, l)
	}
	c.Loras = loras
	for i := range c.Loras {
		names = append(names, &c.Loras[i].Name)
	}
	for _, s := range names {
		*s = strings.TrimSpace(*s)
		if len(*s) > 255 || strings.ContainsAny(*s, "\x00\n\r") {
			return errors.New("model file names must be single lines of at most 255 characters")
		}
	}
	switch {
	case c.UpscaleModel == "":
		c.UpscaleFactor = 0
	case c.UpscaleFactor == 0:
		c.UpscaleFactor = 2
	case c.UpscaleFactor < 1.25 || c.UpscaleFactor > 4:
		return errors.New("the upscale factor must be between 1.25 and 4")
	}
	if c.UpscaleModel != "" && float64(max(c.Width, c.Height))*c.UpscaleFactor > maxUpscaledSide {
		return fmt.Errorf("upscaled, clips would be wider than %d pixels: lower the factor or the size", maxUpscaledSide)
	}
	return nil
}

// upscaled is a clip's size after the upscale step (even numbers, as video
// encoders want).
func (c *Config) upscaled(w, h int) (int, int) {
	if c.UpscaleModel == "" {
		return w, h
	}
	even := func(v float64) int { return int(v/2+0.5) * 2 }
	return even(float64(w) * c.UpscaleFactor), even(float64(h) * c.UpscaleFactor)
}

// files lists the model files a generator uses, by kind, for checking.
func (c *Config) files() [][2]string {
	var out [][2]string
	add := func(kind, name string) {
		if name != "" {
			out = append(out, [2]string{kind, name})
		}
	}
	switch c.Preset {
	case PresetLTX:
		add("checkpoints", c.Model)
	case PresetWan22:
		add("diffusion_models", c.Model)
	}
	add("checkpoints", c.Checkpoint)
	if c.Preset == PresetCustom {
		add("model", c.Model) // a checkpoint or a diffusion model
	}
	add("text_encoders", c.TextEncoder)
	add("vae", c.VAE)
	for _, l := range c.Loras {
		add("loras", l.Name)
	}
	add("upscale_models", c.UpscaleModel)
	if c.Preset == PresetCustom {
		add("latent_upscale_models", c.LatentUpscaleModel)
		add("audio_encoders", c.AudioEncoder)
		add("clip_vision", c.CLIPVision)
		add("controlnet", c.ControlNet)
	}
	return out
}

// ListModels lists the model files on the ComfyUI machine by kind (the
// kinds it has a folder or loader for).
func (c *Client) ListModels(ctx context.Context) (map[string][]string, error) {
	var folders []string
	if err := c.do(ctx, http.MethodGet, "/models", "", nil, &folders); err == nil && len(folders) > 0 {
		have := map[string]bool{}
		for _, f := range folders {
			have[f] = true
		}
		out := map[string][]string{}
		for _, k := range ModelKinds {
			if !have[k.ID] {
				continue
			}
			var files []string
			if err := c.do(ctx, http.MethodGet, "/models/"+url.PathEscape(k.ID), "", nil, &files); err != nil {
				if ctx.Err() != nil {
					return nil, err
				}
				continue
			}
			out[k.ID] = sortedFiles(files)
		}
		return out, nil
	} else if ctx.Err() != nil {
		return nil, err
	}
	// Older ComfyUI: the loaders' choices.
	info := map[string]json.RawMessage{}
	if err := c.do(ctx, http.MethodGet, "/object_info", "", nil, &info); err != nil {
		return nil, err
	}
	return modelsFromInfo(info), nil
}

func modelsFromInfo(info map[string]json.RawMessage) map[string][]string {
	out := map[string][]string{}
	for _, k := range ModelKinds {
		if raw, ok := info[k.Node]; ok {
			out[k.ID] = sortedFiles(choices(raw, k.Input))
		}
	}
	return out
}

func sortedFiles(files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		if f != "" && f != "None" && !strings.HasSuffix(f, "/") {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// modelChain applies the LoRAs to a model output, using node ids from
// first up, and returns the last model output.
func (c *Config) modelChain(w Workflow, model []any, first int) []any {
	for i, l := range c.Loras {
		id := fmt.Sprint(first + i)
		w[id] = Node{"LoraLoaderModelOnly", map[string]any{"model": model, "lora_name": l.Name, "strength_model": l.Strength}}
		model = link(id, 0)
	}
	return model
}

// upscaleStep adds the upscale model after the decoded frames, and returns
// the node whose frames are saved.
func (c *Config) upscaleStep(w Workflow, frames string, j Job) string {
	if c.UpscaleModel == "" {
		return frames
	}
	uw, uh := c.upscaled(j.Width, j.Height)
	w["40"] = Node{"UpscaleModelLoader", map[string]any{"model_name": c.UpscaleModel}}
	w["41"] = Node{"ImageUpscaleWithModel", map[string]any{"upscale_model": link("40", 0), "image": link(frames, 0)}}
	w["42"] = Node{"ImageScale", map[string]any{"image": link("41", 0), "upscale_method": "lanczos", "width": uw, "height": uh, "crop": "disabled"}}
	return "42"
}

// extraNodes are the nodes the LoRA and upscale settings add.
func (c *Config) extraNodes() []string {
	var out []string
	if c.Checkpoint != "" {
		out = append(out, "CheckpointLoaderSimple")
	}
	if len(c.Loras) > 0 {
		out = append(out, "LoraLoaderModelOnly")
	}
	if c.UpscaleModel != "" {
		out = append(out, "UpscaleModelLoader", "ImageUpscaleWithModel", "ImageScale")
	}
	return out
}
