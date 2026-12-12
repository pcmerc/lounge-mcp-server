package tts

// Microsoft VibeVoice's realtime server (VibeVoice-Realtime-0.5B, started
// with demo/vibevoice_realtime_demo.py) speaks over a WebSocket:
//
//	GET /config                     {"voices": ["en-Carter_man", ...], "default_voice": "..."}
//	WS  /stream?text=…&voice=…&cfg=1.5&steps=5
//
// The stream sends the audio as binary messages of raw 24 kHz, 16-bit mono
// PCM, with JSON text messages in between ({"type": "log", "event": …}).
// It ends when the server closes the connection (some builds send
// {"type": "done"} first). The server makes one stream at a time and says
// it's busy otherwise.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/wsclient"
)

const vibeVoiceRate = 24000

func (c *Client) speakVibeVoice(ctx context.Context, speaker, text string) ([]byte, error) {
	u, err := url.Parse(c.cfg.URL)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/stream"
	q := url.Values{"text": {text}, "voice": {speaker}}
	if c.cfg.CFGScale > 0 {
		q.Set("cfg", strconv.FormatFloat(c.cfg.CFGScale, 'f', -1, 64))
	}
	if c.cfg.Steps > 0 {
		q.Set("steps", strconv.Itoa(c.cfg.Steps))
	}
	u.RawQuery = q.Encode()

	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.TimeoutSec)*time.Second)
	defer cancel()
	ws, err := wsclient.Dial(ctx, u.String())
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("can't reach %s: %w", c.cfg.Name, err)
	}
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { _ = ws.Conn.SetDeadline(time.Now()) }) // ends a blocked read
	defer stop()

	var pcm bytes.Buffer
	for {
		op, msg, err := ws.ReadMessage()
		if errors.Is(err, wsclient.ErrClosed) {
			break
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if pcm.Len() > 0 { // the server hung up without a goodbye after the audio
				break
			}
			return nil, fmt.Errorf("%s: %w", c.cfg.Name, err)
		}
		if op == wsclient.OpText {
			done, err := c.vibeVoiceEvent(msg)
			if err != nil {
				return nil, err
			}
			if done {
				break
			}
			continue
		}
		if pcm.Len()+len(msg) > maxAudioBytes {
			return nil, fmt.Errorf("%s sent too much audio", c.cfg.Name)
		}
		pcm.Write(msg)
	}
	if pcm.Len() < 2 {
		return nil, &serverError{status: 502, msg: fmt.Sprintf("%s returned no audio; check the voice and that the model loaded", c.cfg.Name)}
	}
	return pcmWAV(pcm.Bytes()[:pcm.Len()&^1], vibeVoiceRate), nil
}

// vibeVoiceEvent reads one status message: whether the stream is finished,
// or what went wrong.
func (c *Client) vibeVoiceEvent(msg []byte) (bool, error) {
	var e struct {
		Type    string          `json:"type"`
		Event   string          `json:"event"`
		Message string          `json:"message"`
		Error   any             `json:"error"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(msg, &e) != nil {
		return false, nil
	}
	kind := strings.ToLower(e.Type + " " + e.Event)
	switch {
	case strings.Contains(kind, "busy"):
		return false, &serverError{status: http.StatusServiceUnavailable, msg: fmt.Sprintf("%s is busy with another request", c.cfg.Name)}
	case strings.Contains(kind, "error") || strings.Contains(kind, "fail") || e.Error != nil:
		why := e.Message
		if why == "" && e.Error != nil {
			why = fmt.Sprint(e.Error)
		}
		if why == "" && len(e.Data) > 0 {
			var d struct {
				Message string `json:"message"`
				Error   string `json:"error"`
			}
			_ = json.Unmarshal(e.Data, &d) // unreadable: the event's name is used
			why = d.Message + d.Error
		}
		if why == "" {
			why = e.Event
		}
		why = clipText(why, 300)
		status := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(why), "voice") {
			status = http.StatusNotFound
			why = "voice not found: " + why
		}
		return false, &serverError{status: status, msg: fmt.Sprintf("%s couldn't read that aloud: %s", c.cfg.Name, why)}
	case e.Type == "done" || e.Type == "end" || e.Type == "complete" ||
		strings.Contains(kind, "stream_complete") || strings.Contains(kind, "generation_finished") || strings.Contains(kind, "generation_complete"):
		return true, nil
	}
	return false, nil
}

func clipText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// pcmWAV wraps raw 16-bit mono PCM in a WAV header.
func pcmWAV(pcm []byte, rate int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+len(pcm)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}
