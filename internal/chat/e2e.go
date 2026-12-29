package chat

// End-to-end encrypted direct chats between two people. The browsers do all
// the cryptography (WebCrypto); this server only stores what it can't read:
//
//   - Each person's key pair (ECDH P-256). The public key is stored as is;
//     the private key only encrypted with a key derived from the person's
//     encryption passphrase (PBKDF2-SHA-256), which never reaches the server,
//     and a second copy encrypted with a key from their recovery code (shown
//     once, kept by them) for when they forget the passphrase.
//   - Each encrypted chat's key (AES-256-GCM), wrapped separately for each of
//     the two people with their public key (an "envelope").
//   - Messages: the ciphertext and its nonce. The server stores "🔒 Encrypted
//     message" as the text, so search, notifications and bots see only that.
//
// Pictures and documents in an encrypted chat are encrypted in the browser
// too (with the chat key) and uploaded as bytes the server can't read
// (media.SaveSealed); the message lists them (Data["e2e_files"]) so they're
// served only to the chat's people and deleted with the message. Their
// names, types and sizes are inside the encrypted message.
//
// Once a chat is encrypted, plain messages, pictures, documents and polls
// are refused in it. Replacing your key needs your password (it's what an
// attacker with your session would do), and the other person's browser
// never re-shares the chat key with a new key by itself: it shows that the
// key changed and asks them to compare safety numbers first.

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"mcpserver/internal/ids"
)

const (
	E2EPlaceholder = "🔒 Encrypted message"
	maxE2ECipher   = maxContentLen*4/3 + 64
)

// WrappedKey is a private key encrypted with a passphrase.
type WrappedKey struct {
	Salt string `json:"salt"` // base64
	Iter int    `json:"iter"`
	IV   string `json:"iv"`
	CT   string `json:"ct"`
}

// E2EKey is a person's key pair as the server keeps it.
type E2EKey struct {
	UserID  string     `json:"user_id"`
	KeyID   string     `json:"key_id"`
	Public  string     `json:"public"` // base64 of the raw (65-byte) P-256 point
	Wrapped WrappedKey `json:"wrapped"`
	// Recovery is the same private key encrypted with the recovery code.
	Recovery  *WrappedKey `json:"recovery,omitempty"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at,omitzero"` // passphrase or recovery code changed
}

// Envelope is a chat key wrapped for one person.
type Envelope struct {
	KeyID string `json:"key_id"` // the person's key it was wrapped for
	EPK   string `json:"epk"`    // the sender's one-time public key
	Salt  string `json:"salt"`
	IV    string `json:"iv"`
	CT    string `json:"ct"`
}

// E2EConv is an encrypted chat's keys.
type E2EConv struct {
	ConversationID string              `json:"conversation_id"`
	CreatedBy      string              `json:"created_by"`
	CreatedAt      time.Time           `json:"created_at"`
	Envelopes      map[string]Envelope `json:"envelopes"`
}

// E2EPayload is an encrypted message.
type E2EPayload struct {
	V  int    `json:"v"`
	IV string `json:"iv"`
	CT string `json:"ct"`
}

func b64(s string, minLen, maxLen int) ([]byte, bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	return b, err == nil && len(b) >= minLen && len(b) <= maxLen
}

func validPublic(s string) bool {
	raw, ok := b64(s, 65, 65)
	if !ok {
		return false
	}
	_, err := ecdh.P256().NewPublicKey(raw)
	return err == nil
}

func (e Envelope) valid() bool {
	_, ok1 := b64(e.Salt, 16, 64)
	_, ok2 := b64(e.IV, 12, 12)
	_, ok3 := b64(e.CT, 32+16, 32+16)
	return ok1 && ok2 && ok3 && validPublic(e.EPK) && e.KeyID != ""
}

func (p E2EPayload) valid() bool {
	_, ok1 := b64(p.IV, 12, 12)
	_, ok2 := b64(p.CT, 17, maxE2ECipher)
	return ok1 && ok2 && p.V == 1
}

// E2EKeyOf is a person's key, if they've set one up.
func (s *Service) E2EKeyOf(userID string) (E2EKey, bool) {
	var k E2EKey
	v, _ := s.recGet(recE2EKey, userID)
	if v == "" || json.Unmarshal([]byte(v), &k) != nil || k.KeyID == "" {
		return E2EKey{}, false
	}
	return k, true
}

