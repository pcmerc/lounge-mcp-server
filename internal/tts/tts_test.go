package tts

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/tts/ttsfake"
)

func TestSpeechText(t *testing.T) {
	in := "**Hey** @ann! See https://example.com and [the docs](https://x.y/z).\n```go\nfmt.Println(1)\n```\nIt costs $1,250.50 & 3% more 🎷\n[image: a beach]"
	got := SpeechText(in, true)
	for _, bad := range []string{"**", "https", "Println", "🎷", "[image", "@"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q left in %q", bad, got)
		}
	}
	for _, want := range []string{"Hey ann", "the docs", "one thousand two hundred fifty point five zero", "three percent", " and "} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if ru := SpeechText("Привет, 5 котов", false); !strings.Contains(ru, "Привет") || !strings.Contains(ru, "5") {
		t.Errorf("non-English text should keep its letters and digits: %q", ru)
	}
}

func TestLineBreaksAfterPunctuation(t *testing.T) {
	if got := SpeechText("How are you?\n\nFine.", true); got != "How are you? Fine" {
		t.Errorf("got %q", got)
	}
}

func TestNumbers(t *testing.T) {
	for in, want := range map[string]string{
		"0": "zero", "13": "thirteen", "40": "forty", "99": "ninety nine", "100": "one hundred",
		"2026": "two thousand twenty six", "1000000": "one million", "7.25": "seven point two five",
	} {
		if got := strings.TrimSpace(numberWords(in)); got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
}

func TestChunk(t *testing.T) {
	text := strings.Repeat("This is a sentence. ", 30) + strings.Repeat("word, ", 200)
	chunks := Chunk(text, 200)
	for _, c := range chunks {
		if len(c) > 200 {
			t.Fatalf("chunk too long (%d): %q", len(c), c[:40])
		}
	}
	if strings.Join(chunks, " ") == "" || len(chunks) < 5 {
		t.Fatalf("chunks: %d", len(chunks))
	}
	if !strings.HasSuffix(chunks[0], ".") {
		t.Errorf("first chunk should end at a sentence: %q", chunks[0])
	}
}

func TestJoinWAV(t *testing.T) {
	a, b := ttsfake.WAV(8000, 800), ttsfake.WAV(8000, 400)
	out, err := JoinWAV([][]byte{a, b}, 250*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	w, err := parseWAV(out)
	if err != nil {
		t.Fatal(err)
	}
	// 800 + 400 samples + 0.25s*8000 = 3200 samples, 2 bytes each
	if len(w.data) != (800+400+2000)*2 {
		t.Fatalf("data = %d bytes", len(w.data))
	}
	if size := binary.LittleEndian.Uint32(out[4:8]); int(size) != len(out)-8 {
		t.Fatalf("RIFF size %d, file %d", size, len(out))
	}
	if _, err := JoinWAV([][]byte{a, ttsfake.WAV(16000, 10)}, 0); err == nil {
		t.Error("joined different formats")
	}
}

func TestBothServerKinds(t *testing.T) {
	srv := ttsfake.New(t)
	for _, kind := range []string{KindSileroAPI, KindSileroTTSAPI} {
		cfg := Config{Name: "voices", Kind: kind, URL: srv.URL, ChunkChars: 100}
		if kind == KindSileroAPI {
			cfg.URL += "/tts/" // people often paste the /tts URL
		}
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		c := New(cfg)
		vs, err := c.Voices(context.Background())
		if err != nil || len(vs) < 2 {
			t.Fatalf("%s voices: %v %v", kind, vs, err)
		}
		for _, v := range vs {
			if v.ID == "random" {
				t.Errorf("%s: the random voice should be left out", kind)
			}
		}
		if vs[0].Language != "en" {
			t.Errorf("%s: English voices should come first: %v", kind, vs)
		}
		// silero-api-server fails every request that names a session it wasn't
		// told about, so none may be sent.
		wav, err := c.Speak(context.Background(), vs[0].ID, strings.Repeat("Hello there. ", 20))
		if err != nil || !isWAV(wav) {
			t.Fatalf("%s speak: %v", kind, err)
		}
	}
	if n := len(srv.Spoken()); n < 4 {
		t.Errorf("long text should be split into several requests, got %d", n)
	}
	srv.SetFail(true)
	cfg := Config{Name: "v", URL: srv.URL}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	if _, err := New(cfg).Speak(context.Background(), "en_0", "hi"); err == nil || !strings.Contains(err.Error(), "model not loaded") {
		t.Errorf("server error should come through: %v", err)
	}
}

func TestVoicesByLanguage(t *testing.T) {
	srv := ttsfake.New(t)
	cfg := Config{Name: "tw", Kind: KindSileroTTSAPI, URL: srv.URL}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	vs, err := New(cfg).Voices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, v := range vs {
		ids = append(ids, v.ID+":"+v.Language)
	}
	if got := strings.Join(ids, " "); got != "en_0:en en_1:en en_2:en en_10:en aidar:ru baya:ru" {
		t.Errorf("voices = %s", got)
	}
	// English text in a Russian voice is refused, and we can tell.
	_, err = New(cfg).Speak(context.Background(), "aidar", "Hello there")
	if !IsTextRefused(err) {
		t.Errorf("want a text-refused error, got %v", err)
	}
	if _, err := New(cfg).Speak(context.Background(), "aidar", "Привет"); err != nil {
		t.Errorf("Russian text in a Russian voice: %v", err)
	}
	if _, err := New(cfg).Speak(context.Background(), "zz_9", "Hello"); !IsUnknownVoice(err) {
		t.Errorf("want unknown-voice error, got %v", err)
	}
}

func TestRetryAfterCrash(t *testing.T) {
	srv := ttsfake.New(t)
	srv.FailNext = 1
	cfg := Config{Name: "tw", Kind: KindSileroTTSAPI, URL: srv.URL}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	if _, err := New(cfg).Speak(context.Background(), "en_0", "Hello"); err != nil {
		t.Fatalf("one failure should be retried: %v", err)
	}
	// Refusals aren't retried.
	n := len(srv.Spoken())
	if _, err := New(cfg).Speak(context.Background(), "aidar", "Hello"); !IsTextRefused(err) {
		t.Errorf("want a text-refused error, got %v", err)
	}
	if len(srv.Spoken()) != n {
		t.Error("a refused text was retried")
	}
}

func TestChunkLimitsPerKind(t *testing.T) {
	a := Config{Name: "a", Kind: KindSileroAPI, URL: "http://x:8001", ChunkChars: 800}
	b := Config{Name: "b", Kind: KindSileroTTSAPI, URL: "http://x:8000"}
	if err := a.Validate(); err != nil {
		t.Fatalf("a.Validate: %v", err)
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("b.Validate: %v", err)
	}
	if a.ChunkChars > 590 || b.ChunkChars != 800 {
		t.Errorf("chunk sizes: silero-api-server %d, silero-tts-api-server %d", a.ChunkChars, b.ChunkChars)
	}
}

func TestParseVoicesShapes(t *testing.T) {
	for in, want := range map[string]int{
		`["a","b"]`: 2, `[{"voice_id":"a"},{"name":"b"}]`: 2, `{"m1":["a","b"],"m2":["c"]}`: 3, `{"m1":[{"id":"a"}]}`: 1,
		`["en_0","random"]`: 1,
	} {
		if got := parseVoices([]byte(in)); len(got) != want {
			t.Errorf("%s -> %v", in, got)
		}
	}
	if v := parseVoices([]byte(`{"v4_ru":["aidar"],"v3_en":["en_5"]}`)); v[0].ID != "en_5" || v[1].Language != "ru" {
		t.Errorf("model-named groups: %v", v)
	}
}

func TestVibeVoice(t *testing.T) {
	srv := ttsfake.New(t)
	cfg := Config{Name: "vibe", Kind: KindVibeVoice, URL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/stream", CFGScale: 1.8, Steps: 8}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.URL != srv.URL || cfg.TimeoutSec != 300 || cfg.ChunkChars != 1000 {
		t.Fatalf("validated = %+v", cfg)
	}
	c := New(cfg)
	voices, err := c.Voices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	langs := map[string]string{}
	for _, v := range voices {
		langs[v.ID] = v.Language
	}
	if len(voices) != 4 || langs["en-Carter_man"] != "en" || langs["in-Samuel_man"] != "en" || langs["de-Spk0_man"] != "de" || voices[len(voices)-1].ID != "de-Spk0_man" {
		t.Fatalf("voices = %+v", voices)
	}
	wav, err := c.Speak(context.Background(), "en-Emma_woman", "Hello there, this is a longer sentence to read.")
	if err != nil {
		t.Fatal(err)
	}
	info, err := parseWAV(wav)
	if err != nil || binary.LittleEndian.Uint32(info.fmtChunk[4:8]) != 24000 || Duration(wav) < 400*time.Millisecond {
		t.Fatalf("wav: %v, %v", err, Duration(wav))
	}
	q := srv.Queries[0]
	if q.Get("voice") != "en-Emma_woman" || q.Get("cfg") != "1.8" || q.Get("steps") != "8" {
		t.Fatalf("query = %v", q)
	}

	if _, err := c.Speak(context.Background(), "xx-Nobody_man", "Hello there friend."); !IsUnknownVoice(err) {
		t.Fatalf("unknown voice: %v", err)
	}
	srv.Busy = true
	if _, err := c.Speak(context.Background(), "en-Carter_man", "Hello there friend."); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("busy: %v", err)
	}
	srv.Busy = false
	srv.SetFail(true)
	if _, err := c.Speak(context.Background(), "en-Carter_man", "Hello there friend."); err == nil || !strings.Contains(err.Error(), "CUDA out of memory") {
		t.Fatalf("failure: %v", err)
	}
}

func TestOpenAISpeech(t *testing.T) {
	srv := ttsfake.New(t)
	srv.APIKey = "sk-vibe"
	cfg := Config{Name: "vibe-api", Kind: KindOpenAISpeech, URL: srv.URL + "/v1", APIKey: "sk-vibe", CFGScale: 2, Steps: 3}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.URL != srv.URL || cfg.Model != "tts-1" || cfg.CFGScale != 0 || cfg.Steps != 0 {
		t.Fatalf("validated = %+v", cfg)
	}
	if r := cfg.Redacted(); r["has_api_key"] != true || r["api_key"] != nil || strings.Contains(fmt.Sprint(r), "sk-vibe") {
		t.Fatalf("redacted = %v", r)
	}
	c := New(cfg)
	voices, err := c.Voices(context.Background())
	if err != nil || len(voices) != 2 || voices[0].ID != "Carter" {
		t.Fatalf("voices = %+v, %v", voices, err)
	}
	wav, err := c.Speak(context.Background(), "Emma", "Hello there.")
	if err != nil || !isWAV(wav) {
		t.Fatal(err)
	}
	if _, err := c.Speak(context.Background(), "Nobody", "Hello there."); !IsUnknownVoice(err) {
		t.Fatalf("unknown voice: %v", err)
	}
	bad := cfg
	bad.APIKey = "wrong"
	if _, err := New(bad).Voices(context.Background()); err == nil || !strings.Contains(err.Error(), "Invalid API key") {
		t.Fatalf("bad key: %v", err)
	}
	// A server with no voice list gets OpenAI's voice names.
	other := Config{Name: "plain", Kind: KindOpenAISpeech, URL: srv.URL + "/nolist"}
	if err := other.Validate(); err != nil {
		t.Fatalf("other.Validate: %v", err)
	}
	if v, err := New(other).Voices(context.Background()); err != nil || len(v) != 6 || v[0].ID != "alloy" {
		t.Fatalf("fallback voices = %+v, %v", v, err)
	}
	// Settings for other kinds are dropped.
	silero := Config{Name: "s", Kind: KindSileroAPI, URL: srv.URL, APIKey: "x", Model: "m", Steps: 4}
	if err := silero.Validate(); err != nil {
		t.Fatalf("silero.Validate: %v", err)
	}
	if silero.APIKey != "" || silero.Model != "" || silero.Steps != 0 {
		t.Fatalf("silero kept VibeVoice settings: %+v", silero)
	}
	if err := (&Config{Name: "v", Kind: KindVibeVoice, URL: srv.URL, CFGScale: 9}).Validate(); err == nil {
		t.Fatal("cfg 9 allowed")
	}
}
