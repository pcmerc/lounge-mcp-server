package stt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/stt/sttfake"
)

func TestBothServerKinds(t *testing.T) {
	srv := sttfake.New(t)
	wav := TestWAV(time.Second)

	c := Config{Name: "speaches", Kind: KindOpenAI, URL: srv.URL + "/v1/", Model: "Systran/faster-whisper-small", Language: "EN"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.URL != srv.URL || c.Language != "en" {
		t.Fatalf("validate: %+v", c)
	}
	text, err := New(c).Transcribe(context.Background(), wav, "")
	if err != nil || text != "Hello there, how are you today?" {
		t.Fatalf("openai: %q %v", text, err)
	}
	if r := srv.Last(); r.Path != "/v1/audio/transcriptions" || r.Model != "Systran/faster-whisper-small" || r.Language != "en" || r.Bytes != len(wav) {
		t.Fatalf("openai request: %+v", r)
	}
	// A person's language wins; "auto" lets the server detect it.
	if _, err := New(c).Transcribe(context.Background(), wav, "de"); err != nil {
		t.Fatalf("New(c).Transcribe: %v", err)
	}
	if srv.Last().Language != "de" {
		t.Fatal("language override ignored")
	}
	if _, err := New(c).Transcribe(context.Background(), wav, "auto"); err != nil {
		t.Fatalf("New(c).Transcribe: %v", err)
	}
	if srv.Last().Language != "" {
		t.Fatal("auto should send no language")
	}

	w := Config{Name: "wcpp", Kind: KindWhisperCpp, URL: srv.URL + "/inference"}
	if err := w.Validate(); err != nil {
		t.Fatalf("w.Validate: %v", err)
	}
	if text, err := New(w).Transcribe(context.Background(), wav, ""); err != nil || text == "" || srv.Last().Path != "/inference" {
		t.Fatalf("whisper.cpp: %q %v %+v", text, err, srv.Last())
	}
}

func TestAPIKeyAndErrors(t *testing.T) {
	srv := sttfake.New(t)
	srv.APIKey = "sk-test"
	c := Config{Name: "cloud", URL: srv.URL}
	if err := c.Validate(); err != nil {
		t.Fatalf("c.Validate: %v", err)
	}
	if _, err := New(c).Transcribe(context.Background(), TestWAV(time.Second), ""); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("missing key: %v", err)
	}
	c.APIKey = "sk-test"
	if _, err := New(c).Transcribe(context.Background(), TestWAV(time.Second), ""); err != nil {
		t.Fatal(err)
	}
	if srv.Last().Auth != "Bearer sk-test" {
		t.Fatal("key not sent")
	}
	if _, err := New(c).Transcribe(context.Background(), []byte("not audio"), ""); err == nil {
		t.Fatal("non-WAV accepted")
	}
	bad := Config{Name: "x", URL: "http://user:pw@host:1"}
	if bad.Validate() == nil {
		t.Fatal("credentials in the URL accepted")
	}
}

func TestCleanTextAndDuration(t *testing.T) {
	for in, want := range map[string]string{
		" [BLANK_AUDIO] ":              "",
		"Thanks for watching!":         "",
		"  Hello   (music) world. ":    "Hello world.",
		"Thank you.":                   "Thank you.",
		"[MUSIC PLAYING] Okay, so yes": "Okay, so yes",
	} {
		if got := CleanText(in); got != want {
			t.Errorf("CleanText(%q) = %q, want %q", in, got, want)
		}
	}
	if d := WAVDuration(TestWAV(1500 * time.Millisecond)); d < 1490*time.Millisecond || d > 1510*time.Millisecond {
		t.Errorf("duration %v", d)
	}
}

func TestNVIDIAAndVosk(t *testing.T) {
	srv := sttfake.New(t)
	wav := TestWAV(2 * time.Second)

	// NVIDIA NIM (Parakeet, Canary): BCP-47 languages, no model needed.
	n := Config{Name: "parakeet", Kind: KindNVIDIA, URL: srv.URL + "/v1/audio/transcriptions"}
	if err := n.Validate(); err != nil || n.Model != "" || n.URL != srv.URL {
		t.Fatalf("validate: %+v %v", n, err)
	}
	if text, err := New(n).Transcribe(context.Background(), wav, ""); err != nil || text != "Hello there, how are you today?" {
		t.Fatalf("nim: %q %v", text, err)
	}
	if r := srv.Last(); r.Language != "en-US" || r.Model != "" {
		t.Fatalf("nim request: %+v", r)
	}
	if _, err := New(n).Transcribe(context.Background(), wav, "de"); err != nil {
		t.Fatalf("New(n).Transcribe: %v", err)
	}
	if srv.Last().Language != "de-DE" {
		t.Fatalf("nim language: %+v", srv.Last())
	}
	n.Model = "canary-1b-v2"
	if _, err := New(n).Transcribe(context.Background(), wav, ""); err != nil {
		t.Fatalf("New(n).Transcribe: %v", err)
	}
	if r := srv.Last(); r.Model != "canary-1b-v2" || r.Language != "" {
		t.Fatalf("nim with a model: %+v", r)
	}

	// Vosk over WebSocket: http:// is taken to mean ws://; phrases are joined.
	v := Config{Name: "vosk", Kind: KindVosk, URL: srv.URL, Model: "ignored", APIKey: "ignored"}
	if err := v.Validate(); err != nil || !strings.HasPrefix(v.URL, "ws://") || v.Model != "" || v.APIKey != "" {
		t.Fatalf("validate: %+v %v", v, err)
	}
	text, err := New(v).Transcribe(context.Background(), wav, "fr")
	if err != nil || text != "hello there, how are you today?" {
		t.Fatalf("vosk: %q %v", text, err)
	}
	if r := srv.Last(); r.Path != "ws" || r.SampleRate != 16000 || r.Bytes != len(wav)-44 {
		t.Fatalf("vosk request: %+v (wav %d)", r, len(wav))
	}
	if bad := (Config{Name: "v", Kind: KindVosk, URL: "ftp://host"}); bad.Validate() == nil {
		t.Fatal("ftp accepted")
	}
	// Not a Vosk server: a clear error, not a hang.
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	nv := Config{Name: "nv", Kind: KindVosk, URL: plain.URL, TimeoutSec: 5}
	if err := nv.Validate(); err != nil {
		t.Fatalf("nv.Validate: %v", err)
	}
	if _, err := New(nv).Transcribe(context.Background(), wav, ""); err == nil || !strings.Contains(err.Error(), "WebSocket") {
		t.Fatalf("plain HTTP server: %v", err)
	}
}

func TestQwenOutputCleaned(t *testing.T) {
	for in, want := range map[string]string{
		"language English<asr_text>Mr. Quilter is the apostle.": "Mr. Quilter is the apostle.",
		"language None<asr_text>":                               "",
		"<asr_text>Hallo zusammen</asr_text>":                   "Hallo zusammen",
		"The language of love":                                  "The language of love",
	} {
		if got := CleanText(in); got != want {
			t.Errorf("CleanText(%q) = %q, want %q", in, got, want)
		}
	}
}