func (w WrappedKey) valid() bool {
	_, ok1 := b64(w.Salt, 16, 64)
	_, ok2 := b64(w.IV, 12, 12)
	_, ok3 := b64(w.CT, 64, 512)
	return ok1 && ok2 && ok3 && w.Iter >= 100_000 && w.Iter <= 10_000_000
}

// SetE2EKey saves (or replaces) a person's key pair, with its recovery copy
// when there is one.
func (s *Service) SetE2EKey(ctx context.Context, userID, public string, w WrappedKey, recovery *WrappedKey) (E2EKey, error) {
	if !validPublic(public) {
		return E2EKey{}, inputErr("that isn't a P-256 public key")
	}
	if !w.valid() || (recovery != nil && !recovery.valid()) {
		return E2EKey{}, inputErr("the encrypted private key isn't in the expected form")
	}
	k := E2EKey{UserID: userID, KeyID: ids.New(), Public: public, Wrapped: w, Recovery: recovery, CreatedAt: time.Now().UTC()}
	if err := s.recPut(ctx, recE2EKey, userID, jsonString(k)); err != nil {
		return E2EKey{}, err
	}
	return k, nil
}

// RewrapE2EKey stores a person's same key encrypted anew: a new passphrase,
// a new recovery code, or both (nil keeps that one). keyID must be their
// current key, so a stale page can't overwrite a newer key.
func (s *Service) RewrapE2EKey(ctx context.Context, userID, keyID string, w *WrappedKey, recovery *WrappedKey) (E2EKey, error) {
	k, ok := s.E2EKeyOf(userID)
	if !ok || k.KeyID != keyID {
		return E2EKey{}, inputErr("your encryption key changed meanwhile; reload and try again")
	}
	if w == nil && recovery == nil {
		return E2EKey{}, inputErr("nothing to change")
	}
	if (w != nil && !w.valid()) || (recovery != nil && !recovery.valid()) {
		return E2EKey{}, inputErr("the encrypted private key isn't in the expected form")
	}
	if w != nil {
		k.Wrapped = *w
	}
	if recovery != nil {
		k.Recovery = recovery
	}
	k.UpdatedAt = time.Now().UTC()
	if err := s.recPut(ctx, recE2EKey, userID, jsonString(k)); err != nil {
		return E2EKey{}, err
	}
	return k, nil
}

// E2EConvOf is an encrypted chat's keys.
func (s *Service) E2EConvOf(convID string) (E2EConv, bool) {
	var c E2EConv
	v, _ := s.recGet(recE2EConv, convID)
	if v == "" || json.Unmarshal([]byte(v), &c) != nil || c.ConversationID == "" {
		return E2EConv{}, false
	}
	return c, true
}

// EncryptedConversation reports whether a chat is end-to-end encrypted.
func (s *Service) EncryptedConversation(convID string) bool {
	_, ok := s.E2EConvOf(convID)
	return ok
}

// e2ePeople: the two people in a direct chat with no bots, or an error.
func e2ePeople(conv *Conversation) ([]string, error) {
	if conv.Kind != ConvDirect || len(conv.bots()) > 0 {
		return nil, inputErr("only direct chats between two people can be encrypted")
	}
	var users []string
	for _, p := range conv.Participants {
		if p.Kind == KindUser {
			users = append(users, p.ID)
		}
	}
	if len(users) != 2 {
		return nil, inputErr("only direct chats between two people can be encrypted")
	}
	return users, nil
}

// EnableE2E turns encryption on for a direct chat, with the chat key
// wrapped for both people.
func (s *Service) EnableE2E(ctx context.Context, convID, by string, envs map[string]Envelope) (E2EConv, error) {
	unlock := s.locks.lock(convID)
	defer unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return E2EConv{}, err
	}
	users, err := e2ePeople(&conv)
	if err != nil {
		return E2EConv{}, err
	}
	if !conv.IsMember(KindUser, by) {
		return E2EConv{}, inputErr("you're not in this chat")
	}
	if s.EncryptedConversation(convID) {
		return E2EConv{}, inputErr("this chat is encrypted already")
	}
	c := E2EConv{ConversationID: convID, CreatedBy: by, CreatedAt: time.Now().UTC(), Envelopes: map[string]Envelope{}}
	for _, u := range users {
		k, ok := s.E2EKeyOf(u)
		if !ok {
			return E2EConv{}, inputErr("%s hasn't set up encryption yet", s.userName(ctx, u))
		}
		env, ok := envs[u]
		if !ok || !env.valid() || env.KeyID != k.KeyID {
			return E2EConv{}, inputErr("the chat key for %s is missing or was made for an old key", s.userName(ctx, u))
		}
		c.Envelopes[u] = env
	}
	if err := s.putE2EConv(ctx, c); err != nil {
		return E2EConv{}, err
	}
	s.event(ctx, convID, s.userName(ctx, by)+" turned on end-to-end encryption. New messages can only be read on your devices.",
		map[string]any{"event": "e2e"})
	return c, nil
}

