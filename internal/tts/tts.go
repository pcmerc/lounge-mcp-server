// Package tts turns text into speech, through one of these servers:
//
//   - KindSileroAPI: silero-api-server (pip install silero-api-server; the one
//     SillyTavern uses). Default port 8001. POST /tts/generate, GET /tts/speakers.
//   - KindSileroTTSAPI: twirapp/silero-tts-api-server (Docker). Default port
//     8000. GET /generate, GET /speakers.
//   - KindVibeVoice: Microsoft VibeVoice's realtime server
//     (demo/vibevoice_realtime_demo.py, usually port 8765). GET /config lists
//     voices; WebSocket /stream sends 24 kHz 16-bit PCM.
//   - KindOpenAISpeech: any OpenAI-compatible speech server, such as the
//     VibeVoice wrappers (vibevoice-realtime-openai-api, usually port 8880).
//     POST /v1/audio/speech, GET /v1/audio/voices.
//
// Servers limit how much text one request may carry, so long text is split
// into sentences, spoken piece by piece, and joined into one WAV.
package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpserver/internal/netguard"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	KindSileroAPI    = "silero_api"     // silero-api-server
	KindSileroTTSAPI = "silero_tts_api" // twirapp/silero-tts-api-server
	KindVibeVoice    = "vibevoice"      // Microsoft VibeVoice realtime server (WebSocket)
	KindOpenAISpeech = "openai_speech"  // OpenAI-compatible /v1/audio/speech (VibeVoice wrappers and others)

	maxAudioBytes = 50 << 20
	maxTextChars  = 4000 // per message, after cleanup
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Config describes one TTS server. Admins manage these in the Lounge.
// APIKey is never sent back to browsers.
type Config struct {
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	URL        string    `json:"url"`
	SampleRate int       `json:"sample_rate,omitempty"`     // silero_tts_api: 8000, 24000 or 48000 (default 48000)
	ChunkChars int       `json:"chunk_chars,omitempty"`     // max characters per request (default 800)
	TimeoutSec int       `json:"timeout_seconds,omitempty"` // default 120 (VibeVoice: 300)
	Model      string    `json:"model,omitempty"`           // openai_speech: model name (default tts-1)
	APIKey     string    `json:"api_key,omitempty"`         // openai_speech: bearer token, if the server needs one
	CFGScale   float64   `json:"cfg_scale,omitempty"`       // vibevoice: guidance, 1-3 (0 = the server's default, 1.5)
	Steps      int       `json:"steps,omitempty"`           // vibevoice: diffusion steps, 1-20 (0 = the server's default, 5)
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
		c.Kind = KindSileroAPI
	case KindSileroAPI, KindSileroTTSAPI, KindVibeVoice, KindOpenAISpeech:
	default:
		return fmt.Errorf("kind must be %q, %q, %q or %q", KindSileroAPI, KindSileroTTSAPI, KindVibeVoice, KindOpenAISpeech)
	}
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err == nil && c.Kind == KindVibeVoice { // its web page's address; ws:// is taken to mean the same
		switch u.Scheme {
		case "ws":
			u.Scheme = "http"
		case "wss":
			u.Scheme = "https"
		}
	}
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("url must look like http://host:8001")
	}
	u.RawQuery, u.Fragment = "", ""
	c.URL = strings.TrimRight(u.String(), "/")
	// Accept the address with or without the API path people often paste.
	switch c.Kind {
	case KindSileroAPI: // silero-api-server lives under /tts
		c.URL = strings.TrimSuffix(c.URL, "/tts")
	case KindVibeVoice:
		for _, suffix := range []string{"/stream", "/config"} {
			c.URL = strings.TrimSuffix(c.URL, suffix)
		}
	case KindOpenAISpeech:
		for _, suffix := range []string{"/v1/audio/speech", "/v1/audio/voices", "/v1"} {
			c.URL = strings.TrimSuffix(c.URL, suffix)
		}
	}
	c.Model = strings.TrimSpace(c.Model)
	if c.Kind != KindOpenAISpeech {
		c.Model, c.APIKey = "", ""
	} else if c.Model == "" {
		c.Model = "tts-1"
	}
	if len(c.Model) > 200 || len(c.APIKey) > 500 {
		return errors.New("model or API key is too long")
	}
	if c.Kind != KindVibeVoice {
		c.CFGScale, c.Steps = 0, 0
	}
	if c.CFGScale != 0 && (c.CFGScale < 1 || c.CFGScale > 3) {
		return errors.New("guidance must be between 1 and 3 (or 0 for the server's default)")
	}
	if c.Steps < 0 || c.Steps > 20 {
		return errors.New("steps must be between 1 and 20 (or 0 for the server's default)")
	}
	switch c.SampleRate {
	case 0:
		c.SampleRate = 48000
	case 8000, 24000, 48000:
	default:
		return errors.New("sample rate must be 8000, 24000 or 48000")
	}
	// Each server has its own limit per request: silero-api-server splits
	// longer text itself but needs ffmpeg for that, and silero-tts-api-server
	// refuses more than 930 characters.
	maxChunk, defChunk := 900, 800
	switch c.Kind {
	case KindSileroAPI:
		maxChunk, defChunk = 590, 500
	case KindVibeVoice:
		// The text travels in the WebSocket address, which servers cap at a
		// few kilobytes. VibeVoice keeps its tone better over longer pieces.
		maxChunk, defChunk = 1500, 1000
	case KindOpenAISpeech:
		maxChunk, defChunk = 4000, 1500
	}
	switch {
	case c.ChunkChars == 0:
		c.ChunkChars = defChunk
	case c.ChunkChars < 100:
		return errors.New("chunk size must be at least 100 characters")
	case c.ChunkChars > maxChunk:
		c.ChunkChars = maxChunk
	}
	if c.TimeoutSec <= 0 {
		c.TimeoutSec = 120
		if c.Kind == KindVibeVoice || c.Kind == KindOpenAISpeech {
			c.TimeoutSec = 300 // a diffusion model; slower than Silero without a GPU
		}
	}
	if c.TimeoutSec > 600 {
		c.TimeoutSec = 600
	}
	return nil
}

