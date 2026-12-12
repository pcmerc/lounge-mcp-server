package chat

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"sync"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

// Secrets at rest (audit M2): API keys and passwords for model providers,
// email, web search and generators are encrypted (AES-256-GCM) before they
// reach the database, with a key that lives outside it (MCP_SECRET_KEY or a
// key file). A stolen database or backup holds no usable keys.
//
// Values written before encryption was on are read as they are and
// encrypted by SealExisting at startup. Without a key (tests, or a server
// started without one) values pass through unchanged.

const sealedPrefix = "enc:v1:"

// sensitiveSetting: settings whose values hold a key or password.
func sensitiveSetting(name string) bool {
	return name == "smtp" || name == settingWebSearch || strings.HasPrefix(name, providerPrefix) || strings.HasPrefix(name, mfaPrefix) ||
		pushSetting(name) || strings.HasPrefix(name, mcpServerPrefix)
}

type sealer struct {
	mu   sync.RWMutex
	aead cipher.AEAD
}

func (s *sealer) set(material []byte) error {
	if len(material) < 32 {
		return errors.New("the secret key must be at least 32 characters")
	}
	sum := sha256.Sum256(append([]byte("lounge-secrets:"), material...))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.aead = aead
	s.mu.Unlock()
	return nil
}

func (s *sealer) get() cipher.AEAD {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.aead
}

func (s *sealer) seal(v string) string {
	aead := s.get()
	if aead == nil || v == "" || strings.HasPrefix(v, sealedPrefix) {
		return v
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err) // crypto/rand doesn't fail on supported systems
	}
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(v), nil))
}

// errSealed is returned for a value encrypted with another key.
var errSealed = errors.New("a saved secret can't be decrypted with this server's secret key; enter it again")

func (s *sealer) open(v string) (string, error) {
	if !strings.HasPrefix(v, sealedPrefix) {
		return v, nil
	}
	aead := s.get()
	if aead == nil {
		return "", errSealed
	}
	raw, err := base64.RawStdEncoding.DecodeString(v[len(sealedPrefix):])
	if err != nil || len(raw) < aead.NonceSize() {
		return "", errSealed
	}
	out, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], nil)
	if err != nil {
		return "", errSealed
	}
	return string(out), nil
}

// openOrEmpty is for reads: an undecryptable secret reads as missing (the
// admin is asked to enter it again) instead of breaking the whole list.
func (s *sealer) openOrEmpty(v string) string {
	out, err := s.open(v)
	if err != nil {
		return ""
	}
	return out
}

// sealedStore encrypts secret fields on the way in and decrypts them on the way out.
type sealedStore struct {
	Store
	s *sealer
}

func (w sealedStore) Settings(ctx context.Context) (map[string]string, error) {
	vals, err := w.Store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(vals))
	for k, v := range vals {
		if sensitiveSetting(k) {
			v = w.s.openOrEmpty(v)
		}
		out[k] = v
	}
	return out, nil
}

func (w sealedStore) SetSetting(ctx context.Context, name, value string) error {
	if sensitiveSetting(name) {
		value = w.s.seal(value)
	}
	return w.Store.SetSetting(ctx, name, value)
}

func (w sealedStore) sealImage(c imagegen.Config) imagegen.Config {
	c.Password = w.s.seal(c.Password)
	return c
}
func (w sealedStore) openImage(c imagegen.Config) imagegen.Config {
	c.Password = w.s.openOrEmpty(c.Password)
	return c
}
func (w sealedStore) UpsertImageBackend(ctx context.Context, c imagegen.Config) (imagegen.Config, error) {
	out, err := w.Store.UpsertImageBackend(ctx, w.sealImage(c))
	return w.openImage(out), err
}
func (w sealedStore) GetImageBackend(ctx context.Context, name string) (imagegen.Config, error) {
	c, err := w.Store.GetImageBackend(ctx, name)
	return w.openImage(c), err
}
func (w sealedStore) ListImageBackends(ctx context.Context) ([]imagegen.Config, error) {
	list, err := w.Store.ListImageBackends(ctx)
	for i := range list {
		list[i] = w.openImage(list[i])
	}
	return list, err
}

