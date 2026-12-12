package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"mcpserver/internal/tts"
)

// Sample sentences for voice previews, in each language the voice servers
// offer (Silero's, and VibeVoice's experimental ones).
var previewTexts = map[string]string{
	"en":  "Hello! This is how I sound when I read messages aloud.",
	"de":  "Hallo! So klinge ich, wenn ich Nachrichten vorlese.",
	"es":  "¡Hola! Así sueno cuando leo los mensajes en voz alta.",
	"fr":  "Bonjour ! Voici ma voix quand je lis les messages à voix haute.",
	"ru":  "Привет! Так звучит мой голос, когда я читаю сообщения вслух.",
	"ua":  "Привіт! Так звучить мій голос, коли я читаю повідомлення вголос.",
	"tt":  "Сәлам! Мин хәбәрләрне шулай укыйм.",
	"xal": "Мендвт! Би иигҗ умшнав.",
	"uz":  "Salom! Xabarlarni ovoz chiqarib o'qiganimda shunday eshitilaman.",
	"it":  "Ciao! Ecco come suono quando leggo i messaggi ad alta voce.",
	"ja":  "こんにちは！メッセージを読み上げるときは、こんな声です。",
	"ko":  "안녕하세요! 메시지를 소리 내어 읽을 때 이런 목소리예요.",
	"nl":  "Hallo! Zo klink ik als ik berichten voorlees.",
	"pl":  "Cześć! Tak brzmię, kiedy czytam wiadomości na głos.",
	"pt":  "Olá! É assim que eu soo quando leio as mensagens em voz alta.",
}

// Languages whose Silero voices only read Cyrillic text.
var cyrillicOnly = map[string]bool{"ru": true, "ua": true, "uk": true, "tt": true, "xal": true}

const maxPreviews = 64

// voiceState holds caches for the TTS feature.
type voiceState struct {
	locks    keyedLocks // one generation per audio file at a time
	mu       sync.Mutex
	speakers map[string]speakerList
	slots    map[string]chan struct{} // per server: one synthesis at a time
	previews map[string][]byte
}

type speakerList struct {
	voices  []tts.Voice
	fetched time.Time
}

func (s *Service) voices() *voiceState {
	s.voiceOnce.Do(func() {
		s.voice = &voiceState{locks: keyedLocks{m: map[string]*lockEntry{}}, speakers: map[string]speakerList{},
			slots: map[string]chan struct{}{}, previews: map[string][]byte{}}
	})
	return s.voice
}

// voicesEnabled: audio is cached next to pictures, so it needs the media store.
func (s *Service) voicesEnabled() bool { return s.media != nil }

// ---------------------------------------------------------------- settings

// SaveTTSBackend validates and stores a server. An empty API key keeps the
// one already saved (for the same address), so admins can edit settings
// without retyping it.
func (s *Service) SaveTTSBackend(ctx context.Context, c tts.Config) (tts.Config, error) {
	if err := c.Validate(); err != nil {
		return tts.Config{}, inputErr("%v", err)
	}
	s.keepTTSKey(ctx, &c)
	out, err := s.store.UpsertTTSBackend(ctx, c)
	if err == nil {
		v := s.voices()
		v.mu.Lock()
		delete(v.speakers, c.Name)
		for k := range v.previews {
			if strings.HasPrefix(k, c.Name+"\x00") {
				delete(v.previews, k)
			}
		}
		v.mu.Unlock()
	}
	return out, err
}

func (s *Service) keepTTSKey(ctx context.Context, c *tts.Config) {
	if c.APIKey == "" && c.Kind == tts.KindOpenAISpeech {
		if old, err := s.store.GetTTSBackend(ctx, c.Name); err == nil && sameServer(old.URL, c.URL) {
			c.APIKey = old.APIKey
		}
	}
}

// ProbeResult is what "Check connection" reports.
type ProbeResult struct {
	Voices []tts.Voice `json:"voices"`
	// A short test sentence: how long it plays and how long it took to make.
	Voice         string  `json:"test_voice,omitempty"`
	SampleSeconds float64 `json:"sample_seconds,omitempty"`
	TookSeconds   float64 `json:"took_seconds,omitempty"`
	SampleError   string  `json:"sample_error,omitempty"`
}

