package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/stt"
	"mcpserver/internal/stt/sttfake"
)

func (c *client) dictate(wav []byte) (int, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest("POST", c.ts.URL+"/ui/transcribe", bytes.NewReader(wav))
	req.Header.Set("Content-Type", "audio/wav")
	req.Header.Set("X-Lounge", "1")
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, c.parseJSON(buf.Bytes())
}

func TestDictation(t *testing.T) {
	r := newRig(t)
	fake := sttfake.New(t)
	fake.APIKey = "sk-secret"
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")

	// No server yet: a clear message.
	if code, out := bo.dictate(stt.TestWAV(time.Second)); code != 400 || !strings.Contains(out["error"].(string), "no speech recognition server") {
		t.Fatalf("no server: %d %v", code, out)
	}
	srv := map[string]any{"name": "whisper", "kind": "openai", "url": fake.URL, "model": "Systran/faster-whisper-small", "api_key": "sk-secret"}
	if _, e := bo.rpc("saveSTTBackend", srv); e == nil || e.Code != codeForbidden {
		t.Fatal("non-admin saved a speech server")
	}
	if probe := ann.must("probeSTTBackend", srv); probe["ok"] != true {
		t.Fatalf("probe: %v", probe)
	}
	saved := ann.must("saveSTTBackend", srv)
	if saved["api_key"] != nil || saved["has_api_key"] != true {
		t.Fatalf("saved server leaks its key: %v", saved)
	}
	// Editing without retyping the key keeps it.
	delete(srv, "api_key")
	srv["language"] = "en"
	ann.must("saveSTTBackend", srv)
	adminView := ann.must("listSTTBackends", nil)["backends"].([]any)[0].(map[string]any)
	userView := bo.must("listSTTBackends", nil)["backends"].([]any)[0].(map[string]any)
	if adminView["has_api_key"] != true || adminView["api_key"] != nil || userView["url"] != nil || userView["name"] != "whisper" {
		t.Fatalf("views: admin=%v user=%v", adminView, userView)
	}
	if b := bo.must("bootstrap", nil)["speech"].(map[string]any); len(b["servers"].([]any)) != 1 {
		t.Fatalf("bootstrap: %v", b)
	}

	// Dictate, in the person's language.
	bo.must("updateMe", map[string]any{"display_name": "Bo", "speech_language": "de", "speech_auto_send": true})
	code, out := bo.dictate(stt.TestWAV(2 * time.Second))
	if code != 200 || out["text"] != "Hello there, how are you today?" || out["server"] != "whisper" {
		t.Fatalf("dictate: %d %v", code, out)
	}
	if last := fake.Last(); last.Language != "de" || last.Auth != "Bearer sk-secret" {
		t.Fatalf("server got: %+v", last)
	}
	// Bad recordings get a clear message, and never reach the server.
	n := len(fake.Requests)
	if code, out := bo.dictate([]byte("hello")); code != 400 || !strings.Contains(out["error"].(string), "WAV") {
		t.Fatalf("non-WAV: %d %v", code, out)
	}
	if code, out := bo.dictate(stt.TestWAV(100 * time.Millisecond)); code != 400 || !strings.Contains(out["error"].(string), "too short") {
		t.Fatalf("too short: %d %v", code, out)
	}
	if len(fake.Requests) != n {
		t.Fatal("bad recordings reached the server")
	}
	// Signed-out: refused.
	anon := &client{t: t, c: &http.Client{}, ts: r.ts}
	if code, _ := anon.dictate(stt.TestWAV(time.Second)); code != 401 {
		t.Fatalf("anonymous dictation: %d", code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	r := newRig(t)
	resp, err := http.Get(r.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if pp := resp.Header.Get("Permissions-Policy"); !strings.Contains(pp, "microphone=(self)") || !strings.Contains(pp, "camera=()") {
		t.Fatalf("Permissions-Policy: %q", pp)
	}
}

func TestAvatarSizeSetting(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	ann.must("updateMe", map[string]any{"display_name": "Ann", "avatar_size": "large"})
	if me := ann.must("bootstrap", nil)["me"].(map[string]any); me["avatar_size"] != "large" {
		t.Fatalf("avatar_size not saved: %v", me)
	}
	if _, e := ann.rpc("updateMe", map[string]any{"display_name": "Ann", "avatar_size": "huge"}); e == nil {
		t.Fatal("bad size accepted")
	}
}

func TestBotAvatarSize(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "big", "backend": "echo", "avatar_size": "large"}})
	// Everyone sees the bot's chosen size.
	for _, b := range bo.must("listBots", nil)["bots"].([]any) {
		if bb := b.(map[string]any); bb["name"] == "big" && bb["avatar_size"] != "large" {
			t.Fatalf("bot size: %v", bb)
		}
	}
	if _, e := ann.rpc("saveBot", map[string]any{"bot": map[string]any{"name": "big", "backend": "echo", "avatar_size": "giant"}}); e == nil {
		t.Fatal("bad bot size accepted")
	}
	// A person's size is visible to others too.
	ann.must("updateMe", map[string]any{"display_name": "Ann", "avatar_size": "medium"})
	for _, u := range bo.must("listUsers", nil)["users"].([]any) {
		if uu := u.(map[string]any); uu["id"] == "ann" && uu["avatar_size"] != "medium" {
			t.Fatalf("user size: %v", uu)
		}
	}
}

// Live words: a look at a recording still going on, counted apart from
// finished recordings, and only for the first minute.
func TestDictationPeek(t *testing.T) {
	r := newRig(t)
	fake := sttfake.New(t)
	ann := r.signup(t, "ann")
	ann.must("saveSTTBackend", map[string]any{"name": "whisper", "kind": "openai", "url": fake.URL})
	peek := func(wav []byte) (int, map[string]any) {
		req, _ := http.NewRequest("POST", ann.ts.URL+"/ui/transcribe?partial=1", bytes.NewReader(wav))
		req.Header.Set("Content-Type", "audio/wav")
		req.Header.Set("X-Lounge", "1")
		resp, err := ann.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Errorf("json.NewDecoder(resp.Body).Decode: %v", err)
		}
		return resp.StatusCode, out
	}
	if code, out := peek(stt.TestWAV(2 * time.Second)); code != 200 || out["text"] == "" {
		t.Fatalf("peek: %d %v", code, out)
	}
	if code, _ := peek(stt.TestWAV(70 * time.Second)); code != 400 {
		t.Fatalf("a look past a minute: %d", code)
	}
	for i := 0; i < 300; i++ { // more looks than an hour's recordings: still fine
		if code, _ := peek(stt.TestWAV(time.Second)); code == http.StatusTooManyRequests {
			t.Fatalf("looks hit the recordings' limit after %d", i)
		}
	}
	if code, _ := ann.dictate(stt.TestWAV(time.Second)); code != 200 {
		t.Fatalf("a finished recording after many looks: %d", code)
	}
}