func (w sealedStore) sealVideo(c videogen.Config) videogen.Config {
	c.Password, c.APIKey = w.s.seal(c.Password), w.s.seal(c.APIKey)
	return c
}
func (w sealedStore) openVideo(c videogen.Config) videogen.Config {
	c.Password, c.APIKey = w.s.openOrEmpty(c.Password), w.s.openOrEmpty(c.APIKey)
	return c
}
func (w sealedStore) UpsertVideoBackend(ctx context.Context, c videogen.Config) (videogen.Config, error) {
	out, err := w.Store.UpsertVideoBackend(ctx, w.sealVideo(c))
	return w.openVideo(out), err
}
func (w sealedStore) GetVideoBackend(ctx context.Context, name string) (videogen.Config, error) {
	c, err := w.Store.GetVideoBackend(ctx, name)
	return w.openVideo(c), err
}
func (w sealedStore) ListVideoBackends(ctx context.Context) ([]videogen.Config, error) {
	list, err := w.Store.ListVideoBackends(ctx)
	for i := range list {
		list[i] = w.openVideo(list[i])
	}
	return list, err
}

func (w sealedStore) UpsertSTTBackend(ctx context.Context, c stt.Config) (stt.Config, error) {
	c.APIKey = w.s.seal(c.APIKey)
	out, err := w.Store.UpsertSTTBackend(ctx, c)
	out.APIKey = w.s.openOrEmpty(out.APIKey)
	return out, err
}
func (w sealedStore) GetSTTBackend(ctx context.Context, name string) (stt.Config, error) {
	c, err := w.Store.GetSTTBackend(ctx, name)
	c.APIKey = w.s.openOrEmpty(c.APIKey)
	return c, err
}
func (w sealedStore) ListSTTBackends(ctx context.Context) ([]stt.Config, error) {
	list, err := w.Store.ListSTTBackends(ctx)
	for i := range list {
		list[i].APIKey = w.s.openOrEmpty(list[i].APIKey)
	}
	return list, err
}

func (w sealedStore) UpsertTTSBackend(ctx context.Context, c tts.Config) (tts.Config, error) {
	c.APIKey = w.s.seal(c.APIKey)
	out, err := w.Store.UpsertTTSBackend(ctx, c)
	out.APIKey = w.s.openOrEmpty(out.APIKey)
	return out, err
}
func (w sealedStore) GetTTSBackend(ctx context.Context, name string) (tts.Config, error) {
	c, err := w.Store.GetTTSBackend(ctx, name)
	c.APIKey = w.s.openOrEmpty(c.APIKey)
	return c, err
}
func (w sealedStore) ListTTSBackends(ctx context.Context) ([]tts.Config, error) {
	list, err := w.Store.ListTTSBackends(ctx)
	for i := range list {
		list[i].APIKey = w.s.openOrEmpty(list[i].APIKey)
	}
	return list, err
}

// SetSecretKey turns on encryption of saved secrets.
func (s *Service) SetSecretKey(material []byte) error { return s.sealer.set(material) }

// SealExisting encrypts secrets saved before encryption was turned on. It
// returns how many values it encrypted.
func (s *Service) SealExisting(ctx context.Context) (int, error) {
	if s.sealer.get() == nil {
		return 0, nil
	}
	raw := s.rawStore
	n := 0
	vals, err := raw.Settings(ctx)
	if err != nil {
		return 0, err
	}
	for k, v := range vals {
		if sensitiveSetting(k) && v != "" && !strings.HasPrefix(v, sealedPrefix) {
			if err := raw.SetSetting(ctx, k, s.sealer.seal(v)); err != nil {
				return n, err
			}
			n++
		}
	}
	plain := func(vs ...string) bool {
		for _, v := range vs {
			if v != "" && !strings.HasPrefix(v, sealedPrefix) {
				return true
			}
		}
		return false
	}
	sealed := sealedStore{Store: raw, s: s.sealer}
	if list, err := raw.ListImageBackends(ctx); err == nil {
		for _, c := range list {
			if plain(c.Password) {
				if _, err := raw.UpsertImageBackend(ctx, sealed.sealImage(c)); err == nil {
					n++
				}
			}
		}
	}
	if list, err := raw.ListVideoBackends(ctx); err == nil {
		for _, c := range list {
			if plain(c.Password, c.APIKey) {
				if _, err := raw.UpsertVideoBackend(ctx, sealed.sealVideo(c)); err == nil {
					n++
				}
			}
		}
	}
	if list, err := raw.ListSTTBackends(ctx); err == nil {
		for _, c := range list {
			if plain(c.APIKey) {
				c.APIKey = s.sealer.seal(c.APIKey)
				if _, err := raw.UpsertSTTBackend(ctx, c); err == nil {
					n++
				}
			}
		}
	}
	if list, err := raw.ListTTSBackends(ctx); err == nil {
		for _, c := range list {
			if plain(c.APIKey) {
				c.APIKey = s.sealer.seal(c.APIKey)
				if _, err := raw.UpsertTTSBackend(ctx, c); err == nil {
					n++
				}
			}
		}
	}
	s.forgetSettings()
	return n, nil
}
