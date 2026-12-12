package chat

import (
	"context"
	"errors"
	"sync"
	"time"

	"mcpserver/internal/stt"
)

// Speech recognition (dictation): people talk, a Whisper server writes it
// down, and the text goes into their message box. Recordings and transcripts
// are never stored here; the audio goes only to the chosen server.

const maxRecording = 10 * time.Minute

var listenSlots = struct {
	mu sync.Mutex
	m  map[string]chan struct{}
}{m: map[string]chan struct{}{}}

// SaveSTTBackend validates and stores a server. An empty API key keeps the
// one already saved, so admins can edit settings without retyping it.
func (s *Service) SaveSTTBackend(ctx context.Context, c stt.Config) (stt.Config, error) {
	if err := c.Validate(); err != nil {
		return stt.Config{}, inputErr("%v", err)
	}
	if c.APIKey == "" {
		if old, err := s.store.GetSTTBackend(ctx, c.Name); err == nil && sameServer(old.URL, c.URL) {
			c.APIKey = old.APIKey
		}
	}
	return s.store.UpsertSTTBackend(ctx, c)
}

// STTProbe is what "Check connection" reports.
type STTProbe struct {
	SampleSeconds float64 `json:"sample_seconds"`
	TookSeconds   float64 `json:"took_seconds"`
	Heard         string  `json:"heard"`
}

// ProbeSTTBackend checks settings by transcribing a short test sound.
func (s *Service) ProbeSTTBackend(ctx context.Context, c stt.Config) (STTProbe, error) {
	if err := c.Validate(); err != nil {
		return STTProbe{}, inputErr("%v", err)
	}
	if c.APIKey == "" {
		if old, err := s.store.GetSTTBackend(ctx, c.Name); err == nil && sameServer(old.URL, c.URL) {
			c.APIKey = old.APIKey
		}
	}
	wav := stt.TestWAV(2 * time.Second)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSec)*time.Second)
	defer cancel()
	start := time.Now()
	text, err := stt.New(c).Transcribe(ctx, wav, "")
	if err != nil {
		return STTProbe{}, err
	}
	return STTProbe{SampleSeconds: 2, TookSeconds: time.Since(start).Seconds(), Heard: text}, nil
}

// sttBackendFor picks the server for a person: their choice, else the only
// (or first) one there is.
func (s *Service) sttBackendFor(ctx context.Context, p Profile) (stt.Config, error) {
	if p.SpeechBackend != "" {
		c, err := s.store.GetSTTBackend(ctx, p.SpeechBackend)
		if err == nil {
			return c, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return c, err
		}
	}
	list, err := s.store.ListSTTBackends(ctx)
	if err != nil {
		return stt.Config{}, err
	}
	if len(list) == 0 {
		return stt.Config{}, inputErr("there's no speech recognition server yet; an admin can add one under Speech recognition")
	}
	return list[0], nil
}

// Transcription is the result of Transcribe.
type Transcription struct {
	Text    string  `json:"text"`
	Server  string  `json:"server"`
	Seconds float64 `json:"seconds"` // length of the recording
}

// Transcribe turns a person's recording (16 kHz mono WAV) into text.
func (s *Service) Transcribe(ctx context.Context, userID string, wav []byte) (Transcription, error) {
	return s.transcribe(ctx, userID, wav, false)
}

// maxPartial: live words (TranscribePartial) stop after this much audio; the
// rest shows when the person stops.
const maxPartial = 60 * time.Second

// TranscribePartial is a quick look at a recording still going on, so the
// words show as they're said. It never waits for a busy server (a finished
// recording goes first): then it returns no text and the next try may.
func (s *Service) TranscribePartial(ctx context.Context, userID string, wav []byte) (Transcription, error) {
	if stt.IsWAV(wav) && stt.WAVDuration(wav) > maxPartial {
		return Transcription{}, inputErr("live words stop after a minute; the rest shows when you finish")
	}
	return s.transcribe(ctx, userID, wav, true)
}

func (s *Service) transcribe(ctx context.Context, userID string, wav []byte, partial bool) (Transcription, error) {
	if len(wav) > stt.MaxAudioBytes {
		return Transcription{}, inputErr("that recording is too long; keep it under 10 minutes")
	}
	if !stt.IsWAV(wav) {
		return Transcription{}, inputErr("the recording isn't a WAV file")
	}
	length := stt.WAVDuration(wav)
	switch {
	case length <= 0:
		return Transcription{}, inputErr("the recording couldn't be read")
	case length < 300*time.Millisecond:
		return Transcription{}, inputErr("that was too short to hear anything; hold the button a little longer")
	case length > maxRecording:
		return Transcription{}, inputErr("that recording is too long; keep it under 10 minutes")
	}
	var prof Profile
	if u, err := s.store.GetUser(ctx, userID); err == nil {
		prof = u.Profile
	}
	cfg, err := s.sttBackendFor(ctx, prof)
	if err != nil {
		return Transcription{}, err
	}

	listenSlots.mu.Lock()
	slot, ok := listenSlots.m[cfg.Name]
	if !ok {
		slot = make(chan struct{}, 2) // Whisper servers handle a couple at once well
		listenSlots.m[cfg.Name] = slot
	}
	listenSlots.mu.Unlock()
	if partial {
		select {
		case slot <- struct{}{}:
		default:
			return Transcription{Server: cfg.Name, Seconds: length.Seconds()}, nil // busy: skip this look
		}
	} else {
		select {
		case slot <- struct{}{}:
		case <-ctx.Done():
			return Transcription{}, ctx.Err()
		}
	}
	defer func() { <-slot }()

	tctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutSec)*time.Second)
	defer cancel()
	start := time.Now()
	text, err := stt.New(cfg).Transcribe(tctx, wav, prof.SpeechLanguage)
	took := time.Since(start)
	if err != nil {
		s.log.Printf("stt: %s: %.1fs of audio failed after %s: %v", cfg.Name, length.Seconds(), took.Round(time.Millisecond), err)
		return Transcription{}, err
	}
	if partial {
		return Transcription{Text: text, Server: cfg.Name, Seconds: length.Seconds()}, nil // not logged: many per recording
	}
	// The transcript itself isn't logged: it's what the person said.
	s.log.Printf("stt: %s: %.1fs of audio -> %d characters in %s", cfg.Name, length.Seconds(), len(text), took.Round(time.Millisecond))
	return Transcription{Text: text, Server: cfg.Name, Seconds: length.Seconds()}, nil
}