// Redacted is what admins see: everything but the key itself.
func (c Config) Redacted() map[string]any {
	return map[string]any{"name": c.Name, "kind": c.Kind, "url": c.URL, "sample_rate": c.SampleRate,
		"chunk_chars": c.ChunkChars, "timeout_seconds": c.TimeoutSec, "model": c.Model, "has_api_key": c.APIKey != "",
		"cfg_scale": c.CFGScale, "steps": c.Steps, "created_at": c.CreatedAt, "updated_at": c.UpdatedAt}
}

type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second}}
}

// Voice is one speaker a server offers. Language is a Silero language code
// ("en", "ru", "de", ...) when known.
type Voice struct {
	ID       string `json:"id"`
	Language string `json:"language,omitempty"`
}

// LanguageName is a readable name for a Silero language code.
func LanguageName(code string) string {
	if n, ok := languageNames[code]; ok {
		return n
	}
	return code
}

var languageNames = map[string]string{
	"en": "English", "de": "German", "es": "Spanish", "fr": "French", "ru": "Russian",
	"it": "Italian", "ja": "Japanese", "ko": "Korean", "nl": "Dutch", "pl": "Polish", "pt": "Portuguese", "zh": "Chinese",
	"ua": "Ukrainian", "uk": "Ukrainian", "tt": "Tatar", "xal": "Kalmyk", "uz": "Uzbek", "indic": "Indic",
}

// Voices lists the voices the server offers, English first.
func (c *Client) Voices(ctx context.Context) ([]Voice, error) {
	path := "/tts/speakers"
	switch c.cfg.Kind {
	case KindSileroTTSAPI:
		path = "/speakers"
	case KindVibeVoice:
		path = "/config"
	case KindOpenAISpeech:
		path = "/v1/audio/voices"
	}
	body, _, err := c.get(ctx, path)
	var se *serverError
	if c.cfg.Kind == KindOpenAISpeech && errors.As(err, &se) && (se.status == http.StatusNotFound || se.status == http.StatusMethodNotAllowed) {
		// Not every OpenAI-compatible server lists its voices; OpenAI's own
		// names are the ones they all accept.
		return openAIVoices(), nil
	}
	if err != nil {
		return nil, err
	}
	voices := parseVoices(body)
	if len(voices) == 0 {
		return nil, fmt.Errorf("%s returned no voices", c.cfg.Name)
	}
	return voices, nil
}

func openAIVoices() []Voice {
	var out []Voice
	for _, n := range []string{"alloy", "echo", "fable", "onyx", "nova", "shimmer"} {
		out = append(out, Voice{ID: n})
	}
	return out
}

