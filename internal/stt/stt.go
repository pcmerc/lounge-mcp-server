// Package stt turns speech into text. It speaks four kinds of server:
//
//   - KindOpenAI: the OpenAI audio API, POST /v1/audio/transcriptions.
//     Speaches (faster-whisper, Distil-Whisper), LocalAI (whisper.cpp,
//     Moonshine, Parakeet, Qwen3-ASR), vLLM (Qwen3-ASR), OpenAI and Groq.
//   - KindWhisperCpp: whisper.cpp's whisper-server, POST /inference
//     (Whisper and Distil-Whisper ggml models).
//   - KindNVIDIA: an NVIDIA speech NIM (Parakeet, Canary). Same path as
//     OpenAI's, but languages are BCP-47 (en-US) and no model is required.
//   - KindVosk: vosk-server's WebSocket API (ws://host:2700).
//
// The browser sends 16 kHz mono 16-bit WAV, which all of them read.
package stt

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpserver/internal/netguard"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	KindOpenAI     = "openai"
	KindWhisperCpp = "whisper_cpp"
	KindNVIDIA     = "nvidia"
	KindVosk       = "vosk"

	MaxAudioBytes = 25 << 20 // about 13 minutes of 16 kHz mono WAV
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var langRe = regexp.MustCompile(`^[a-z]{2,3}$`)

