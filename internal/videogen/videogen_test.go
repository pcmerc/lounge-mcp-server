package videogen

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/videogen/comfyfake"
)

func client(t *testing.T, srv *comfyfake.Server, cfg Config) *Client {
	t.Helper()
	cfg.Name, cfg.URL = "gpu", srv.URL
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	c := New(cfg)
	c.PollEvery = 10 * time.Millisecond
	return c
}

func TestValidateDefaults(t *testing.T) {
	c := Config{Name: "gpu", URL: "http://box:8188/"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Preset != PresetLTX || c.Width != 768 || c.Height != 512 || c.FPS != 24 || c.Model == "" || c.TextEncoder == "" || c.VAE != "" || c.URL != "http://box:8188" {
		t.Fatalf("ltx defaults: %+v", c)
	}
	if c.Frames() != 97 { // 4 s at 24 fps, rounded to 8n+1
		t.Fatalf("ltx frames %d", c.Frames())
	}
	w := Config{Name: "gpu", URL: "http://box:8188", Preset: PresetWan22}
	if err := w.Validate(); err != nil {
		t.Fatal(err)
	}
	if w.Width != 1280 || w.Height != 704 || w.VAE != "wan2.2_vae.safetensors" || w.Frames() != 121 {
		t.Fatalf("wan defaults: %+v frames %d", w, w.Frames())
	}
	if pw, ph := w.Size(Portrait); pw != 704 || ph != 1280 {
		t.Fatalf("portrait %dx%d", pw, ph)
	}
	if sw, sh := w.SizeFor(1000, 1000); sw != sh || sw%32 != 0 {
		t.Fatalf("square picture → %dx%d", sw, sh)
	}
	for _, bad := range []Config{
		{Name: "bad name", URL: "http://h"}, {Name: "x", URL: "ftp://h"}, {Name: "x", URL: "http://u:p@h"},
		{Name: "x", URL: "http://h", Preset: "sora"}, {Name: "x", URL: "http://h", Seconds: 60},
		{Name: "x", URL: "http://h", Preset: PresetCustom},
		{Name: "x", URL: "http://h", Preset: PresetCustom, Workflow: `{"nodes":[],"links":[]}`},
		{Name: "x", URL: "http://h", Preset: PresetCustom, Workflow: `{"1":{"class_type":"SaveVideo","inputs":{}}}`},
		{Name: "x", URL: "http://h", Preset: PresetCustom, ImageWorkflow: `{"1":{"class_type":"X","inputs":{"t":"{{prompt}}"}}}`},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestLTXTextToVideo(t *testing.T) {
	srv := comfyfake.New(t)
	c := client(t, srv, Config{Preset: PresetLTX, FreeMemory: true})
	var states []string
	res, err := c.Generate(context.Background(), Request{Prompt: "a lighthouse in a storm, waves crashing", Shape: Portrait, Seed: 42,
		Progress: func(s string, _ int) { states = append(states, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ext != "mp4" || len(res.Data) == 0 || res.Width != 512 || res.Height != 768 || res.Frames != 97 || res.Seed != 42 {
		t.Fatalf("result %+v", res)
	}
	nodes := comfyfake.ClassTypes(srv.Last())
	if nodes["EmptyLTXVLatentVideo"]["height"].(float64) != 768 || nodes["SamplerCustom"]["noise_seed"].(float64) != 42 ||
		nodes["LTXVConditioning"]["frame_rate"].(float64) != 24 || nodes["CLIPLoader"]["type"] != "ltxv" {
		t.Fatalf("workflow %v", nodes)
	}
	if _, ok := nodes["LoadImage"]; ok {
		t.Fatal("text to video loaded an image")
	}
	if !strings.Contains(nodes["CLIPTextEncode"]["text"].(string), "") {
		t.Fatal("no prompt")
	}
	if _, freed, _ := srv.Counts(); freed != 1 {
		t.Fatalf("freed %d", freed)
	}
}

func TestWanAnimatesPicture(t *testing.T) {
	srv := comfyfake.New(t)
	c := client(t, srv, Config{Preset: PresetWan22})
	png := []byte("\x89PNG\r\n\x1a\nfake")
	res, err := c.Generate(context.Background(), Request{Prompt: "she turns and smiles", Image: png, ImageWidth: 512, ImageHt: 768})
	if err != nil {
		t.Fatal(err)
	}
	if res.Width >= res.Height { // keeps the picture's portrait shape
		t.Fatalf("size %dx%d", res.Width, res.Height)
	}
	nodes := comfyfake.ClassTypes(srv.Last())
	lat := nodes["Wan22ImageToVideoLatent"]
	if lat["start_image"] == nil || lat["length"].(float64) != 121 || nodes["ModelSamplingSD3"]["shift"].(float64) != 8 {
		t.Fatalf("latent %v", lat)
	}
	if up, _, _ := srv.Counts(); up != 1 || !strings.HasSuffix(nodes["LoadImage"]["image"].(string), ".png") {
		t.Fatalf("uploads %d image %v", up, nodes["LoadImage"])
	}
}

func TestCustomWorkflow(t *testing.T) {
	srv := comfyfake.New(t)
	wf := `{"1":{"class_type":"CLIPTextEncode","inputs":{"text":"{{prompt}}, cinematic"}},
		"2":{"class_type":"KSampler","inputs":{"seed":"{{seed}}","steps":"{{steps}}","cfg":"{{cfg}}"}},
		"3":{"class_type":"EmptyLTXVLatentVideo","inputs":{"width":"{{width}}","height":"{{height}}","length":"{{frames}}"}},
		"4":{"class_type":"SaveVideo","inputs":{"filename_prefix":"{{prefix}}"}}}`
	c := client(t, srv, Config{Preset: PresetCustom, Workflow: wf, Width: 832, Height: 480, FPS: 16, Seconds: 5})
	if _, err := c.Generate(context.Background(), Request{Prompt: "a cat", Seed: 7}); err != nil {
		t.Fatal(err)
	}
	nodes := comfyfake.ClassTypes(srv.Last())
	if nodes["CLIPTextEncode"]["text"] != "a cat, cinematic" || nodes["KSampler"]["seed"].(float64) != 7 ||
		nodes["EmptyLTXVLatentVideo"]["length"].(float64) != 81 || nodes["EmptyLTXVLatentVideo"]["width"].(float64) != 832 {
		t.Fatalf("filled %v", nodes)
	}
	if _, err := c.Generate(context.Background(), Request{Prompt: "x", Image: []byte("\x89PNG")}); err == nil {
		t.Fatal("animated without an animate workflow")
	}
}

func TestFriendlyErrors(t *testing.T) {
	srv := comfyfake.New(t)
	c := client(t, srv, Config{Preset: PresetWan22, Model: "wan2.2_missing.safetensors"})
	_, err := c.Generate(context.Background(), Request{Prompt: "x"})
	if err == nil || !strings.Contains(err.Error(), `"wan2.2_missing.safetensors" isn't on the ComfyUI machine`) {
		t.Fatalf("missing model: %v", err)
	}
	srv.Missing = []string{"Wan22ImageToVideoLatent"}
	c = client(t, srv, Config{Preset: PresetWan22})
	if _, err = c.Generate(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "missing a node") {
		t.Fatalf("missing node: %v", err)
	}
	srv.Missing = nil
	srv.Configure(func(s *comfyfake.Server) { s.Fail = "CUDA out of memory. Tried to allocate 2.00 GiB" })
	if _, err = c.Generate(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "ran out of GPU memory") {
		t.Fatalf("oom: %v", err)
	}
	srv.Configure(func(s *comfyfake.Server) { s.Fail = "" })
	srv.APIKey = "secret"
	if _, err = c.Generate(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("auth: %v", err)
	}
	c = client(t, srv, Config{Preset: PresetWan22, APIKey: "secret"})
	if _, err = c.Generate(context.Background(), Request{Prompt: "x"}); err != nil {
		t.Fatalf("with key: %v", err)
	}
}

func TestCancelWhileRunning(t *testing.T) {
	srv := comfyfake.New(t)
	srv.Gate = make(chan struct{})
	defer close(srv.Gate)
	c := client(t, srv, Config{Preset: PresetLTX})
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	running := false
	_, err := c.Generate(ctx, Request{Prompt: "x", Progress: func(s string, _ int) { running = running || s == "running" }})
	if err == nil || !running {
		t.Fatalf("err %v running %v", err, running)
	}
	if _, _, canceled := srv.Counts(); canceled != 1 {
		t.Fatalf("canceled %d", canceled)
	}
}

func TestProbe(t *testing.T) {
	srv := comfyfake.New(t)
	c := client(t, srv, Config{Preset: PresetWan22, VAE: "other_vae.safetensors"})
	res, err := c.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != "0.3.60" || res.VRAMGB != 24 || len(res.Models) == 0 || len(res.Encoders) == 0 || len(res.VAEs) == 0 {
		t.Fatalf("probe %+v", res)
	}
	if len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "other_vae") {
		t.Fatalf("problems %v", res.Problems)
	}
	srv.Missing = []string{"SaveVideo"}
	res, _ = c.Probe(context.Background())
	if len(res.Missing) != 1 {
		t.Fatalf("missing %v", res.Missing)
	}
	b, _ := json.Marshal(c.cfg.Redacted())
	if strings.Contains(string(b), `"password"`) || strings.Contains(string(b), `"api_key"`) {
		t.Fatal(string(b))
	}
}

func TestClipLength(t *testing.T) {
	c := Config{Name: "gpu", URL: "http://h", Preset: PresetWan22}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.MaxLength() != 10 || c.Length(0) != 5 || c.Length(8) != 8 || c.Length(30) != 10 || c.Length(0.2) != 1 {
		t.Fatalf("lengths: max %g, 0→%g 8→%g 30→%g", c.MaxLength(), c.Length(0), c.Length(8), c.Length(30))
	}
	if c.FramesFor(0) != 121 || c.FramesFor(10) != 241 { // 24 fps, 4n+1
		t.Fatalf("frames %d %d", c.FramesFor(0), c.FramesFor(10))
	}
	long := Config{Name: "gpu", URL: "http://h", Preset: PresetLTX, Seconds: 12}
	if err := long.Validate(); err != nil || long.MaxLength() != 12 {
		t.Fatalf("a usual length over 10 s raises the default cap: %v %g", err, long.MaxLength())
	}
	for _, bad := range []Config{{Name: "x", URL: "http://h", Seconds: 8, MaxSeconds: 6}, {Name: "x", URL: "http://h", MaxSeconds: 25}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	srv := comfyfake.New(t)
	cl := client(t, srv, Config{Preset: PresetLTX, MaxSeconds: 12})
	res, err := cl.Generate(context.Background(), Request{Prompt: "a lighthouse", Seconds: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.Frames != 241 || comfyfake.ClassTypes(srv.Last())["EmptyLTXVLatentVideo"]["length"].(float64) != 241 {
		t.Fatalf("10 s at 24 fps: %d frames", res.Frames)
	}
}

func TestListModels(t *testing.T) {
	srv := comfyfake.New(t)
	c := client(t, srv, Config{Preset: PresetWan22})
	// Older ComfyUI: no /models, so the loaders' choices.
	files, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(files["diffusion_models"]) != 5 || len(files["loras"]) != 5 || files["audio_encoders"] != nil {
		t.Fatalf("from object_info: %v", files)
	}
	// Newer: one folder at a time, sorted, only the kinds offered.
	srv.Configure(func(s *comfyfake.Server) {
		s.Folders = map[string][]string{"loras": {"b.safetensors", "A.safetensors"}, "audio_encoders": {"wav2vec2_large_english_fp16.safetensors"},
			"upscale_models": {"4x-UltraSharp.pth"}, "embeddings": {"x.pt"}}
	})
	files, err = c.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files["loras"], ",") != "A.safetensors,b.safetensors" || len(files["audio_encoders"]) != 1 || len(files["upscale_models"]) != 1 || files["embeddings"] != nil {
		t.Fatalf("from /models: %v", files)
	}
}

func TestLorasAndUpscale(t *testing.T) {
	srv := comfyfake.New(t)
	srv.Models = append(srv.Models, "motion.safetensors", "style.safetensors", "4x-UltraSharp.pth")
	for _, preset := range []string{PresetLTX, PresetWan22} {
		c := client(t, srv, Config{Preset: preset, Width: 832, Height: 480,
			Loras:        []Lora{{Name: "motion.safetensors", Strength: 0.8}, {Name: " style.safetensors "}, {Name: ""}},
			UpscaleModel: "4x-UltraSharp.pth", UpscaleFactor: 1.5})
		if l := c.cfg.Loras; len(l) != 2 || l[1].Name != "style.safetensors" || l[1].Strength != 1 {
			t.Fatalf("loras tidied: %+v", l)
		}
		res, err := c.Generate(context.Background(), Request{Prompt: "a fox"})
		if err != nil {
			t.Fatal(err)
		}
		if res.Width != 1248 || res.Height != 720 {
			t.Errorf("%s upscaled to %dx%d, want 1248x720", preset, res.Width, res.Height)
		}
		wf := srv.Last()
		var loras []string
		for _, n := range wf {
			m := n.(map[string]any)
			if m["class_type"] == "LoraLoaderModelOnly" {
				loras = append(loras, m["inputs"].(map[string]any)["lora_name"].(string))
			}
		}
		if len(loras) != 2 {
			t.Errorf("%s: loras in workflow %v", preset, loras)
		}
		nodes := comfyfake.ClassTypes(wf)
		if nodes["ImageScale"]["width"].(float64) != 1248 || nodes["UpscaleModelLoader"]["model_name"] != "4x-UltraSharp.pth" {
			t.Errorf("%s upscale nodes: %v %v", preset, nodes["ImageScale"], nodes["UpscaleModelLoader"])
		}
		// The sampler uses the model after the LoRAs; the video is saved after upscaling.
		save := nodes["CreateVideo"]["images"].([]any)
		if save[0] != "42" {
			t.Errorf("%s saves frames from node %v", preset, save[0])
		}
	}
	// The probe notices files that aren't there.
	c := client(t, srv, Config{Preset: PresetWan22, Loras: []Lora{{Name: "missing.safetensors"}}})
	p, err := c.Probe(context.Background())
	if err != nil || len(p.Problems) != 1 || !strings.Contains(p.Problems[0], `LoRA "missing.safetensors"`) {
		t.Fatalf("probe: %+v %v", p.Problems, err)
	}
	for _, bad := range []Config{
		{Name: "x", URL: "http://h", Loras: make([]Lora, 5)},
		{Name: "x", URL: "http://h", Loras: []Lora{{Name: "a", Strength: 9}}},
		{Name: "x", URL: "http://h", UpscaleModel: "u", UpscaleFactor: 8},
		{Name: "x", URL: "http://h", Preset: PresetWan22, UpscaleModel: "u", UpscaleFactor: 4}, // 5120 wide
	} {
		for i := range bad.Loras {
			if bad.Loras[i].Name == "" {
				bad.Loras[i].Name = "l"
			}
		}
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestCustomWorkflowModelPlaceholders(t *testing.T) {
	srv := comfyfake.New(t)
	srv.Models = append(srv.Models, "wav2vec2.safetensors", "motion.safetensors")
	wf := `{"1":{"class_type":"UNETLoader","inputs":{"unet_name":"{{model}}"}},
		"2":{"class_type":"LoraLoaderModelOnly","inputs":{"model":["1",0],"lora_name":"{{lora}}","strength_model":"{{lora_strength}}"}},
		"3":{"class_type":"CLIPTextEncode","inputs":{"text":"{{prompt}}","clip":"{{audio_encoder}}"}},
		"4":{"class_type":"SaveVideo","inputs":{"video":["3",0],"filename_prefix":"{{prefix}}"}}}`
	c := client(t, srv, Config{Preset: PresetCustom, Workflow: wf, Model: "wan2.2_ti2v_5B_fp16.safetensors",
		AudioEncoder: "wav2vec2.safetensors", Loras: []Lora{{Name: "motion.safetensors", Strength: 0.6}}})
	if _, err := c.Generate(context.Background(), Request{Prompt: "rain"}); err != nil {
		t.Fatal(err)
	}
	nodes := comfyfake.ClassTypes(srv.Last())
	if nodes["UNETLoader"]["unet_name"] != "wan2.2_ti2v_5B_fp16.safetensors" || nodes["LoraLoaderModelOnly"]["strength_model"].(float64) != 0.6 ||
		nodes["LoraLoaderModelOnly"]["lora_name"] != "motion.safetensors" || nodes["CLIPTextEncode"]["clip"] != "wav2vec2.safetensors" {
		t.Fatalf("placeholders: %v", nodes)
	}
}

func TestWanCheckpoint(t *testing.T) {
	srv := comfyfake.New(t)
	srv.Models = append(srv.Models, "wan2.2-aio.safetensors")
	// All in one: model, text encoder and VAE all come from the checkpoint.
	c := client(t, srv, Config{Preset: PresetWan22, Checkpoint: "wan2.2-aio.safetensors"})
	if c.cfg.Model != "" || c.cfg.TextEncoder != "" || c.cfg.VAE != "" {
		t.Fatalf("defaults filled in beside a checkpoint: %+v", c.cfg)
	}
	res, err := c.Generate(context.Background(), Request{Prompt: "a fox"})
	if err != nil {
		t.Fatal(err)
	}
	nodes := comfyfake.ClassTypes(srv.Last())
	for _, n := range []string{"UNETLoader", "CLIPLoader", "VAELoader"} {
		if _, ok := nodes[n]; ok {
			t.Errorf("%s used beside the checkpoint", n)
		}
	}
	if nodes["CheckpointLoaderSimple"]["ckpt_name"] != "wan2.2-aio.safetensors" || nodes["VAEDecode"]["vae"].([]any)[0] != "60" ||
		nodes["CLIPTextEncode"]["clip"].([]any)[1].(float64) != 1 || res.Model != "wan2.2-aio.safetensors" {
		t.Fatalf("checkpoint wiring: %v, model %q", nodes, res.Model)
	}
	// A separate VAE replaces the checkpoint's.
	c = client(t, srv, Config{Preset: PresetWan22, Checkpoint: "wan2.2-aio.safetensors", VAE: "wan2.2_vae.safetensors"})
	if _, err := c.Generate(context.Background(), Request{Prompt: "a fox"}); err != nil {
		t.Fatal(err)
	}
	nodes = comfyfake.ClassTypes(srv.Last())
	if nodes["VAELoader"]["vae_name"] != "wan2.2_vae.safetensors" || nodes["VAEDecode"]["vae"].([]any)[0] != "3" {
		t.Fatalf("separate VAE: %v", nodes["VAEDecode"])
	}
	// LTX's model is a checkpoint already.
	l := Config{Name: "x", URL: "http://h", Preset: PresetLTX, Checkpoint: "ltx-2.safetensors"}
	if err := l.Validate(); err != nil || l.Model != "ltx-2.safetensors" || l.Checkpoint != "" {
		t.Fatalf("ltx checkpoint: %+v %v", l, err)
	}
}