// parseVoices accepts the shapes these servers use: a list of names, a list
// of {voice_id|name|id} objects (silero-api-server), a map of language or
// model -> names (silero-tts-api-server: {"en": [...], "ru": [...]}), or
// {"voices": [...], ...} (VibeVoice's /config, OpenAI-style voice lists).
// "random" is left out: it picks a different voice every time.
func parseVoices(body []byte) []Voice {
	seen := map[string]bool{}
	var out []Voice
	add := func(id, lang string) {
		id = strings.TrimSpace(id)
		if id == "" || id == "random" || seen[id] {
			return
		}
		seen[id] = true
		if lang == "" {
			lang = guessLanguage(id)
		}
		out = append(out, Voice{ID: id, Language: lang})
	}
	var names []string
	if json.Unmarshal(body, &names) == nil {
		for _, n := range names {
			add(n, "")
		}
		return sortVoices(out)
	}
	var objs []map[string]any
	if json.Unmarshal(body, &objs) == nil {
		for _, o := range objs {
			lang := ""
			for _, k := range []string{"language", "lang"} {
				if v, ok := o[k].(string); ok && len(v) >= 2 {
					lang = normalLanguage(strings.ToLower(v[:2]))
					break
				}
			}
			for _, k := range []string{"voice_id", "speaker", "id", "name"} {
				if v, ok := o[k].(string); ok && v != "" {
					add(v, lang)
					break
				}
			}
		}
		return sortVoices(out)
	}
	var groups map[string]json.RawMessage
	if json.Unmarshal(body, &groups) == nil {
		for _, k := range []string{"voices", "speakers", "data"} {
			if raw, ok := groups[k]; ok {
				return parseVoices(raw)
			}
		}
		for group, raw := range groups {
			lang := languageOfGroup(group)
			for _, v := range parseVoices(raw) {
				add(v.ID, lang)
			}
		}
	}
	return sortVoices(out)
}

// languageOfGroup turns "en", "v3_en" or "v4_ru" into "en" / "ru".
func languageOfGroup(g string) string {
	g = strings.ToLower(g)
	if i := strings.LastIndexByte(g, '_'); i >= 0 && strings.HasPrefix(g, "v") {
		g = g[i+1:]
	}
	return g
}

// vibeVoiceRe matches VibeVoice's voice names: "en-Carter_man",
// "de-Spk0_woman". The part before the dash is the language.
var vibeVoiceRe = regexp.MustCompile(`^([a-z]{2})-[A-Za-z0-9]+_(?:man|woman)$`)

func guessLanguage(id string) string {
	if strings.HasPrefix(id, "en_") || id == "lj" {
		return "en"
	}
	if m := vibeVoiceRe.FindStringSubmatch(id); m != nil {
		return normalLanguage(m[1])
	}
	return ""
}

// normalLanguage turns the country-style codes some voice packs use into
// language codes.
func normalLanguage(code string) string {
	switch code {
	case "in": // VibeVoice's Samuel: Indian English
		return "en"
	case "jp":
		return "ja"
	case "kr":
		return "ko"
	case "sp":
		return "es"
	case "cn":
		return "zh"
	}
	return code
}

// sortVoices puts English first, then other languages, keeping each
// language's voices in natural order (en_2 before en_10).
func sortVoices(v []Voice) []Voice {
	rank := func(l string) string {
		if l == "en" {
			return "0"
		}
		return "1" + l
	}
	sort.SliceStable(v, func(i, j int) bool {
		if a, b := rank(v[i].Language), rank(v[j].Language); a != b {
			return a < b
		}
		return naturalLess(v[i].ID, v[j].ID)
	})
	return v
}

func naturalLess(a, b string) bool {
	pa, na := splitNum(a)
	pb, nb := splitNum(b)
	if pa != pb || na < 0 || nb < 0 {
		return a < b
	}
	return na < nb
}

func splitNum(s string) (string, int) {
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	if i == len(s) {
		return s, -1
	}
	n := 0
	for _, r := range s[i:] {
		n = n*10 + int(r-'0')
	}
	return s[:i], n
}

// Speak turns text into one WAV. The text should already be cleaned with
// SpeechText.
func (c *Client) Speak(ctx context.Context, speaker, text string) ([]byte, error) {
	if strings.TrimSpace(speaker) == "" {
		return nil, errors.New("no voice chosen")
	}
	chunks := Chunk(text, c.cfg.ChunkChars)
	if len(chunks) == 0 {
		return nil, errors.New("there's nothing to read aloud")
	}
	var parts [][]byte
	for _, ch := range chunks {
		wav, err := c.speakOne(ctx, speaker, ch)
		if err != nil {
			return nil, err
		}
		parts = append(parts, wav)
	}
	return JoinWAV(parts, 250*time.Millisecond)
}

