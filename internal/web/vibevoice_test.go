package web

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"mcpserver/internal/tts/ttsfake"
)

func TestVibeVoiceServers(t *testing.T) {
	r := newRig(t)
	fake := ttsfake.New(t)
	fake.APIKey = "sk-vibe"
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo") // ann is admin

	// The realtime server, over its WebSocket.
	vibe := map[string]any{"name": "vibe", "kind": "vibevoice", "url": fake.URL, "steps": 6}
	probe := ann.must("probeTTSBackend", vibe)
	if probe["ok"] != true || probe["sample_error"] != "" || probe["sample_seconds"].(float64) <= 0 {
		t.Fatalf("probe: %v", probe)
	}
	ann.must("saveTTSBackend", vibe)
	lv := bo.must("listVoices", map[string]any{"backend": "vibe"})
	if d := lv["details"].([]any); len(d) != 4 || d[0].(map[string]any)["language_name"] != "English" {
		t.Fatalf("voices: %v", d)
	}
	status, body := bo.get("/ui/voice-preview?backend=vibe&speaker=en-Emma_woman")
	if status != 200 || !bytes.HasPrefix(body, []byte("RIFF")) {
		t.Fatalf("preview: %d %s", status, body)
	}
	if q := fake.Queries[len(fake.Queries)-1]; q.Get("steps") != "6" || q.Get("voice") != "en-Emma_woman" {
		t.Fatalf("stream query: %v", q)
	}

	// An OpenAI-compatible VibeVoice server with an API key.
	api := map[string]any{"name": "vibe-api", "kind": "openai_speech", "url": fake.URL + "/v1", "api_key": "sk-vibe"}
	ann.must("saveTTSBackend", api)
	admin := ann.must("listTTSBackends", nil)["backends"].([]any)
	var saved map[string]any
	for _, b := range admin {
		if m := b.(map[string]any); m["name"] == "vibe-api" {
			saved = m
		}
	}
	if saved == nil || saved["has_api_key"] != true || saved["api_key"] != nil || saved["model"] != "tts-1" {
		t.Fatalf("admin view: %v", saved)
	}
	for _, c := range []*client{ann, bo} {
		if out, _ := json.Marshal(c.must("listTTSBackends", nil)); strings.Contains(string(out), "sk-vibe") {
			t.Fatalf("API key leaked: %s", out)
		}
	}
	// Editing without retyping the key keeps it.
	api["api_key"] = ""
	api["model"] = "vibevoice"
	ann.must("saveTTSBackend", api)
	if lv := bo.must("listVoices", map[string]any{"backend": "vibe-api"}); len(lv["voices"].([]any)) != 2 {
		t.Fatalf("voices after edit: %v", lv)
	}
	if status, body := bo.get("/ui/voice-preview?backend=vibe-api&speaker=Carter"); status != 200 || !bytes.HasPrefix(body, []byte("RIFF")) {
		t.Fatalf("preview after edit: %d %s", status, body)
	}
}
