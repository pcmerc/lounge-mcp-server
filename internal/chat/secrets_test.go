package chat

import (
	"strings"
	"testing"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/llm"
	"mcpserver/internal/media"
	"mcpserver/internal/tts"
)

// The audit's M1: a saved key stays with its server.
func TestSavedSecretsStayWithTheirServer(t *testing.T) {
	svc, ctx := newService(t, &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{} }})
	if _, err := svc.SaveProvider(ctx, Provider{Name: "vllm", Kind: "openai", BaseURL: "http://10.0.0.5:8000", APIKey: "sk-secret"}); err != nil {
		t.Fatal(err)
	}
	p, _ := svc.SaveProvider(ctx, Provider{Name: "vllm", Kind: "openai", BaseURL: "http://10.0.0.5:8000/v1", Label: "renamed"})
	if p.APIKey != "sk-secret" {
		t.Fatal("key lost on an edit that kept the address")
	}
	p, _ = svc.SaveProvider(ctx, Provider{Name: "vllm", Kind: "openai", BaseURL: "https://attacker.example"})
	if p.APIKey != "" {
		t.Fatal("saved key followed the provider to a new address")
	}
	for _, c := range [][2]string{{"http://a:1", "http://a:1/x"}, {"http://A:1", "http://a:1"}} {
		if !sameServer(c[0], c[1]) {
			t.Errorf("%v should match", c)
		}
	}
	for _, c := range [][2]string{{"http://a:1", "http://a:2"}, {"http://a", "https://a"}, {"http://a", ""}} {
		if sameServer(c[0], c[1]) {
			t.Errorf("%v shouldn't match", c)
		}
	}
	// Image generators too.
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if _, err := svc.SaveImageBackend(ctx, imagegen.Config{Name: "sd", URL: "http://10.0.0.6:7860", Username: "u", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	c, _ := svc.SaveImageBackend(ctx, imagegen.Config{Name: "sd", URL: "http://evil.example:7860", Username: "u"})
	if c.Password != "" {
		t.Fatal("generator password followed it to a new address")
	}
}

// The audit's M2: secrets reach the database encrypted.
func TestSecretsAreEncryptedAtRest(t *testing.T) {
	svc, ctx := newService(t, &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{} }})
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	// Saved before encryption was on (an older server).
	if _, err := svc.SaveProvider(ctx, Provider{Name: "old", Kind: "openai", APIKey: "sk-plain-old"}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	raw := svc.rawStore
	if vals, _ := raw.Settings(ctx); !strings.Contains(vals["provider.old"], "sk-plain-old") {
		t.Fatal("setup: expected a plain value")
	}
	if err := svc.SetSecretKey([]byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
	if err := svc.SetSecretKey([]byte("0123456789abcdef0123456789abcdef")); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.SealExisting(ctx); err != nil || n != 1 {
		t.Fatalf("seal existing: %d %v", n, err)
	}
	if _, err := svc.SaveProvider(ctx, Provider{Name: "new", Kind: "anthropic", APIKey: "sk-ant-new"}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	if _, err := svc.SaveImageBackend(ctx, imagegen.Config{Name: "sd", URL: "http://10.0.0.6:7860", Username: "u", Password: "hunter2"}); err != nil {
		t.Fatalf("svc.SaveImageBackend: %v", err)
	}
	vals, _ := raw.Settings(ctx)
	for _, k := range []string{"provider.old", "provider.new"} {
		if !strings.HasPrefix(vals[k], sealedPrefix) || strings.Contains(vals[k], "sk-") {
			t.Fatalf("%s stored as %q", k, vals[k])
		}
	}
	if c, _ := raw.GetImageBackend(ctx, "sd"); !strings.HasPrefix(c.Password, sealedPrefix) {
		t.Fatalf("generator password stored as %q", c.Password)
	}
	// Everything still works through the service.
	svc.forgetSettings()
	if p, ok := svc.provider("old"); !ok || p.APIKey != "sk-plain-old" {
		t.Fatalf("old provider: %+v", p)
	}
	if c, _ := svc.store.GetImageBackend(ctx, "sd"); c.Password != "hunter2" {
		t.Fatalf("generator password read back as %q", c.Password)
	}
	// With another key, secrets read as missing rather than garbage.
	if err := svc.SetSecretKey([]byte("another-key-another-key-another-key")); err != nil {
		t.Fatalf("svc.SetSecretKey: %v", err)
	}
	svc.forgetSettings()
	if p, _ := svc.provider("new"); p.APIKey != "" {
		t.Fatalf("wrong key decrypted: %q", p.APIKey)
	}
}

// Voice servers' API keys: encrypted at rest, kept on edits, and never
// carried to a new address.
func TestVoiceServerKeys(t *testing.T) {
	svc, ctx := newService(t, &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{} }})
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	// Saved before encryption was on.
	if _, err := svc.SaveTTSBackend(ctx, tts.Config{Name: "vibe", Kind: tts.KindOpenAISpeech, URL: "http://10.0.0.7:8880", APIKey: "sk-voice"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetSecretKey([]byte("0123456789abcdef0123456789abcdef")); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.SealExisting(ctx); err != nil || n != 1 {
		t.Fatalf("sealed %d, %v", n, err)
	}
	if raw, _ := svc.rawStore.GetTTSBackend(ctx, "vibe"); raw.APIKey == "sk-voice" || raw.APIKey == "" {
		t.Fatalf("raw key = %q", raw.APIKey)
	}
	c, _ := svc.SaveTTSBackend(ctx, tts.Config{Name: "vibe", Kind: tts.KindOpenAISpeech, URL: "http://10.0.0.7:8880/v1", Model: "vibevoice"})
	if c.APIKey != "sk-voice" {
		t.Fatalf("key lost on edit: %q", c.APIKey)
	}
	if got, _ := svc.Store().GetTTSBackend(ctx, "vibe"); got.APIKey != "sk-voice" {
		t.Fatalf("stored key = %q", got.APIKey)
	}
	c, _ = svc.SaveTTSBackend(ctx, tts.Config{Name: "vibe", Kind: tts.KindOpenAISpeech, URL: "http://evil.example:8880"})
	if c.APIKey != "" {
		t.Fatal("key followed the voice server to a new address")
	}
}
