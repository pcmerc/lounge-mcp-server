// Package sttfake is a stand-in speech recognition server for tests. It
// speaks the OpenAI transcription API (also as an NVIDIA NIM: a language or a
// model is enough), whisper.cpp's /inference, and Vosk's WebSocket API.
package sttfake

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type Request struct {
	Path, Model, Language, Auth string
	Bytes                       int
	SampleRate                  int // Vosk
}

type Server struct {
	*httptest.Server
	mu       sync.Mutex
	Text     string // what it "hears"
	APIKey   string // required bearer token, if set
	Requests []Request
}

func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{Text: "Hello there, how are you today?"}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Last() Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Requests) == 0 {
		return Request{}
	}
	return s.Requests[len(s.Requests)-1]
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.vosk(w, r)
		return
	}
	if r.URL.Path != "/v1/audio/transcriptions" && r.URL.Path != "/inference" {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, `{"error":"bad form"}`, http.StatusBadRequest)
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, `{"error":"file missing"}`, http.StatusBadRequest)
		return
	}
	data, _ := io.ReadAll(f)
	s.mu.Lock()
	s.Requests = append(s.Requests, Request{Path: r.URL.Path, Model: r.FormValue("model"), Language: r.FormValue("language"),
		Auth: r.Header.Get("Authorization"), Bytes: len(data)})
	key, text := s.APIKey, s.Text
	s.mu.Unlock()
	if key != "" && r.Header.Get("Authorization") != "Bearer "+key {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
		return
	}
	if r.URL.Path == "/v1/audio/transcriptions" && r.FormValue("model") == "" && r.FormValue("language") == "" {
		http.Error(w, `{"detail":"model or language is required"}`, http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": " " + text + "\n"})
}

// vosk plays vosk-server: config, audio chunks (a reply to each), eof.
func (s *Server) vosk(w http.ResponseWriter, r *http.Request) {
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		base64.StdEncoding.EncodeToString(sum[:]))
	rw.Flush()
	send := func(v any) {
		b, _ := json.Marshal(v)
		// Write errors stick in rw and come out of Flush, which has nobody to
		// tell: a client that hung up stops the read loop below.
		_, _ = rw.Write([]byte{0x81, byte(len(b))}) // short replies only
		_, _ = rw.Write(b)
		_ = rw.Flush()
	}
	s.mu.Lock()
	words := strings.Fields(s.Text)
	s.mu.Unlock()
	half := len(words) / 2
	req := Request{Path: "ws"}
	chunks := 0
	for {
		op, payload, err := readFrame(rw.Reader)
		if err != nil {
			return
		}
		switch {
		case op == 8:
			return
		case op == 1 && strings.Contains(string(payload), "config"):
			var c struct {
				Config struct {
					SampleRate int `json:"sample_rate"`
				} `json:"config"`
			}
			_ = json.Unmarshal(payload, &c) // unreadable: the rate shows as 0 in Requests
			req.SampleRate = c.Config.SampleRate
		case op == 1 && strings.Contains(string(payload), "eof"):
			s.mu.Lock()
			s.Requests = append(s.Requests, req)
			s.mu.Unlock()
			send(map[string]string{"partial": ""})
			send(map[string]string{"text": strings.ToLower(strings.Join(words[half:], " "))})
		case op == 2:
			req.Bytes += len(payload)
			chunks++
			if chunks == 2 {
				send(map[string]string{"text": strings.ToLower(strings.Join(words[:half], " "))})
			} else {
				send(map[string]string{"partial": "hello"})
			}
		}
	}
}

func readFrame(r *bufio.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if h[1]&0x80 == 0 || n > 1<<20 {
		return 0, nil, fmt.Errorf("bad client frame")
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return 0, nil, err
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return 0, nil, err
	}
	for i := range p {
		p[i] ^= mask[i%4]
	}
	return h[0] & 0x0F, p, nil
}
