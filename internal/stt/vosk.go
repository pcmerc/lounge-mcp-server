package stt

// Vosk's server (github.com/alphacep/vosk-server, port 2700) speaks only
// WebSocket: send {"config": {"sample_rate": N}}, then the raw 16-bit PCM in
// chunks (it answers each with a partial or a finished phrase), then
// {"eof" : 1}, which it answers with the last phrase. The small client
// below is enough for that exchange.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"mcpserver/internal/wsclient"
)

const (
	voskChunk = 8000 // a quarter second of 16 kHz audio, as vosk-server's own clients send
)

func (c *Client) transcribeVosk(ctx context.Context, wav []byte) (string, error) {
	pcm, rate, err := pcm16(wav)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.TimeoutSec)*time.Second)
	defer cancel()
	ws, err := wsclient.Dial(ctx, c.cfg.URL)
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s took longer than %d seconds", c.cfg.Name, c.cfg.TimeoutSec)
		}
		return "", fmt.Errorf("can't reach %s: %w", c.cfg.Name, err)
	}
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { _ = ws.Conn.SetDeadline(time.Now()) }) // ends a blocked read
	defer stop()

	var phrases []string
	take := func(msg []byte) (bool, error) {
		var r struct {
			Text    *string `json:"text"`
			Partial *string `json:"partial"`
		}
		if err := json.Unmarshal(msg, &r); err != nil {
			return false, fmt.Errorf("%s sent something that isn't a transcription: %s", c.cfg.Name, clip(string(msg)))
		}
		if r.Text != nil {
			if t := strings.TrimSpace(*r.Text); t != "" {
				phrases = append(phrases, t)
			}
			return true, nil
		}
		return false, nil
	}
	fail := func(err error) (string, error) {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s took longer than %d seconds", c.cfg.Name, c.cfg.TimeoutSec)
		}
		return "", fmt.Errorf("%s: %w", c.cfg.Name, err)
	}
	if err := ws.Write(wsclient.OpText, []byte(fmt.Sprintf(`{"config": {"sample_rate": %d}}`, rate))); err != nil {
		return fail(err)
	}
	for off := 0; off < len(pcm); off += voskChunk {
		if err := ws.Write(wsclient.OpBinary, pcm[off:min(off+voskChunk, len(pcm))]); err != nil {
			return fail(err)
		}
		msg, err := ws.Read()
		if err != nil {
			return fail(err)
		}
		if _, err := take(msg); err != nil {
			return "", err
		}
	}
	if err := ws.Write(wsclient.OpText, []byte(`{"eof" : 1}`)); err != nil {
		return fail(err)
	}
	for { // the final phrase (some versions send a partial first)
		msg, err := ws.Read()
		if err != nil {
			return fail(err)
		}
		done, err := take(msg)
		if err != nil {
			return "", err
		}
		if done {
			break
		}
	}
	return CleanText(strings.Join(phrases, " ")), nil
}

// pcm16 finds the samples in a 16-bit mono PCM WAV, and its sample rate.
func pcm16(b []byte) ([]byte, int, error) {
	if !IsWAV(b) {
		return nil, 0, errors.New("the recording isn't a WAV file")
	}
	rate, ok := 0, false
	for i := 12; i+8 <= len(b); {
		id, size := string(b[i:i+4]), int(binary.LittleEndian.Uint32(b[i+4:i+8]))
		body := b[i+8:]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, 0, errors.New("the recording's format is unreadable")
			}
			format, channels := binary.LittleEndian.Uint16(body[0:2]), binary.LittleEndian.Uint16(body[2:4])
			rate = int(binary.LittleEndian.Uint32(body[4:8]))
			bits := binary.LittleEndian.Uint16(body[14:16])
			if format != 1 || channels != 1 || bits != 16 {
				return nil, 0, errors.New("Vosk needs 16-bit mono PCM audio") //nolint:staticcheck // ST1005: a name
			}
			ok = true
		case "data":
			if !ok || rate <= 0 {
				return nil, 0, errors.New("the recording's format is unreadable")
			}
			n := size
			if n <= 0 || n > len(body) {
				n = len(body)
			}
			return body[:n&^1], rate, nil
		}
		if size < 0 || i+8+size > len(b) {
			break
		}
		i += 8 + size + size%2
	}
	return nil, 0, errors.New("the recording has no audio")
}
