package chat

// Signed-in devices: one record per sign-in (a browser on a device), so
// people can see where they're signed in and sign out one of them. The
// session cookie names its record; a cookie whose record is gone no longer
// works. Records are one setting per person ("devices.<id>").

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"sort"
	"sync"
	"time"
)

const (
	devicesPrefix = "devices."
	maxDevices    = 30               // per person; the least recently used go first
	deviceTouch   = 30 * time.Minute // "last used" is saved at most this often
	deviceMaxAge  = 15 * 24 * time.Hour
)

var devicesMu sync.Mutex

// Device is one signed-in browser.
type Device struct {
	ID        string    `json:"id"`
	Agent     string    `json:"agent"` // "Firefox on Windows"
	IP        string    `json:"ip,omitempty"`
	How       string    `json:"how,omitempty"` // password, passkey, link…
	Pass      string    `json:"pass,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	LastSeen  time.Time `json:"last_seen"`
}

func (s *Service) devicesOf(userID string) []Device {
	var ds []Device
	if raw := s.CachedSetting(devicesPrefix + userID); raw != "" {
		_ = json.Unmarshal([]byte(raw), &ds)
	}
	return ds
}

func (s *Service) saveDevices(ctx context.Context, userID string, ds []Device) error {
	v := ""
	if len(ds) > 0 {
		b, _ := json.Marshal(ds)
		v = string(b)
	}
	if err := s.rawStore.SetSetting(ctx, devicesPrefix+userID, v); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// AddDevice records a new sign-in and returns its id. pass is the session's
// password fingerprint (a password change signs every other device out).
func (s *Service) AddDevice(ctx context.Context, userID string, d Device) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	d.ID = base64.RawURLEncoding.EncodeToString(b)
	now := time.Now().UTC()
	d.CreatedAt, d.LastSeen = now, now
	devicesMu.Lock()
	defer devicesMu.Unlock()
	ds := append(fresh(s.devicesOf(userID), d.Pass), d)
	if len(ds) > maxDevices {
		sort.Slice(ds, func(i, j int) bool { return ds[i].LastSeen.After(ds[j].LastSeen) })
		ds = ds[:maxDevices]
	}
	return d.ID, s.saveDevices(ctx, userID, ds)
}

// fresh drops records that can't be signed in any more: too old, or from
// before a password change.
func fresh(ds []Device, pass string) []Device {
	out := ds[:0:0]
	cut := time.Now().Add(-deviceMaxAge)
	for _, d := range ds {
		if d.LastSeen.Before(cut) || pass != "" && d.Pass != "" && d.Pass != pass {
			continue
		}
		out = append(out, d)
	}
	return out
}

// HasDevice: the sign-in is still on record.
func (s *Service) HasDevice(userID, id string) bool {
	for _, d := range s.devicesOf(userID) {
		if d.ID == id {
			return true
		}
	}
	return false
}

// TouchDevice notes that a device is in use (saved now and then).
func (s *Service) TouchDevice(ctx context.Context, userID, id, ip string) {
	ds := s.devicesOf(userID)
	for _, d := range ds {
		if d.ID == id && time.Since(d.LastSeen) < deviceTouch && d.IP == ip {
			return
		}
	}
	devicesMu.Lock()
	defer devicesMu.Unlock()
	ds = s.devicesOf(userID)
	for i := range ds {
		if ds[i].ID == id {
			ds[i].LastSeen, ds[i].IP = time.Now().UTC(), ip
			_ = s.saveDevices(ctx, userID, ds)
			return
		}
	}
}

// Devices lists someone's signed-in devices, most recently used first.
func (s *Service) Devices(userID, pass string) []Device {
	ds := fresh(s.devicesOf(userID), pass)
	sort.Slice(ds, func(i, j int) bool { return ds[i].LastSeen.After(ds[j].LastSeen) })
	for i := range ds {
		ds[i].Pass = ""
	}
	return ds
}

// RemoveDevice signs one device out.
func (s *Service) RemoveDevice(ctx context.Context, userID, id string) error {
	devicesMu.Lock()
	defer devicesMu.Unlock()
	ds := s.devicesOf(userID)
	kept := ds[:0:0]
	for _, d := range ds {
		if d.ID != id {
			kept = append(kept, d)
		}
	}
	if len(kept) == len(ds) {
		return ErrNotFound
	}
	return s.saveDevices(ctx, userID, kept)
}

// forgetDevices drops every record (signed out everywhere).
func (s *Service) forgetDevices(ctx context.Context, userID string) error {
	devicesMu.Lock()
	defer devicesMu.Unlock()
	return s.saveDevices(ctx, userID, nil)
}

// RenewDevice keeps a sign-in's record when its cookie is renewed (and
// notes a new password fingerprint). False if the record is gone.
func (s *Service) RenewDevice(ctx context.Context, userID, id, pass string) bool {
	devicesMu.Lock()
	defer devicesMu.Unlock()
	ds := s.devicesOf(userID)
	for i := range ds {
		if ds[i].ID == id {
			if ds[i].Pass != pass {
				ds[i].Pass = pass
				_ = s.saveDevices(ctx, userID, ds)
			}
			return true
		}
	}
	return false
}
