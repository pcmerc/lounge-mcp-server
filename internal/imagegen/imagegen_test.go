package imagegen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"mcpserver/internal/imagegen/sdfake"
)

// FakeA1111 starts the shared fake server, optionally with basic auth.
func FakeA1111(t *testing.T, user, pass string) *sdfake.Server {
	srv := sdfake.New(t)
	srv.User, srv.Pass = user, pass
	return srv
}

func lastRequest(srv *sdfake.Server) map[string]any {
	r := srv.Requests()
	return r[len(r)-1]
}

func TestValidateDefaults(t *testing.T) {
	c := Config{Name: "sd", URL: "http://host:7860/"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.URL != "http://host:7860" || c.Width != 512 || c.Steps != 25 || c.CFGScale != 7 || c.Kind != KindA1111 {
		t.Fatalf("defaults: %+v", c)
	}
	for _, bad := range []Config{
		{Name: "bad name", URL: "http://h"}, {Name: "x", URL: "ftp://h"}, {Name: "x", URL: "http://h", Width: 4000},
		{Name: "x", URL: "http://h", Kind: "comfy"},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestSizes(t *testing.T) {
	c := Config{Width: 1024}
	for shape, want := range map[Shape][2]int{Square: {1024, 1024}, Portrait: {832, 1280}, Landscape: {1280, 832}} {
		w, h := c.Size(shape)
		if [2]int{w, h} != want || w%64 != 0 || h%64 != 0 {
			t.Errorf("%s = %dx%d, want %v", shape, w, h, want)
		}
	}
}

func TestGenerate(t *testing.T) {
	srv := FakeA1111(t, "sd", "secret")
	cfg := Config{Name: "studio", URL: srv.URL, Username: "sd", Password: "secret", Checkpoint: "sdxl.safetensors",
		Width: 1024, Sampler: "DPM++ 2M", PromptPrefix: "masterpiece", NegativePrompt: "blurry"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	res, err := New(cfg).Generate(context.Background(), Request{Prompt: "a fox in snow", NegativePrompt: "text", Shape: Portrait})
	if err != nil {
		t.Fatal(err)
	}
	if res.Seed != 4242 || res.Model != "dreamshaper_8" || res.Width != 104 || res.Height != 160 {
		t.Fatalf("result: %+v", res)
	}
	b := lastRequest(srv)
	if b["prompt"] != "masterpiece, a fox in snow" || b["negative_prompt"] != "text, blurry" ||
		b["width"] != 832.0 || b["height"] != 1280.0 || b["sampler_name"] != "DPM++ 2M" || b["seed"] != -1.0 {
		t.Errorf("request body: %v", b)
	}
	if b["override_settings"].(map[string]any)["sd_model_checkpoint"] != "sdxl.safetensors" {
		t.Errorf("checkpoint not requested: %v", b["override_settings"])
	}

	cfg.Password = "wrong"
	if _, err := New(cfg).Generate(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Errorf("bad password: %v", err)
	}
	if _, err := New(cfg).Generate(context.Background(), Request{Prompt: "  "}); err == nil {
		t.Error("empty prompt accepted")
	}
}

func TestModels(t *testing.T) {
	srv := FakeA1111(t, "", "")
	cfg := Config{Name: "s", URL: srv.URL}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	ckpts, samplers, err := New(cfg).Models(context.Background())
	if err != nil || len(ckpts) != 2 || len(samplers) != 2 {
		t.Fatalf("%v %v %v", ckpts, samplers, err)
	}
	cfg.URL += "/nope"
	if _, _, err := New(cfg).Models(context.Background()); err == nil || !strings.Contains(err.Error(), "--api") {
		t.Errorf("missing API should mention --api: %v", err)
	}
}

func TestInventoryRescan(t *testing.T) {
	srv := FakeA1111(t, "", "")
	srv.NewModel = "juggernautXL_v9.safetensors"
	cfg := Config{Name: "s", URL: srv.URL}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	inv, err := New(cfg).Inventory(context.Background(), false)
	if err != nil || len(inv.Checkpoints) != 2 || inv.Rescanned || inv.Loaded != "dreamshaper_8.safetensors [879db523c3]" {
		t.Fatalf("before rescan: %+v %v", inv, err)
	}
	inv, err = New(cfg).Inventory(context.Background(), true)
	if err != nil || !inv.Rescanned || len(inv.Checkpoints) != 3 || inv.Checkpoints[1] != "juggernautXL_v9.safetensors" {
		t.Fatalf("after rescan (sorted, new file listed): %+v %v", inv, err)
	}
}

func TestInventoryLorasAndEmbeddings(t *testing.T) {
	srv := FakeA1111(t, "", "")
	srv.NewLora = "watercolor"
	cfg := Config{Name: "s", URL: srv.URL}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	inv, err := New(cfg).Inventory(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	// Names only, each once, sorted; one that can't be typed in a prompt
	// (bad:name, or an embedding in brackets) is left out, and so are
	// embeddings that don't fit the loaded model.
	if got := strings.Join(inv.Loras, ","); got != "add_detail,Film Grain v2" {
		t.Errorf("loras: %q", got)
	}
	if got := strings.Join(inv.Embeddings, ","); got != "easynegative,goodhands" {
		t.Errorf("embeddings: %q", got)
	}
	if inv, _ = New(cfg).Inventory(context.Background(), true); strings.Join(inv.Loras, ",") != "add_detail,Film Grain v2,watercolor" {
		t.Errorf("after a rescan: %q", inv.Loras)
	}
	// File paths and training metadata never come along.
	b, _ := json.Marshal(inv)
	if strings.Contains(string(b), "/models/") || strings.Contains(string(b), "ss_tag") {
		t.Errorf("leaked: %s", b)
	}
}

func TestPromptNames(t *testing.T) {
	long := strings.Repeat("x", 201)
	got := promptNames([]string{"b", "A", "b", "", long, "a<b", "a>b", "a|b", "a{b", "a\\b", "line\nbreak", " padded", "bad\xff", "x (v2)"}, false)
	if strings.Join(got, ",") != "A,b,x (v2)" {
		t.Errorf("loras: %q", got)
	}
	if got := promptNames([]string{"x (v2)", "[y]", "ok"}, true); strings.Join(got, ",") != "ok" {
		t.Errorf("embeddings: %q", got)
	}
	many := make([]string, maxNames+5)
	for i := range many {
		many[i] = fmt.Sprintf("n%05d", i)
	}
	if got := promptNames(many, false); len(got) != maxNames {
		t.Errorf("capped at %d: %d", maxNames, len(got))
	}
}

func TestRejectsNonImages(t *testing.T) {
	if _, _, _, err := normalizePNG([]byte("<html>not an image</html>")); err == nil {
		t.Fatal("accepted non-image bytes")
	}
}

func TestAllOptions(t *testing.T) {
	sd := sdfake.New(t)
	cfg := Config{Name: "studio", URL: sd.URL, Width: 1024, Scheduler: "Karras", ClipSkip: 2, VAE: "sdxl_vae.safetensors",
		HiresFix: true, HiresUpscaler: "R-ESRGAN 4x+", HiresSteps: 10, RestoreFaces: true, Refiner: "sdxl_refiner", RefinerSwitchAt: 0.7}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	c := New(cfg)
	no := false
	res, err := c.Generate(context.Background(), Request{Prompt: "a cat", Options: Options{Seed: 5, Steps: 12, Tiling: &no, HiresScale: 1.25}})
	if err != nil {
		t.Fatal(err)
	}
	b := sd.Requests()[0]
	ov, _ := b["override_settings"].(map[string]any)
	if b["seed"] != float64(5) || b["steps"] != float64(12) || b["scheduler"] != "Karras" || b["enable_hr"] != true || b["hr_scale"] != 1.25 ||
		b["hr_upscaler"] != "R-ESRGAN 4x+" || b["hr_second_pass_steps"] != float64(10) || b["denoising_strength"] != 0.5 || b["restore_faces"] != true ||
		b["tiling"] != nil || b["refiner_checkpoint"] != "sdxl_refiner" || b["refiner_switch_at"] != 0.7 ||
		ov["CLIP_stop_at_last_layers"] != float64(2) || ov["sd_vae"] != "sdxl_vae.safetensors" {
		t.Fatalf("body: %v", b)
	}
	if res.Seed != 5 || res.Used.Seed != 5 || res.Used.Steps != 12 || res.Used.Scheduler != "Karras" || res.Used.HiresFix == nil {
		t.Fatalf("used: %+v", res.Used)
	}
	// Exact sizes, and limits.
	if _, err := c.Generate(context.Background(), Request{Prompt: "wide", Options: Options{Width: 1000, Height: 600}}); err != nil {
		t.Fatalf("c.Generate: %v", err)
	}
	if b := sd.Requests()[1]; b["width"] != float64(1024) || b["height"] != float64(576) {
		t.Fatalf("size: %v x %v", b["width"], b["height"])
	}
	for _, bad := range []Options{{Steps: 151}, {CFGScale: 31}, {VariationStrength: 1.5}, {Width: 100, Height: 100}, {Sampler: "x\"; drop"}, {ClipSkip: 13}} {
		if _, err := c.Generate(context.Background(), Request{Prompt: "x", Options: bad}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	inv, err := c.Inventory(context.Background(), false)
	if err != nil || strings.Join(inv.Schedulers, ",") != "Automatic,Karras" || strings.Join(inv.Upscalers, ",") != "Latent,R-ESRGAN 4x+" || inv.VAEs[0] != "sdxl_vae.safetensors" {
		t.Fatalf("inventory: %+v %v", inv, err)
	}
}
