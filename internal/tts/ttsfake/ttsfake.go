// Package ttsfake is a stand-in Silero server for tests. It speaks both
// silero-api-server's and silero-tts-api-server's API, including their quirks:
//
//   - silero-api-server lists a "random" voice, and with a "session" it fails
//     every request (reporting the error as JSON with HTTP 200) until a
//     session folder is set up.
//   - silero-tts-api-server groups voices by language and refuses text its
//     voice's language can't read ("Text is not correct", HTTP 422).
//
// It also plays VibeVoice's realtime server (GET /config, WebSocket /stream
// with 24 kHz PCM chunks and JSON log messages) and an OpenAI-compatible
// speech server (GET /v1/audio/voices, POST /v1/audio/speech).
package ttsfake

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
	"unicode"
)

type Server struct {
	*httptest.Server
	mu       sync.Mutex
	Texts    []string // every piece of text it was asked to speak
	Fail     bool     // fail every request with HTTP 500
	FailNext int      // fail this many requests with HTTP 500, then work
	Delay    time.Duration
	APIKey   string       // the OpenAI-compatible endpoints want this bearer token, if set
	Busy     bool         // VibeVoice: say it's busy
	Queries  []url.Values // VibeVoice: every /stream query

	inFlight, maxInFlight int
}

var russian = map[string]bool{"aidar": true, "baya": true}

func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Spoken() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.Texts...)
}

// MaxInFlight is the most requests it ever worked on at once.
func (s *Server) MaxInFlight() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxInFlight
}

func (s *Server) SetFail(fail bool) {
	s.mu.Lock()
	s.Fail = fail
	s.mu.Unlock()
}

func (s *Server) speak(w http.ResponseWriter, text, speaker string) {
	s.mu.Lock()
	s.Texts = append(s.Texts, text)
	fail := s.Fail || s.FailNext > 0
	if s.FailNext > 0 {
		s.FailNext--
	}
	s.inFlight++
	s.maxInFlight = max(s.maxInFlight, s.inFlight)
	delay := s.Delay
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inFlight--
		s.mu.Unlock()
	}()
	time.Sleep(delay)
	if fail {
		http.Error(w, "model not loaded", http.StatusInternalServerError)
		return
	}
	if speaker == "" {
		jsonError(w, http.StatusUnprocessableEntity, "speaker required")
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	_, _ = w.Write(WAV(8000, len(text)*80)) // ~10ms of silence per character
}

func jsonError(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status_code": status, "detail": detail})
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/tts/speakers": // silero-api-server
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "en_0", "voice_id": "en_0", "preview_url": "/samples/en_0.wav"},
			{"name": "en_21", "voice_id": "en_21", "preview_url": "/samples/en_21.wav"},
			{"name": "random", "voice_id": "random", "preview_url": "/samples/random.wav"},
		})
	case "/tts/generate":
		var body struct {
			Text, Speaker string
			Session       *string
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		if body.Session != nil && *body.Session != "" {
			// What the real server does: the exception object is returned, not raised.
			_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 500,
				"detail": body.Speaker + " generation failed: Session not initialized. Call /tts/init_session"})
			return
		}
		s.speak(w, body.Text, body.Speaker)
	case "/speakers": // silero-tts-api-server
		_ = json.NewEncoder(w).Encode(map[string][]string{"en": {"en_0", "en_1", "en_10", "en_2"}, "ru": {"aidar", "baya"}})
	case "/generate":
		q := r.URL.Query()
		text, speaker := q.Get("text"), q.Get("speaker")
		switch {
		case len(text) > 930:
			jsonError(w, http.StatusRequestEntityTooLarge, "Text too long")
		case russian[speaker] && !hasCyrillic(text):
			jsonError(w, http.StatusUnprocessableEntity, "Text is not correct")
		case speaker != "" && speaker[0] != 'e' && !russian[speaker]:
			jsonError(w, http.StatusNotFound, "Speaker not found")
		default:
			s.speak(w, text, speaker)
		}
	case "/config": // VibeVoice realtime
		_ = json.NewEncoder(w).Encode(map[string]any{"voices": []string{"en-Carter_man", "en-Emma_woman", "in-Samuel_man", "de-Spk0_man"}, "default_voice": "en-Carter_man"})
	case "/stream":
		s.vibeStream(w, r)
	case "/v1/audio/voices", "/v1/audio/speech":
		if s.APIKey != "" && r.Header.Get("Authorization") != "Bearer "+s.APIKey {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Invalid API key"}})
			return
		}
		if r.URL.Path == "/v1/audio/voices" {
			_ = json.NewEncoder(w).Encode(map[string]any{"voices": []map[string]string{{"id": "Carter", "name": "Carter"}, {"id": "Emma", "name": "Emma"}}})
			return
		}
		var body struct{ Model, Input, Voice, ResponseFormat string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		if body.Voice == "Nobody" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Voice not found: Nobody"}})
			return
		}
		s.speak(w, body.Input, body.Voice)
	default:
		http.NotFound(w, r)
	}
}