// Config describes one speech recognition server. Admins manage these in the
// Lounge. APIKey is never sent back to browsers.
type Config struct {
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	URL        string    `json:"url"`
	Model      string    `json:"model,omitempty"`    // openai: e.g. Systran/faster-whisper-large-v3, whisper-1; nvidia: optional
	APIKey     string    `json:"api_key,omitempty"`  // openai, nvidia: bearer token, if the server needs one
	Language   string    `json:"language,omitempty"` // default language (ISO 639-1, e.g. en); empty = detect
	TimeoutSec int       `json:"timeout_seconds,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (c *Config) Validate() error {
	if err := netguard.CheckURL(c.URL); err != nil {
		return err
	}
	c.Name = strings.TrimSpace(c.Name)
	if !nameRe.MatchString(c.Name) {
		return errors.New("name must be 1-64 letters, digits, '-' or '_'")
	}
	switch c.Kind {
	case "":
		c.Kind = KindOpenAI
	case KindOpenAI, KindWhisperCpp, KindNVIDIA, KindVosk:
	default:
		return fmt.Errorf("kind must be %q, %q, %q or %q", KindOpenAI, KindWhisperCpp, KindNVIDIA, KindVosk)
	}
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err == nil && c.Kind == KindVosk { // ws://host:2700; http:// is taken to mean the same
		switch u.Scheme {
		case "http":
			u.Scheme = "ws"
		case "https":
			u.Scheme = "wss"
		}
		if (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" || u.User != nil {
			return errors.New("address must look like ws://host:2700")
		}
	} else if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("address must look like http://host:8000")
	}
	c.URL = strings.TrimRight(u.String(), "/")
	// Accept the address with or without the API path people often paste.
	for _, suffix := range []string{"/v1/audio/transcriptions", "/v1", "/inference"} {
		c.URL = strings.TrimSuffix(c.URL, suffix)
	}
	c.Model = strings.TrimSpace(c.Model)
	switch c.Kind {
	case KindOpenAI:
		if c.Model == "" {
			c.Model = "whisper-1"
		}
	case KindWhisperCpp, KindVosk: // the server's loaded model is the one used
		c.Model, c.APIKey = "", ""
	}
	if len(c.Model) > 200 || len(c.APIKey) > 500 {
		return errors.New("model or API key is too long")
	}
	c.Language = strings.ToLower(strings.TrimSpace(c.Language))
	if c.Language == "auto" {
		c.Language = ""
	}
	if c.Language != "" && !langRe.MatchString(c.Language) {
		return errors.New("language must be a code like en or de, or empty to detect it")
	}
	if c.TimeoutSec <= 0 {
		c.TimeoutSec = 120
	}
	if c.TimeoutSec > 600 {
		c.TimeoutSec = 600
	}
	return nil
}

// Public is what non-admins see: no address or key.
func (c Config) Public() map[string]any {
	return map[string]any{"name": c.Name, "language": c.Language}
}

// Redacted is what admins see: everything but the key itself.
func (c Config) Redacted() map[string]any {
	return map[string]any{"name": c.Name, "kind": c.Kind, "url": c.URL, "model": c.Model, "language": c.Language,
		"timeout_seconds": c.TimeoutSec, "has_api_key": c.APIKey != "", "created_at": c.CreatedAt, "updated_at": c.UpdatedAt}
}

type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second}}
}

// IsWAV reports whether b looks like a WAV file.
func IsWAV(b []byte) bool {
	return len(b) >= 44 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

// WAVDuration is how long a PCM WAV plays (0 if unreadable).
func WAVDuration(b []byte) time.Duration {
	if !IsWAV(b) {
		return 0
	}
	var byteRate uint32
	for i := 12; i+8 <= len(b); {
		id, size := string(b[i:i+4]), int(binary.LittleEndian.Uint32(b[i+4:i+8]))
		body := b[i+8:]
		if id == "fmt " && len(body) >= 12 {
			byteRate = binary.LittleEndian.Uint32(body[8:12])
		}
		if id == "data" {
			n := min(size, len(body))
			if size <= 0 || size > len(body) { // streaming writers leave 0 or 0xFFFFFFFF
				n = len(body)
			}
			if byteRate == 0 {
				return 0
			}
			return time.Duration(float64(n) / float64(byteRate) * float64(time.Second))
		}
		if size < 0 || i+8+size > len(b) {
			return 0
		}
		i += 8 + size + size%2
	}
	return 0
}

// Transcribe turns a WAV recording into text. language overrides the
// server's default ("" = server default; "auto" = detect).
func (c *Client) Transcribe(ctx context.Context, wav []byte, language string) (string, error) {
	if !IsWAV(wav) {
		return "", errors.New("the recording isn't a WAV file")
	}
	lang := c.cfg.Language
	switch language = strings.ToLower(strings.TrimSpace(language)); {
	case language == "auto":
		lang = ""
	case langRe.MatchString(language):
		lang = language
	}
	if c.cfg.Kind == KindVosk {
		return c.transcribeVosk(ctx, wav) // the server's model decides the language
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	// The form is built in memory, where writes don't fail.
	fw, _ := mw.CreateFormFile("file", "speech.wav")
	_, _ = fw.Write(wav)
	path := "/v1/audio/transcriptions"
	switch c.cfg.Kind {
	case KindWhisperCpp:
		path = "/inference"
		_ = mw.WriteField("temperature", "0.0")
	case KindNVIDIA:
		// A NIM needs a language (BCP-47) or a model; the model wins.
		if c.cfg.Model != "" {
			_ = mw.WriteField("model", c.cfg.Model)
		}
		if lang != "" || c.cfg.Model == "" {
			_ = mw.WriteField("language", BCP47(lang))
		}
		lang = ""
	default:
		_ = mw.WriteField("model", c.cfg.Model)
		_ = mw.WriteField("temperature", "0")
	}
	_ = mw.WriteField("response_format", "json")
	if lang != "" {
		_ = mw.WriteField("language", lang)
	}
	mw.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+path, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("%s took longer than %d seconds", c.cfg.Name, c.cfg.TimeoutSec)
		}
		return "", fmt.Errorf("can't reach %s: %w", c.cfg.Name, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", fmt.Errorf("%s refused the request (HTTP %d): check its API key", c.cfg.Name, resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		return "", fmt.Errorf("%s has no %s endpoint; check the server type and address%s", c.cfg.Name, path, modelHint(data))
	case resp.StatusCode >= 300:
		return "", fmt.Errorf("%s returned HTTP %d: %s", c.cfg.Name, resp.StatusCode, errorText(data))
	}
	var out struct {
		Text  string `json:"text"`
		Error any    `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("%s sent something that isn't a transcription: %s", c.cfg.Name, errorText(data))
	}
	if out.Error != nil && out.Text == "" {
		return "", fmt.Errorf("%s couldn't transcribe: %s", c.cfg.Name, errorText(data))
	}
	return CleanText(out.Text), nil
}

