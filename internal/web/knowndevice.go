package web

// Known devices: a browser that has signed in to an account before.
//
// Sign-in has two password limits: per username and address (10 in 15
// minutes), and per username from anywhere (userGuard), which slows guessing
// spread over many addresses. The second one alone would let anyone lock a
// person out by guessing wrong on purpose. So a browser that has completed a
// sign-in gets a signed cookie naming the account, and its password attempts
// don't count against the username's limit, nor are they stopped by it: they
// count against that browser's own. A stranger's guesses can still lock out
// other strangers, never the person on their own device.
//
// The cookie grants nothing else: it isn't a session, and its only use is
// choosing which counter a failed password goes on.

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

const (
	deviceCookie   = "lounge_device"
	deviceLifetime = 365 * 24 * time.Hour
)

type knownDevice struct {
	User    string `json:"u"`
	ID      string `json:"d"` // random: the browser's own failure counter
	Expires int64  `json:"e"`
}

func (s *sessions) deviceSig(payload []byte) []byte {
	return s.sign(append([]byte("lounge-device:"), payload...))
}

// rememberDevice marks this browser as one that signed in to userID,
// keeping its ID when it already had one for that account.
func (g *Gateway) rememberDevice(w http.ResponseWriter, r *http.Request, userID string) {
	d := knownDevice{User: userID}
	if old, ok := g.deviceOf(r); ok && old.User == userID {
		d.ID = old.ID
	} else {
		b := make([]byte, 12)
		_, _ = rand.Read(b)
		d.ID = hex.EncodeToString(b)
	}
	d.Expires = time.Now().Add(deviceLifetime).Unix()
	payload, _ := json.Marshal(d)
	enc := base64.RawURLEncoding
	http.SetCookie(w, &http.Cookie{
		Name: deviceCookie, Value: enc.EncodeToString(payload) + "." + enc.EncodeToString(g.sess.deviceSig(payload)),
		Path: "/ui/auth/", MaxAge: int(deviceLifetime.Seconds()), HttpOnly: true,
		Secure: g.sess.secure || (g.sess.https != nil && g.sess.https(r)), SameSite: http.SameSiteLaxMode,
	})
}

// deviceOf reads the browser's known-device cookie, if it has a valid one.
func (g *Gateway) deviceOf(r *http.Request) (knownDevice, bool) {
	c, err := r.Cookie(deviceCookie)
	if err != nil {
		return knownDevice{}, false
	}
	p64, s64, ok := strings.Cut(c.Value, ".")
	if !ok {
		return knownDevice{}, false
	}
	enc := base64.RawURLEncoding
	payload, err1 := enc.DecodeString(p64)
	sig, err2 := enc.DecodeString(s64)
	if err1 != nil || err2 != nil || !hmac.Equal(sig, g.sess.deviceSig(payload)) {
		return knownDevice{}, false
	}
	var d knownDevice
	if json.Unmarshal(payload, &d) != nil || d.User == "" || d.ID == "" || time.Now().Unix() > d.Expires {
		return knownDevice{}, false
	}
	return d, true
}

// guardKey is the counter a failed password for username goes on: this
// browser's own when it has signed in to that account before, else the
// username's.
func (g *Gateway) guardKey(r *http.Request, username string) string {
	if d, ok := g.deviceOf(r); ok && d.User == username {
		return "device|" + d.ID
	}
	return username
}

// limitKey is the address a request's attempts are counted under: an IPv4
// address, or the /64 network an IPv6 address is in (one household or
// server gets a whole /64, so counting single addresses would let it try
// again from the next one).
func (g *Gateway) limitKey(r *http.Request) string {
	ip := g.clientIP(r)
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Is4() {
		return ip
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}