func (s *Service) putE2EConv(ctx context.Context, c E2EConv) error {
	return s.recPut(ctx, recE2EConv, c.ConversationID, jsonString(c))
}

// ShareE2EKey stores the chat key wrapped for a person's current key (after
// they replaced their key). Only someone in the chat can do it, and only for
// someone in the chat.
func (s *Service) ShareE2EKey(ctx context.Context, convID, by, forUser string, env Envelope) error {
	unlock := s.locks.lock(convID)
	defer unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return err
	}
	if !conv.IsMember(KindUser, by) || !conv.IsMember(KindUser, forUser) {
		return inputErr("you're not in this chat")
	}
	c, ok := s.E2EConvOf(convID)
	if !ok {
		return inputErr("this chat isn't encrypted")
	}
	k, ok := s.E2EKeyOf(forUser)
	if !ok || !env.valid() || env.KeyID != k.KeyID {
		return inputErr("that chat key wasn't made for their current key")
	}
	c.Envelopes[forUser] = env
	return s.putE2EConv(ctx, c)
}

// e2eMessage checks an encrypted send (or a plain one in an encrypted chat).
func (s *Service) e2eCheck(conv *Conversation, p *SendParams) error {
	enc := s.EncryptedConversation(conv.ID)
	switch {
	case enc && p.E2E == nil:
		return inputErr("this chat is end-to-end encrypted: send from a browser where you've unlocked encryption")
	case !enc && p.E2E != nil:
		return inputErr("this chat isn't encrypted")
	case p.E2E == nil:
		return nil
	case !p.E2E.valid():
		return inputErr("the encrypted message isn't in the expected form")
	case len(p.Images) > 0 || len(p.Docs) > 0 || len(p.Files) > 0 || len(p.Shared) > 0:
		return inputErr("pictures, documents and files in encrypted chats are encrypted in the browser first")
	case len(p.E2EFiles) > maxSealedFiles:
		return inputErr("up to %d files per message", maxSealedFiles)
	}
	if len(p.E2EFiles) > 0 {
		if s.media == nil {
			return inputErr("files need the server's media folder (-media-dir)")
		}
		seen := map[string]bool{}
		for _, id := range p.E2EFiles {
			if seen[id] {
				return inputErr("the same file twice")
			}
			seen[id] = true
			if err := s.media.CommitSealed(conv.ID, id); err != nil {
				return inputErr("a file for this message is missing; add it again")
			}
		}
	}
	p.Content = E2EPlaceholder
	no := false
	p.Reply = &no
	return nil
}

const maxSealedFiles = 10

// SealedFilesOf lists the encrypted files a message refers to.
func SealedFilesOf(m Message) []string {
	raw, ok := m.Data["e2e_files"]
	if !ok {
		return nil
	}
	var out []string
	decodeData(raw, &out)
	return out
}

// SaveSealedFile keeps an encrypted file someone in an encrypted chat is
// about to send.
func (s *Service) SaveSealedFile(ctx context.Context, convID, userID string, data []byte) (string, error) {
	if s.media == nil {
		return "", inputErr("files need the server's media folder (-media-dir)")
	}
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return "", err
	}
	if !conv.IsMember(KindUser, userID) {
		return "", inputErr("you're not in this chat")
	}
	if !s.EncryptedConversation(convID) {
		return "", inputErr("this chat isn't encrypted")
	}
	if err := writable(&conv); err != nil {
		return "", err
	}
	return s.media.SaveSealed(convID, data)
}

// SealedFile finds a sent encrypted file of a conversation.
func (s *Service) SealedFile(convID, id string) (string, error) {
	if s.media == nil {
		return "", ErrNotFound
	}
	p, err := s.media.SealedPath(convID, id)
	if err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

// IsEncrypted reports whether a message is end-to-end encrypted.
func IsEncrypted(m Message) bool {
	_, ok := m.Data["e2e"]
	return ok
}

// SafeContent is a message's text, or the placeholder for encrypted ones
// (the stored text already is; this is for callers that build their own).
func SafeContent(m Message) string {
	if IsEncrypted(m) {
		return E2EPlaceholder
	}
	return strings.TrimSpace(m.Content)
}