func modelHint(body []byte) string {
	if t := strings.ToLower(errorText(body)); strings.Contains(t, "model") {
		return " (" + errorText(body) + ")"
	}
	return ""
}

// errorText pulls a readable message out of an error body.
func errorText(body []byte) string {
	var e map[string]any
	if json.Unmarshal(body, &e) == nil {
		for _, k := range []string{"error", "detail", "message"} {
			switch v := e[k].(type) {
			case string:
				return clip(v)
			case map[string]any:
				if m, ok := v["message"].(string); ok {
					return clip(m)
				}
			}
		}
	}
	return clip(strings.TrimSpace(string(body)))
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

// Whisper hallucinates stock phrases on silence or noise; those, and
// whisper.cpp's [BLANK_AUDIO]-style markers, are dropped.
var (
	markerRe    = regexp.MustCompile(`\[(?:BLANK_AUDIO|MUSIC|NOISE|SILENCE|INAUDIBLE|Music|Silence|Applause|Laughter)[^\]]*\]|\((?:music|silence|applause|inaudible|laughs?)\)`)
	spaceRe     = regexp.MustCompile(`\s+`)
	hallucinate = map[string]bool{
		"thanks for watching!": true, "thank you for watching.": true, "thanks for watching.": true,
		"subtitles by the amara.org community": true, ".": true, "...": true,
	}
)

// Qwen3-ASR's raw output starts "language English<asr_text>"; servers that
// pass it through unparsed leave that in.
var qwenRe = regexp.MustCompile(`(?i)^\s*(?:language\s+[a-z_-]*\s*)?<asr_text>|</?asr_text>`)

// CleanText tidies a transcription.
func CleanText(s string) string {
	s = qwenRe.ReplaceAllString(s, " ")
	s = markerRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
	if hallucinate[strings.ToLower(s)] {
		return ""
	}
	return s
}

// TestWAV is a short, quiet tone for checking a server (16 kHz mono).
func TestWAV(d time.Duration) []byte {
	const rate = 16000
	n := int(d.Seconds() * rate)
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+n*2))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(n*2))
	for i := 0; i < n; i++ {
		v := int16(0)
		if (i/40)%2 == 0 { // a faint 200 Hz square wave
			v = 300
		}
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	return b.Bytes()
}

// nimRegions is the region NVIDIA's speech models use for each language.
var nimRegions = map[string]string{
	"en": "en-US", "es": "es-US", "de": "de-DE", "fr": "fr-FR", "it": "it-IT", "pt": "pt-BR", "ja": "ja-JP",
	"ko": "ko-KR", "zh": "zh-CN", "ru": "ru-RU", "hi": "hi-IN", "ar": "ar-AR", "nl": "nl-NL", "pl": "pl-PL",
	"sv": "sv-SE", "tr": "tr-TR", "uk": "uk-UA", "cs": "cs-CZ", "da": "da-DK", "fi": "fi-FI", "el": "el-GR",
	"hu": "hu-HU", "ro": "ro-RO", "bg": "bg-BG", "hr": "hr-HR", "sk": "sk-SK", "sl": "sl-SI", "et": "et-EE",
	"lv": "lv-LV", "lt": "lt-LT", "mt": "mt-MT", "no": "nb-NO", "nb": "nb-NO", "vi": "vi-VN", "th": "th-TH",
	"id": "id-ID", "ms": "ms-MY", "he": "he-IL",
}

// BCP47 turns a language code (en) into the form NVIDIA's NIMs take (en-US).
// Empty means English, which every Parakeet and Canary model knows.
func BCP47(lang string) string {
	if lang == "" {
		return "en-US"
	}
	if r, ok := nimRegions[lang]; ok {
		return r
	}
	return lang + "-" + strings.ToUpper(lang)
}