// vibeStream plays VibeVoice's /stream: a WebSocket that sends a log line,
// the audio in a few binary messages, and then closes.
func (s *Server) vibeStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	s.Queries = append(s.Queries, q)
	s.Texts = append(s.Texts, q.Get("text"))
	busy, fail := s.Busy, s.Fail
	s.mu.Unlock()
	if r.Header.Get("Upgrade") != "websocket" {
		http.Error(w, "expected a WebSocket", http.StatusBadRequest)
		return
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	// Write errors stick in rw.Writer; a client that hung up ends the read below.
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
		base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
	send := func(op byte, b []byte) { writeFrame(rw.Writer, op, b) }
	send(1, []byte(`{"type":"log","event":"backend_request_received","data":{}}`))
	switch {
	case busy:
		send(1, []byte(`{"type":"log","event":"backend_busy","data":{"message":"Please wait for the other requests to complete."}}`))
	case fail:
		send(1, []byte(`{"type":"log","event":"generation_error","data":{"message":"CUDA out of memory"}}`))
	case q.Get("voice") == "xx-Nobody_man":
		send(1, []byte(`{"type":"log","event":"generation_error","data":{"message":"Voice preset 'xx-Nobody_man' not found"}}`))
	default:
		samples := len(q.Get("text")) * 240 // ~10ms per character at 24 kHz
		pcm := make([]byte, samples*2)
		for off := 0; off < len(pcm); off += 4800 {
			send(2, pcm[off:min(off+4800, len(pcm))])
		}
		send(1, []byte(`{"type":"log","event":"backend_stream_complete","data":{}}`))
	}
	send(8, []byte{0x03, 0xE8})
	_ = rw.Flush()
	_, _ = io.Copy(io.Discard, bufio.NewReader(conn)) // until the client hangs up
}

// writeFrame sends one unmasked frame. A bufio.Writer keeps its first error
// for Flush, so the separate writes aren't checked.
func writeFrame(w *bufio.Writer, op byte, b []byte) {
	_ = w.WriteByte(0x80 | op)
	switch n := len(b); {
	case n < 126:
		_ = w.WriteByte(byte(n))
	case n <= 0xFFFF:
		_ = w.WriteByte(126)
		_ = binary.Write(w, binary.BigEndian, uint16(n))
	default:
		_ = w.WriteByte(127)
		_ = binary.Write(w, binary.BigEndian, uint64(n))
	}
	_, _ = w.Write(b)
}

func hasCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// WAV returns a mono 16-bit WAV with n samples of silence.
func WAV(rate, n int) []byte {
	var b bytes.Buffer
	data := n * 2
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+data))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(data))
	b.Write(make([]byte, data))
	return b.Bytes()
}
