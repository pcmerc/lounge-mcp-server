// Package videogen makes short video clips with ComfyUI, usually running on
// another machine with a big GPU. It submits a workflow through ComfyUI's
// HTTP API (/prompt), waits for it in /history, and downloads the clip from
// /view. Built-in workflows cover LTX-Video (fast) and Wan 2.2 5B (better
// quality); any other model works through a custom workflow exported from
// ComfyUI with "Export (API)".
//
// Start ComfyUI with --listen so other machines can reach it.
package videogen

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mcpserver/internal/netguard"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	KindComfyUI = "comfyui"

	PresetLTX    = "ltxv"     // LTX-Video: fast, good for quick clips
	PresetWan22  = "wan22_5b" // Wan 2.2 TI2V 5B: slower, better motion and detail
	PresetCustom = "custom"   // the admin's own API-format workflow

	MaxClipBytes   = 64 << 20
	maxWorkflowLen = 512 << 10
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Config describes one video generator. Admins manage these in the Lounge.
type Config struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`               // comfyui
	URL      string `json:"url"`                // e.g. http://172.21.5.80:8188
	Username string `json:"username,omitempty"` // basic auth, for ComfyUI behind a proxy
	Password string `json:"password,omitempty"` // never shown to non-admins
	APIKey   string `json:"api_key,omitempty"`  // sent as a bearer token; never shown to non-admins

	Preset string `json:"preset"` // ltxv, wan22_5b or custom

	// Model files on the ComfyUI machine (built-in presets). Empty = the
	// preset's usual file name.
	Model       string `json:"model,omitempty"`        // LTX checkpoint, or the Wan diffusion model
	TextEncoder string `json:"text_encoder,omitempty"` // T5 (LTX) or UMT5 (Wan)
	VAE         string `json:"vae,omitempty"`          // Wan only; LTX's is inside the checkpoint
	// Checkpoint is an all-in-one file (model, text encoder and VAE) from
	// models/checkpoints, for Wan and custom workflows ({{checkpoint}}). With
	// one, Model, TextEncoder and VAE are optional: each one set replaces
	// that part of the checkpoint. (LTX's Model is a checkpoint already.)
	Checkpoint string `json:"checkpoint,omitempty"`

	// Loras are applied to the video model, in order (all workflows; custom
	// ones get the first as {{lora}} and {{lora_strength}}).
	Loras []Lora `json:"loras,omitempty"`
	// UpscaleModel, if set, enlarges every frame after decoding (an ESRGAN-
	// style model from models/upscale_models), to UpscaleFactor × the size.
	UpscaleModel  string  `json:"upscale_model,omitempty"`
	UpscaleFactor float64 `json:"upscale_factor,omitempty"`
	// More files for custom workflows, as {{latent_upscale_model}},
	// {{audio_encoder}}, {{clip_vision}} and {{controlnet}}.
	LatentUpscaleModel string `json:"latent_upscale_model,omitempty"`
	AudioEncoder       string `json:"audio_encoder,omitempty"`
	CLIPVision         string `json:"clip_vision,omitempty"`
	ControlNet         string `json:"controlnet,omitempty"`

	Width   int     `json:"width,omitempty"` // landscape size; portrait swaps them
	Height  int     `json:"height,omitempty"`
	Seconds float64 `json:"seconds,omitempty"` // clip length when none is asked for
	// MaxSeconds is the longest clip people (and bots) may ask for; longer
	// clips take longer, need more GPU memory, and drift beyond what the
	// model was trained on. 0 = 10 seconds (or Seconds, if that's longer).
	MaxSeconds float64 `json:"max_seconds,omitempty"`
	FPS        int     `json:"fps,omitempty"`
	Steps      int     `json:"steps,omitempty"`
	CFG        float64 `json:"cfg,omitempty"`

	NegativePrompt string `json:"negative_prompt,omitempty"`
	PromptPrefix   string `json:"prompt_prefix,omitempty"`

	// Custom workflows, in ComfyUI's API format, with placeholders such as
	// "{{prompt}}" (see Placeholders). ImageWorkflow animates a picture and
	// must use "{{image}}" in a LoadImage node.
	Workflow      string `json:"workflow,omitempty"`
	ImageWorkflow string `json:"image_workflow,omitempty"`

	// FreeMemory unloads the models after each clip so the GPU is free for
	// other work (the next clip loads them again, which is slower).
	FreeMemory bool `json:"free_memory,omitempty"`
	TimeoutSec int  `json:"timeout_seconds,omitempty"` // per clip, including time in ComfyUI's queue; default 900

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Placeholders lists what a custom workflow can use. Text ones are replaced
// inside strings; a string that is exactly a number placeholder becomes a
// number.
var Placeholders = []string{"{{prompt}}", "{{negative}}", "{{image}}", "{{prefix}}",
	"{{seed}}", "{{width}}", "{{height}}", "{{frames}}", "{{fps}}", "{{steps}}", "{{cfg}}", "{{seconds}}",
	"{{checkpoint}}", "{{model}}", "{{text_encoder}}", "{{vae}}", "{{lora}}", "{{lora_strength}}", "{{upscale_model}}", "{{upscale_factor}}",
	"{{latent_upscale_model}}", "{{audio_encoder}}", "{{clip_vision}}", "{{controlnet}}"}

// preset holds a built-in workflow's usual settings.
type preset struct {
	Label                    string
	Model, TextEncoder, VAE  string
	Width, Height, FPS       int
	Seconds                  float64
	Steps                    int
	CFG                      float64
	FrameStep                int // frames must be FrameStep*n + 1
	Negative                 string
	ModelNode, ModelInput    string // where the model list comes from in /object_info
	EncoderNode, EncoderType string
	Nodes                    []string // nodes the workflow needs
}

var presets = map[string]preset{
	PresetLTX: {
		Label: "LTX-Video (fast)", Model: "ltx-video-2b-v0.9.5.safetensors", TextEncoder: "t5xxl_fp16.safetensors",
		Width: 768, Height: 512, FPS: 24, Seconds: 4, Steps: 30, CFG: 3, FrameStep: 8,
		Negative:  "low quality, worst quality, deformed, distorted, disfigured, motion smear, motion artifacts, fused fingers, bad anatomy, weird hand, ugly, blurry, watermark, text",
		ModelNode: "CheckpointLoaderSimple", ModelInput: "ckpt_name", EncoderNode: "CLIPLoader", EncoderType: "ltxv",
		Nodes: []string{"CheckpointLoaderSimple", "CLIPLoader", "CLIPTextEncode", "EmptyLTXVLatentVideo", "LTXVImgToVideo",
			"LTXVPreprocess", "LTXVConditioning", "LTXVScheduler", "KSamplerSelect", "SamplerCustom", "VAEDecode", "LoadImage", "CreateVideo", "SaveVideo"},
	},
	PresetWan22: {
		Label: "Wan 2.2 5B (quality)", Model: "wan2.2_ti2v_5B_fp16.safetensors", TextEncoder: "umt5_xxl_fp8_e4m3fn_scaled.safetensors",
		VAE: "wan2.2_vae.safetensors", Width: 1280, Height: 704, FPS: 24, Seconds: 5, Steps: 20, CFG: 5, FrameStep: 4,
		Negative:  "blurry, low quality, worst quality, static, still image, overexposed, jpeg artifacts, deformed, disfigured, extra fingers, bad hands, bad anatomy, fused fingers, watermark, subtitles, text, cluttered background",
		ModelNode: "UNETLoader", ModelInput: "unet_name", EncoderNode: "CLIPLoader", EncoderType: "wan",
		Nodes: []string{"UNETLoader", "CLIPLoader", "VAELoader", "ModelSamplingSD3", "CLIPTextEncode", "Wan22ImageToVideoLatent",
			"KSampler", "VAEDecode", "LoadImage", "CreateVideo", "SaveVideo"},
	},
}

// Presets lists the built-in workflows with their usual settings, for the
// admin screen.
func Presets() []map[string]any {
	var out []map[string]any
	for _, id := range []string{PresetLTX, PresetWan22} {
		p := presets[id]
		out = append(out, map[string]any{"id": id, "label": p.Label, "model": p.Model, "text_encoder": p.TextEncoder, "vae": p.VAE,
			"width": p.Width, "height": p.Height, "fps": p.FPS, "seconds": p.Seconds, "steps": p.Steps, "cfg": p.CFG,
			"negative_prompt": p.Negative})
	}
	return out
}

// Validate checks the config and fills in defaults.
func (c *Config) Validate() error {
	if err := netguard.CheckURL(c.URL); err != nil {
		return err
	}
	c.Name = strings.TrimSpace(c.Name)
	if !nameRe.MatchString(c.Name) {
		return errors.New("name must be 1-64 letters, digits, '-' or '_'")
	}
	if c.Kind == "" {
		c.Kind = KindComfyUI
	}
	if c.Kind != KindComfyUI {
		return fmt.Errorf("unsupported kind %q (supported: %s)", c.Kind, KindComfyUI)
	}
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("url must look like http://host:8188 (put a username and password in their own fields)")
	}
	c.URL = strings.TrimRight(u.String(), "/")
	if c.Preset == "" {
		c.Preset = PresetLTX
	}
	p, builtin := presets[c.Preset]
	if !builtin && c.Preset != PresetCustom {
		return fmt.Errorf("model must be %s, %s or %s", PresetLTX, PresetWan22, PresetCustom)
	}
	for _, s := range []*string{&c.Model, &c.TextEncoder, &c.VAE, &c.Checkpoint} {
		*s = strings.TrimSpace(*s)
		if len(*s) > 255 || strings.ContainsAny(*s, "\x00\n\r") {
			return errors.New("model file names must be single lines of at most 255 characters")
		}
	}
	if builtin {
		c.Workflow, c.ImageWorkflow = "", ""
		if c.Preset == PresetLTX && c.Checkpoint != "" { // LTX's model is a checkpoint
			c.Model, c.Checkpoint = c.Checkpoint, ""
		}
		if c.Checkpoint == "" { // without a checkpoint, each part needs its file
			def(&c.Model, p.Model)
			def(&c.TextEncoder, p.TextEncoder)
			if p.VAE != "" {
				def(&c.VAE, p.VAE)
			}
		}
		if p.VAE == "" {
			c.VAE = ""
		}
		// Files only custom workflows use.
		c.LatentUpscaleModel, c.AudioEncoder, c.CLIPVision, c.ControlNet = "", "", "", ""
	} else {
		// Model, TextEncoder and VAE stay: custom workflows use them as
		// {{model}}, {{text_encoder}} and {{vae}}.
		c.Workflow, c.ImageWorkflow = strings.TrimSpace(c.Workflow), strings.TrimSpace(c.ImageWorkflow)
		if c.Workflow == "" && c.ImageWorkflow == "" {
			return errors.New("paste a workflow (in ComfyUI: Workflow → Export (API))")
		}
		if c.Workflow != "" {
			if err := checkWorkflow(c.Workflow, false); err != nil {
				return fmt.Errorf("text-to-video workflow: %w", err)
			}
		}
		if c.ImageWorkflow != "" {
			if err := checkWorkflow(c.ImageWorkflow, true); err != nil {
				return fmt.Errorf("animate workflow: %w", err)
			}
		}
		if p.Width == 0 {
			p = preset{Width: 832, Height: 480, FPS: 16, Seconds: 5, Steps: 20, CFG: 5, FrameStep: 4}
		}
	}
	if c.Width == 0 && c.Height == 0 {
		c.Width, c.Height = p.Width, p.Height
	}
	if c.Width < 256 || c.Width > 1920 || c.Height < 256 || c.Height > 1920 {
		return errors.New("width and height must be between 256 and 1920")
	}
	if c.Width < c.Height {
		c.Width, c.Height = c.Height, c.Width // stored as landscape
	}
	c.Width, c.Height = round32(float64(c.Width)), round32(float64(c.Height))
	if err := c.checkModels(); err != nil {
		return err
	}
	switch {
	case c.FPS == 0:
		c.FPS = p.FPS
	case c.FPS < 8 || c.FPS > 60:
		return errors.New("frames per second must be between 8 and 60")
	}
	switch {
	case c.Seconds == 0:
		c.Seconds = p.Seconds
	case c.Seconds < 1 || c.Seconds > MaxClipSeconds:
		return fmt.Errorf("clip length must be between 1 and %d seconds", MaxClipSeconds)
	}
	switch {
	case c.MaxSeconds == 0:
		c.MaxSeconds = math.Max(c.Seconds, 10)
	case c.MaxSeconds < c.Seconds || c.MaxSeconds > MaxClipSeconds:
		return fmt.Errorf("the longest clip must be between the usual length (%g s) and %d seconds", c.Seconds, MaxClipSeconds)
	}
	switch {
	case c.Steps == 0:
		c.Steps = p.Steps
	case c.Steps < 1 || c.Steps > 100:
		return errors.New("steps must be between 1 and 100")
	}
	switch {
	case c.CFG == 0:
		c.CFG = p.CFG
	case c.CFG < 1 || c.CFG > 20:
		return errors.New("guidance (CFG) must be between 1 and 20")
	}
	if c.TimeoutSec <= 0 {
		c.TimeoutSec = 900
	}
	if c.TimeoutSec > 3600 {
		return errors.New("timeout must be at most 3600 seconds")
	}
	if len(c.NegativePrompt) > 2000 || len(c.PromptPrefix) > 1000 {
		return errors.New("prompt prefix or negative prompt is too long")
	}
	return nil
}

func def(s *string, v string) {
	if *s == "" {
		*s = v
	}
}

// CanAnimate reports whether this generator can turn a picture into a clip.
func (c *Config) CanAnimate() bool { return c.Preset != PresetCustom || c.ImageWorkflow != "" }

// CanImagine reports whether this generator can make a clip from words alone.
func (c *Config) CanImagine() bool { return c.Preset != PresetCustom || c.Workflow != "" }

// Public is what non-admins may see: no address or credentials.
func (c Config) Public() map[string]any {
	return map[string]any{"name": c.Name, "kind": c.Kind, "preset": c.Preset, "label": c.Label(),
		"seconds": c.Seconds, "max_seconds": c.MaxLength(), "width": c.Width, "height": c.Height,
		"can_animate": c.CanAnimate(), "can_imagine": c.CanImagine()}
}

// Redacted is what admins see: everything but secrets; has_password and
// has_api_key say whether they are set.
func (c Config) Redacted() map[string]any {
	b, _ := json.Marshal(c)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	delete(out, "password")
	delete(out, "api_key")
	out["has_password"] = c.Password != ""
	out["has_api_key"] = c.APIKey != ""
	out["label"] = c.Label()
	out["frames"] = c.Frames()
	out["max_seconds"] = c.MaxLength()
	return out
}

// Label names the model for people.
func (c Config) Label() string {
	if p, ok := presets[c.Preset]; ok {
		return p.Label
	}
	return "Custom workflow"
}

// Shape is a clip orientation.
type Shape string

const (
	Landscape Shape = "landscape"
	Portrait  Shape = "portrait"
	Square    Shape = "square"
)

// Size returns pixel dimensions for a shape.
func (c *Config) Size(s Shape) (int, int) {
	switch s {
	case Portrait:
		return c.Height, c.Width
	case Square:
		side := round32(math.Sqrt(float64(c.Width * c.Height)))
		return side, side
	}
	return c.Width, c.Height
}

// SizeFor fits a picture's aspect ratio into about the same number of
// pixels as the configured size, so animating keeps the picture's shape.
func (c *Config) SizeFor(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return c.Width, c.Height
	}
	area := float64(c.Width * c.Height)
	aspect := float64(w) / float64(h)
	aspect = math.Max(0.4, math.Min(2.5, aspect))
	hh := math.Sqrt(area / aspect)
	return round32(hh * aspect), round32(hh)
}

// MaxClipSeconds is the longest clip any generator may be set to make.
const MaxClipSeconds = 20

// MaxLength is the longest clip that may be asked for.
func (c *Config) MaxLength() float64 {
	if c.MaxSeconds > 0 {
		return math.Max(c.MaxSeconds, c.Seconds)
	}
	return math.Max(c.Seconds, 10)
}

// Length is how long a clip asked to last secs will be: the usual length
// for 0, otherwise secs kept between 1 second and MaxLength.
func (c *Config) Length(secs float64) float64 {
	if secs <= 0 {
		return c.Seconds
	}
	return math.Max(1, math.Min(secs, c.MaxLength()))
}

// Frames is the usual clip's frame count, rounded to what the model needs.
func (c *Config) Frames() int { return c.FramesFor(0) }

// FramesFor is the frame count of a clip asked to last secs (0 = usual).
func (c *Config) FramesFor(secs float64) int {
	step := 4
	if p, ok := presets[c.Preset]; ok {
		step = p.FrameStep
	}
	n := int(math.Round(c.Length(secs) * float64(c.FPS)))
	n = max(step, int(math.Round(float64(n)/float64(step)))*step)
	return n + 1
}

func round32(v float64) int { return max(256, int(v/32+0.5)*32) }