// ProbeTTSBackend checks settings by listing the server's voices and timing
// one short sentence, which shows whether the server is fast enough.
func (s *Service) ProbeTTSBackend(ctx context.Context, c tts.Config) (ProbeResult, error) {
	if err := c.Validate(); err != nil {
		return ProbeResult{}, inputErr("%v", err)
	}
	s.keepTTSKey(ctx, &c)
	lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := tts.New(c)
	voices, err := client.Voices(lctx)
	if err != nil {
		return ProbeResult{}, err
	}
	res := ProbeResult{Voices: voices, Voice: voices[0].ID}
	sctx, cancel2 := context.WithTimeout(ctx, time.Duration(c.TimeoutSec)*time.Second)
	defer cancel2()
	start := time.Now()
	wav, err := client.Speak(sctx, voices[0].ID, previewText(voices[0].Language))
	res.TookSeconds = time.Since(start).Seconds()
	if err != nil {
		res.SampleError = friendlyTTSError(err, c, voices[0].ID, voices[0].Language).Error()
		return res, nil
	}
	res.SampleSeconds = tts.Duration(wav).Seconds()
	return res, nil
}

// Voices lists a server's voices (cached for a few minutes).
func (s *Service) Voices(ctx context.Context, backend string) ([]tts.Voice, error) {
	cfg, err := s.ttsBackend(ctx, backend)
	if err != nil {
		return nil, err
	}
	v := s.voices()
	v.mu.Lock()
	cached, ok := v.speakers[backend]
	v.mu.Unlock()
	if ok && time.Since(cached.fetched) < 5*time.Minute {
		return cached.voices, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	voices, err := tts.New(cfg).Voices(ctx)
	if err != nil {
		if ok { // keep using the old list while the server is unwell
			return cached.voices, nil
		}
		return nil, err
	}
	v.mu.Lock()
	v.speakers[backend] = speakerList{voices: voices, fetched: time.Now()}
	v.mu.Unlock()
	return voices, nil
}

// voiceLanguage looks up a voice's language ("" if unknown).
func (s *Service) voiceLanguage(ctx context.Context, backend, speaker string) string {
	if voices, err := s.Voices(ctx, backend); err == nil {
		for _, v := range voices {
			if v.ID == speaker {
				return v.Language
			}
		}
	}
	if strings.HasPrefix(speaker, "en_") {
		return "en"
	}
	return ""
}

func (s *Service) ttsBackend(ctx context.Context, name string) (tts.Config, error) {
	if !s.voicesEnabled() {
		return tts.Config{}, inputErr("reading aloud is turned off on this server")
	}
	c, err := s.store.GetTTSBackend(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return c, inputErr("there's no voice server called %q", name)
	}
	return c, err
}

// checkVoice makes sure a profile's voice server exists.
func (s *Service) checkVoice(ctx context.Context, p Profile) error {
	if p.VoiceBackend == "" {
		return nil
	}
	_, err := s.ttsBackend(ctx, p.VoiceBackend)
	return err
}

// ---------------------------------------------------------------- speaking

func previewText(lang string) string {
	if t, ok := previewTexts[lang]; ok {
		return t
	}
	return previewTexts["en"]
}

// synthesize runs one request on a voice server. Requests to the same
// server wait their turn: Silero servers handle one at a time well, and
// overlapping requests make them slow or mix up audio. Once started, the
// work finishes even if the person who asked goes away, so the result can
// be cached for the next request.
func (s *Service) synthesize(ctx context.Context, cfg tts.Config, speaker, lang, text string) ([]byte, error) {
	if cyrillicOnly[lang] && !hasCyrillic(text) {
		return nil, inputErr("%s is a %s voice, and it can only read %s text. Choose a voice for the language the messages are in; English voices are named en_0, en_1 and so on",
			speaker, tts.LanguageName(lang), tts.LanguageName(lang))
	}
	v := s.voices()
	v.mu.Lock()
	slot, ok := v.slots[cfg.Name]
	if !ok {
		slot = make(chan struct{}, 1)
		v.slots[cfg.Name] = slot
	}
	v.mu.Unlock()
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-slot }()

	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(cfg.TimeoutSec)*time.Second)
	defer cancel()
	start := time.Now()
	wav, err := tts.New(cfg).Speak(gctx, speaker, text)
	took := time.Since(start)
	if err != nil {
		s.log.Printf("tts: %s voice=%s chars=%d failed after %s: %v", cfg.Name, speaker, len(text), took.Round(time.Millisecond), err)
		return nil, friendlyTTSError(err, cfg, speaker, lang)
	}
	plays := tts.Duration(wav)
	s.log.Printf("tts: %s voice=%s chars=%d made %s of audio in %s", cfg.Name, speaker, len(text), plays.Round(100*time.Millisecond), took.Round(time.Millisecond))
	if plays > 0 && took > 2*plays && took > 5*time.Second && (cfg.Kind == tts.KindSileroAPI || cfg.Kind == tts.KindSileroTTSAPI) {
		s.log.Printf("tts: %s is slow (%.1fx real time). If it runs in Docker on an Apple Silicon Mac, it's emulated; run silero-api-server natively instead (see README)",
			cfg.Name, took.Seconds()/plays.Seconds())
	}
	return wav, nil
}

