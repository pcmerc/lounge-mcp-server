package chat

// Passkeys (WebAuthn): sign in with a phone, a security key, Windows Hello,
// Touch ID or a password manager instead of a password. Each person's passkeys
// are one setting ("passkeys.<id>"): the public key of each (nothing secret
// is stored; the private key never leaves the device), plus a random "user
// handle" that stands for the account on the devices, so they don't hold the
// username. The web package checks the signatures (webauthn.go).

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	passkeyPrefix   = "passkeys."
	FeaturePasskeys = "passkeys"
	MaxPasskeys     = 20 // per person
)

// passkeyMu makes each read-check-save of passkeys one step (sign counts).
var passkeyMu sync.Mutex

// Passkey is one registered credential.
type Passkey struct {
	ID         string    `json:"id"`         // credential id, base64url
	PublicKey  []byte    `json:"public_key"` // COSE key, as the device gave it
	Alg        int       `json:"alg"`        // COSE algorithm (-7 ES256, -8 EdDSA, -257 RS256)
	SignCount  uint32    `json:"sign_count,omitempty"`
	Name       string    `json:"name"`
	AAGUID     string    `json:"aaguid,omitempty"` // which kind of authenticator (hex)
	Synced     bool      `json:"synced,omitempty"` // backed up to a cloud account (BS flag)
	Transports []string  `json:"transports,omitempty"`
	RPID       string    `json:"rp_id"` // the host name it was made for
	CreatedAt  time.Time `json:"created_at"`
	LastUsed   time.Time `json:"last_used,omitempty"`
}

// PasskeySet is one person's passkeys.
type PasskeySet struct {
	Handle string    `json:"handle"` // base64url, 16 random bytes
	Keys   []Passkey `json:"keys,omitempty"`
}

func (s *Service) passkeysRaw(ctx context.Context) (map[string]string, error) {
	return s.mfaStore().Settings(ctx)
}

// Passkeys reads a person's passkeys. The handle is made (not saved) when
// they have none yet.
func (s *Service) Passkeys(ctx context.Context, userID string) (PasskeySet, error) {
	vals, err := s.passkeysRaw(ctx)
	if err != nil {
		return PasskeySet{}, err
	}
	var set PasskeySet
	if raw := vals[passkeyPrefix+userID]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &set); err != nil {
			return PasskeySet{}, fmt.Errorf("passkeys of %s: %w", userID, err)
		}
	}
	if set.Handle == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return PasskeySet{}, err
		}
		set.Handle = base64.RawURLEncoding.EncodeToString(b)
	}
	return set, nil
}

func (s *Service) savePasskeys(ctx context.Context, userID string, set PasskeySet) error {
	if len(set.Keys) == 0 {
		return s.mfaStore().SetSetting(ctx, passkeyPrefix+userID, "")
	}
	b, err := json.Marshal(set)
	if err != nil {
		return err
	}
	return s.mfaStore().SetSetting(ctx, passkeyPrefix+userID, string(b))
}

// AddPasskey stores a new passkey; handle must be the one it was made with.
func (s *Service) AddPasskey(ctx context.Context, userID, handle string, k Passkey) error {
	passkeyMu.Lock()
	defer passkeyMu.Unlock()
	set, err := s.Passkeys(ctx, userID)
	if err != nil {
		return err
	}
	if len(set.Keys) > 0 && set.Handle != handle {
		return inputErr("your passkeys changed meanwhile; try again")
	}
	set.Handle = handle
	if len(set.Keys) >= MaxPasskeys {
		return inputErr("you have %d passkeys already; remove one first", MaxPasskeys)
	}
	if _, _, ok := s.passkeyOwner(ctx, k.ID); ok {
		return inputErr("that passkey is already in use here")
	}
	k.Name = cleanPasskeyName(k.Name)
	k.CreatedAt = time.Now().UTC()
	set.Keys = append(set.Keys, k)
	return s.savePasskeys(ctx, userID, set)
}