func (c *Client) speakOne(ctx context.Context, speaker, text string) ([]byte, error) {
	wav, err := c.speakOnce(ctx, speaker, text)
	var se *serverError
	if err != nil && ctx.Err() == nil && (!errors.As(err, &se) || se.status >= 500) {
		// A crashed or restarting server (common when it runs under emulation)
		// often works on a second try.
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, err
		}
		wav, err = c.speakOnce(ctx, speaker, text)
	}
	return wav, err
}

func (c *Client) speakOnce(ctx context.Context, speaker, text string) ([]byte, error) {
	var (
		body  []byte
		ctype string
		err   error
	)
	switch c.cfg.Kind {
	case KindVibeVoice:
		return c.speakVibeVoice(ctx, speaker, text)
	case KindOpenAISpeech:
		body, ctype, err = c.post(ctx, "/v1/audio/speech", map[string]any{
			"model": c.cfg.Model, "input": text, "voice": speaker, "response_format": "wav"})
	case KindSileroTTSAPI:
		q := url.Values{"text": {text}, "speaker": {speaker}, "sample_rate": {fmt.Sprint(c.cfg.SampleRate)}}
		body, ctype, err = c.get(ctx, "/generate?"+q.Encode())
	default:
		// session stays null: with a session, silero-api-server also files a
		// copy under a session folder that must be set up first, and fails
		// every request when it isn't.
		body, ctype, err = c.post(ctx, "/tts/generate", map[string]any{"speaker": speaker, "text": text, "session": nil})
	}
	if err != nil {
		return nil, err
	}
	if !isWAV(body) {
		// silero-api-server reports failures as JSON with HTTP 200.
		if d := detail(body); d != "" {
			return nil, &serverError{status: 500, msg: fmt.Sprintf("%s couldn't read that aloud: %s", c.cfg.Name, d)}
		}
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return nil, fmt.Errorf("%s didn't return audio (%s): %s", c.cfg.Name, ctype, msg)
	}
	return body, nil
}

// serverError is a reply from the voice server itself (as opposed to not
// reaching it).
type serverError struct {
	status int
	msg    string
}

func (e *serverError) Error() string { return e.msg }

// IsTextRefused reports whether the server said it can't read this text with
// this voice (usually text in another language or alphabet).
func IsTextRefused(err error) bool {
	var se *serverError
	if !errors.As(err, &se) {
		return false
	}
	m := strings.ToLower(se.msg)
	return se.status == http.StatusUnprocessableEntity && strings.Contains(m, "text") && !strings.Contains(m, "voice") ||
		strings.Contains(m, "text is not correct") || strings.Contains(m, "text not correct")
}

// IsUnknownVoice reports whether the server doesn't have that voice.
func IsUnknownVoice(err error) bool {
	var se *serverError
	if !errors.As(err, &se) {
		return false
	}
	m := strings.ToLower(se.msg)
	return strings.Contains(m, "speaker not found") || strings.Contains(m, "voice not found") ||
		strings.Contains(m, "unknown voice") || strings.Contains(m, "voice preset") && strings.Contains(m, "not")
}