func friendlyTTSError(err error, cfg tts.Config, speaker, lang string) error {
	switch {
	case tts.IsTextRefused(err):
		if lang != "" && lang != "en" {
			return inputErr("%s is a %s voice and can't read this text. Choose a voice for the language the messages are in; English voices are named en_0, en_1 and so on", speaker, tts.LanguageName(lang))
		}
		return inputErr("the voice %s couldn't read this text", speaker)
	case tts.IsUnknownVoice(err):
		return inputErr("%s doesn't have the voice %q (any more). Choose another voice", cfg.Name, speaker)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s took longer than %d seconds. It may still be starting up, or it's too slow on this machine (Docker on an Apple Silicon Mac runs it emulated). You can raise the time limit in Voices", cfg.Name, cfg.TimeoutSec)
	}
	return err
}

func hasCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// SpeakText reads arbitrary text in a voice. With empty text it plays a
// sample sentence in the voice's own language (the preview), which is cached.
func (s *Service) SpeakText(ctx context.Context, backend, speaker, text string) ([]byte, error) {
	cfg, err := s.ttsBackend(ctx, backend)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(speaker) == "" {
		return nil, inputErr("choose a voice first")
	}
	lang := s.voiceLanguage(ctx, backend, speaker)
	preview := strings.TrimSpace(text) == ""
	if preview {
		text = previewText(lang)
	}
	clean := tts.SpeechText(text, lang == "en")
	if clean == "" {
		return nil, inputErr("there's nothing to read aloud")
	}
	if !preview {
		return s.synthesize(ctx, cfg, speaker, lang, clean)
	}

	key := strings.Join([]string{cfg.Name, cfg.Kind, cfg.URL, fmt.Sprint(cfg.SampleRate), speaker}, "\x00")
	v := s.voices()
	unlock := v.locks.lock("preview\x00" + key)
	defer unlock()
	v.mu.Lock()
	wav, ok := v.previews[key]
	v.mu.Unlock()
	if ok {
		return wav, nil
	}
	wav, err = s.synthesize(ctx, cfg, speaker, lang, clean)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	if len(v.previews) >= maxPreviews {
		for k := range v.previews { // drop one; previews are cheap to remake
			delete(v.previews, k)
			break
		}
	}
	v.previews[key] = wav
	v.mu.Unlock()
	return wav, nil
}

// Speak returns the audio file for a message in its author's voice, making
// it on first request and reusing it afterwards. The cache key includes the
// text and voice, so changing either produces fresh audio.
func (s *Service) Speak(ctx context.Context, convID, msgID string) (string, error) {
	if !s.voicesEnabled() {
		return "", inputErr("reading aloud is turned off on this server")
	}
	m, err := s.store.GetMessage(ctx, convID, msgID)
	if err != nil {
		return "", err
	}
	if m.Kind != MsgMessage {
		return "", inputErr("only messages can be read aloud")
	}
	prof, label, err := s.authorProfile(ctx, m)
	if err != nil {
		return "", err
	}
	if prof.VoiceBackend == "" {
		return "", inputErr("%s doesn't have a voice yet", label)
	}
	cfg, err := s.ttsBackend(ctx, prof.VoiceBackend)
	if err != nil {
		return "", err
	}
	lang := s.voiceLanguage(ctx, cfg.Name, prof.VoiceSpeaker)
	text := tts.SpeechText(m.Content, lang == "en")
	if text == "" {
		return "", inputErr("there's nothing to read aloud in that message")
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{cfg.Name, cfg.Kind, cfg.URL, prof.VoiceSpeaker, text}, "\x00")))
	key := m.ID + "-" + hex.EncodeToString(sum[:])[:12]

	if p, err := s.media.AudioPath(convID, key); err == nil {
		return p, nil
	}
	unlock := s.voices().locks.lock(key) // if someone else is making it, wait for theirs
	defer unlock()
	if p, err := s.media.AudioPath(convID, key); err == nil {
		return p, nil
	}
	wav, err := s.synthesize(ctx, cfg, prof.VoiceSpeaker, lang, text)
	if err != nil {
		return "", err
	}
	if err := s.media.SaveAudio(convID, key, wav); err != nil {
		return "", err
	}
	return s.media.AudioPath(convID, key)
}

func (s *Service) authorProfile(ctx context.Context, m Message) (Profile, string, error) {
	switch m.AuthorKind {
	case KindBot:
		b, err := s.store.GetBot(ctx, m.AuthorID)
		if err != nil {
			return Profile{}, "", inputErr("that bot no longer exists")
		}
		return b.Profile, b.Label(), nil
	case KindUser:
		u, err := s.store.GetUser(ctx, m.AuthorID)
		if err != nil {
			return Profile{}, labelOf(m), nil
		}
		return u.Profile, u.Label(), nil
	}
	return Profile{}, "", inputErr("only messages from people and bots can be read aloud")
}