func cleanPasskeyName(n string) string {
	n = strings.Join(strings.Fields(n), " ")
	if n == "" {
		n = "Passkey"
	}
	if len(n) > 60 {
		n = n[:60]
	}
	return n
}

// passkeyOwner finds whose a credential is.
func (s *Service) passkeyOwner(ctx context.Context, credID string) (string, PasskeySet, bool) {
	vals, err := s.passkeysRaw(ctx)
	if err != nil || credID == "" {
		return "", PasskeySet{}, false
	}
	for k, v := range vals {
		id, ok := strings.CutPrefix(k, passkeyPrefix)
		if !ok || v == "" {
			continue
		}
		var set PasskeySet
		if json.Unmarshal([]byte(v), &set) != nil {
			continue
		}
		for _, key := range set.Keys {
			if key.ID == credID {
				return id, set, true
			}
		}
	}
	return "", PasskeySet{}, false
}

// FindPasskey returns the account and passkey a credential id belongs to.
func (s *Service) FindPasskey(ctx context.Context, credID string) (userID, handle string, key Passkey, ok bool) {
	id, set, ok := s.passkeyOwner(ctx, credID)
	if !ok {
		return "", "", Passkey{}, false
	}
	for _, k := range set.Keys {
		if k.ID == credID {
			return id, set.Handle, k, true
		}
	}
	return "", "", Passkey{}, false
}

// UsePasskey records a sign-in with a passkey. A device that keeps a
// signature counter must count up; one that went backwards is a copy of the
// key, and is refused.
func (s *Service) UsePasskey(ctx context.Context, userID, credID string, count uint32, synced bool) error {
	passkeyMu.Lock()
	defer passkeyMu.Unlock()
	set, err := s.Passkeys(ctx, userID)
	if err != nil {
		return err
	}
	for i := range set.Keys {
		k := &set.Keys[i]
		if k.ID != credID {
			continue
		}
		if (count != 0 || k.SignCount != 0) && count <= k.SignCount {
			return inputErr("this passkey's counter went backwards, which happens when a key was copied; it was refused")
		}
		k.SignCount, k.Synced, k.LastUsed = count, synced, time.Now().UTC()
		return s.savePasskeys(ctx, userID, set)
	}
	return ErrNotFound
}

// RenamePasskey changes the name people see.
func (s *Service) RenamePasskey(ctx context.Context, userID, credID, name string) error {
	passkeyMu.Lock()
	defer passkeyMu.Unlock()
	set, err := s.Passkeys(ctx, userID)
	if err != nil {
		return err
	}
	for i := range set.Keys {
		if set.Keys[i].ID == credID {
			set.Keys[i].Name = cleanPasskeyName(name)
			return s.savePasskeys(ctx, userID, set)
		}
	}
	return ErrNotFound
}

// RemovePasskey deletes one ("" = all of them).
func (s *Service) RemovePasskey(ctx context.Context, userID, credID string) error {
	passkeyMu.Lock()
	defer passkeyMu.Unlock()
	set, err := s.Passkeys(ctx, userID)
	if err != nil {
		return err
	}
	kept := set.Keys[:0]
	found := credID == ""
	for _, k := range set.Keys {
		if credID == "" || k.ID == credID {
			found = true
			continue
		}
		kept = append(kept, k)
	}
	if !found {
		return ErrNotFound
	}
	set.Keys = kept
	return s.savePasskeys(ctx, userID, set)
}

// PasskeyCounts says how many passkeys each person has (one read).
func (s *Service) PasskeyCounts(ctx context.Context) map[string]int {
	out := map[string]int{}
	vals, err := s.passkeysRaw(ctx)
	if err != nil {
		return out
	}
	for k, v := range vals {
		if id, ok := strings.CutPrefix(k, passkeyPrefix); ok && v != "" {
			var set PasskeySet
			if json.Unmarshal([]byte(v), &set) == nil && len(set.Keys) > 0 {
				out[id] = len(set.Keys)
			}
		}
	}
	return out
}