// detail pulls the message out of a FastAPI/Litestar error body, or an
// OpenAI-style one ({"error": {"message": ...}}).
func detail(body []byte) string {
	var e struct {
		Detail any             `json:"detail"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	if e.Detail == nil && len(e.Error) > 0 {
		var o struct {
			Message string `json:"message"`
		}
		var str string
		if json.Unmarshal(e.Error, &o) == nil && o.Message != "" {
			return clipText(o.Message, 300)
		} else if json.Unmarshal(e.Error, &str) == nil && str != "" {
			return clipText(str, 300)
		}
	}
	if e.Detail == nil {
		return ""
	}
	switch d := e.Detail.(type) {
	case string:
		if len(d) > 300 {
			d = d[:300] + "…"
		}
		return d
	default:
		b, _ := json.Marshal(d)
		if len(b) > 300 {
			b = append(b[:300], "…"...)
		}
		return string(b)
	}
}

func (c *Client) get(ctx context.Context, path string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.URL+path, nil)
	if err != nil {
		return nil, "", err
	}
	c.auth(req)
	return c.do(req)
}

func (c *Client) auth(req *http.Request) {
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
}

func (c *Client) post(ctx context.Context, path string, v any) ([]byte, string, error) {
	b, _ := json.Marshal(v)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+path, bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)
	return c.do(req)
}

func (c *Client) do(req *http.Request) ([]byte, string, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("can't reach %s: %w", c.cfg.Name, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAudioBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) > maxAudioBytes {
		return nil, "", fmt.Errorf("%s sent too much audio", c.cfg.Name)
	}
	if resp.StatusCode == http.StatusNotFound && detail(body) == "" {
		return nil, "", &serverError{status: 404, msg: fmt.Sprintf("%s has no %s endpoint; check the server type and address", c.cfg.Name, req.URL.Path)}
	}
	if resp.StatusCode >= 300 {
		msg := detail(body)
		if msg == "" {
			msg = strings.TrimSpace(string(body))
			if len(msg) > 300 {
				msg = msg[:300] + "…"
			}
		}
		return nil, "", &serverError{status: resp.StatusCode, msg: fmt.Sprintf("%s returned HTTP %d: %s", c.cfg.Name, resp.StatusCode, msg)}
	}
	return body, resp.Header.Get("Content-Type"), nil
}

// ---------------------------------------------------------------- text

var (
	codeBlockRe  = regexp.MustCompile("(?s)```.*?```")
	inlineCodeRe = regexp.MustCompile("`([^`]*)`")
	mdLinkRe     = regexp.MustCompile(`\[([^\]]+)\]\((?:https?://)[^)]+\)`)
	urlRe        = regexp.MustCompile(`https?://\S+`)
	markerRe     = regexp.MustCompile(`(?i)\[(?:image|img|picture|photo)\s*:[^\]]*\]`)
	mentionRe    = regexp.MustCompile(`(^|\s)@([A-Za-z0-9_.-]+)`)
	symbolRe     = regexp.MustCompile(`[*_#>~|=<\[\]{}\\^]+`)
	spaceRe      = regexp.MustCompile(`[ \t]+`)
	numberRe     = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)
)

// SpeechText turns a chat message into something pleasant to listen to:
// no markdown, code, links or emoji. For English voices, numbers become
// words, because Silero's English models skip digits.
func SpeechText(s string, english bool) string {
	s = codeBlockRe.ReplaceAllString(s, " ")
	s = markerRe.ReplaceAllString(s, " ")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = urlRe.ReplaceAllString(s, " ")
	s = inlineCodeRe.ReplaceAllString(s, "$1")
	s = mentionRe.ReplaceAllString(s, "$1$2")
	s = strings.NewReplacer("&", " and ", "%", " percent", "+", " plus ", "—", ", ", "–", ", ", "…", "...").Replace(s)
	s = symbolRe.ReplaceAllString(s, " ")
	if english {
		s = numberRe.ReplaceAllStringFunc(s, numberWords)
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(". ")
		case r < 0x2000 || r == '’' || r == '‘' || r == '“' || r == '”':
			b.WriteRune(r)
		default:
			b.WriteRune(' ') // emoji and other symbols
		}
	}
	s = spaceRe.ReplaceAllString(b.String(), " ")
	s = regexp.MustCompile(`(\s*\.\s*){2,}`).ReplaceAllString(s, ". ")
	s = regexp.MustCompile(`([!?,;:])\s*\.`).ReplaceAllString(s, "$1") // "today?\n" read as "today?", not "today?."
	s = strings.Trim(s, " .")
	if len(s) > maxTextChars {
		s = s[:maxTextChars]
	}
	return s
}

// Chunk splits text into pieces of at most max characters, at sentence
// boundaries where possible, then commas, then spaces.
func Chunk(text string, max int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	sentences := regexp.MustCompile(`[^.!?]+[.!?]*\s*`).FindAllString(text, -1)
	var out []string
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, t)
		}
		cur.Reset()
	}
	for _, s := range sentences {
		for len(s) > max { // one very long sentence: break it up
			cut := strings.LastIndexAny(s[:max], ",;:")
			if cut < max/3 {
				cut = strings.LastIndex(s[:max], " ")
			}
			if cut <= 0 {
				cut = max
			}
			flush()
			out = append(out, strings.TrimSpace(s[:cut+1]))
			s = s[cut+1:]
		}
		if cur.Len()+len(s) > max {
			flush()
		}
		cur.WriteString(s)
	}
	flush()
	return out
}
