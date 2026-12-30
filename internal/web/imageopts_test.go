package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/imagegen/sdfake"
)

func TestImageDefaultsAndOptions(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	sd := sdfake.New(t)
	ann.must("saveImageBackend", map[string]any{"name": "studio", "url": sd.URL, "scheduler": "Karras", "clip_skip": 2, "hires_fix": true,
		"hires_scale": 1.5, "vae": "sdxl_vae.safetensors", "restore_faces": true})
	saved := ann.must("listImageBackends", nil)["backends"].([]any)[0].(map[string]any)
	if saved["scheduler"] != "Karras" || saved["clip_skip"] != float64(2) || saved["hires_fix"] != true || saved["vae"] != "sdxl_vae.safetensors" {
		t.Fatalf("admin view: %v", saved)
	}
	pub := bo.must("listImageBackends", nil)["backends"].([]any)[0].(map[string]any)
	if pub["scheduler"] != "Karras" || pub["url"] != nil || pub["vae"] != nil {
		t.Fatalf("people's view: %v", pub)
	}
	opts := bo.must("imageOptions", map[string]any{"backend": "studio"})
	if len(opts["schedulers"].([]any)) != 2 || len(opts["samplers"].([]any)) != 2 {
		t.Fatalf("options: %v", opts)
	}
	// LoRAs and embeddings by name, for the picker; never their file paths.
	if fmt.Sprint(opts["loras"]) != "[add_detail Film Grain v2]" || fmt.Sprint(opts["embeddings"]) != "[easynegative goodhands]" {
		t.Fatalf("loras and embeddings: %v", opts)
	}
	if b, _ := json.Marshal(opts); strings.Contains(string(b), "/models/") {
		t.Fatalf("file paths shown: %s", b)
	}
	probe := ann.must("probeImageBackend", map[string]any{"name": "studio", "url": sd.URL})
	if probe["upscalers"] == nil || probe["vaes"] == nil || probe["schedulers"] == nil {
		t.Fatalf("probe: %v", probe)
	}
	room := bo.must("createRoom", map[string]any{"title": "Art", "visibility": "public"})["id"].(string)
	if _, e := bo.rpc("generateImage", map[string]any{"conversation_id": room, "prompt": "x", "steps": 999}); e == nil {
		t.Fatal("999 steps accepted")
	}
	bo.must("generateImage", map[string]any{"conversation_id": room, "prompt": "a cat", "seed": 77, "variation_strength": 0.2})
	waitUntil(t, func() bool {
		msgs := bo.must("getMessages", map[string]any{"conversation_id": room})["messages"].([]any)
		for _, m := range msgs {
			if d, _ := m.(map[string]any)["data"].(map[string]any); d != nil && d["images"] != nil {
				return true
			}
		}
		return false
	})
	if b := sd.Requests()[0]; b["seed"] != float64(77) || b["subseed_strength"] != 0.2 || b["enable_hr"] != true {
		t.Fatalf("request: %v", b)
	}
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}
