package web

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- passwords

// pbkdf2Iterations follows OWASP's guidance for PBKDF2-HMAC-SHA256.
// Tests lower it to stay fast.
var pbkdf2Iterations = 600_000

// hashSlots caps password hashes running at once, so a flood of sign-in
// attempts queues instead of taking every CPU (audit M4).
var hashSlots = make(chan struct{}, max(2, runtime.NumCPU()/2))

func hashPassword(pw string) (string, error) {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iterations, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

func checkPassword(pw, stored string) bool {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is checked for unknown usernames so failed logins take the same
// time whether or not the account exists.
var dummyHash = sync.OnceValue(func() string {
	h, _ := hashPassword("not-a-real-password")
	return h
})

// ---------------------------------------------------------------- sessions

const (
	cookieName = "lounge_session"
	// Sessions last 14 days and renew once a day while in use (audit L1).
	sessionTTL   = 14 * 24 * time.Hour
	sessionRenew = 24 * time.Hour
	// Sensitive admin actions need the password entered within this (audit L2).
	reauthWindow = 15 * time.Minute
)

type session struct {
	UserID  string `json:"u"`
	Expires int64  `json:"e"`
	// Password fingerprint: changing the password ends every older session.
	Pass string `json:"p"`
	// Epoch: "Sign out everywhere" changes the account's epoch.
	Epoch string `json:"v,omitempty"`
	// Issued, and when the password was last typed (sign-in or confirm).
	Issued int64 `json:"i,omitempty"`
	AuthAt int64 `json:"a,omitempty"`
	// SID names this sign-in's device record (signing it out ends it).
	SID string `json:"s,omitempty"`
}

// passMark fingerprints a stored password hash for sessions. It reveals
// nothing useful: it's a hash of the (salted) hash, and the cookie is signed.
func passMark(hash string) string {
	sum := sha256.Sum256([]byte("lounge-session:" + hash))
	return base64.RawURLEncoding.EncodeToString(sum[:9])
}

type sessions struct {
	secret []byte
	secure bool
	https  func(*http.Request) bool // HTTPS here or at a trusted proxy: Secure cookies
}

func (s *sessions) sign(payload []byte) []byte {
	m := hmac.New(sha256.New, s.secret)
	m.Write(payload)
	return m.Sum(nil)
}

func (s *sessions) issue(w http.ResponseWriter, r *http.Request, userID, passwordHash, epoch string, authAt time.Time, sid string) {
	now := time.Now()
	payload, _ := json.Marshal(session{UserID: userID, Expires: now.Add(sessionTTL).Unix(), Pass: passMark(passwordHash),
		Epoch: epoch, Issued: now.Unix(), AuthAt: authAt.Unix(), SID: sid})
	enc := base64.RawURLEncoding
	value := enc.EncodeToString(payload) + "." + enc.EncodeToString(s.sign(payload))
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: s.secure || (s.https != nil && s.https(r)), SameSite: http.SameSiteLaxMode,
	})
}

func (s *sessions) clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode})
}

func (s *sessions) read(r *http.Request) (session, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return session{}, err
	}
	payloadB64, sigB64, ok := strings.Cut(c.Value, ".")
	if !ok {
		return session{}, errors.New("malformed session")
	}
	enc := base64.RawURLEncoding
	payload, err1 := enc.DecodeString(payloadB64)
	sig, err2 := enc.DecodeString(sigB64)
	if err1 != nil || err2 != nil || !hmac.Equal(sig, s.sign(payload)) {
		return session{}, errors.New("bad session signature")
	}
	var sess session
	if err := json.Unmarshal(payload, &sess); err != nil {
		return session{}, err
	}
	if time.Now().Unix() > sess.Expires {
		return session{}, errors.New("session expired")
	}
	return sess, nil
}

// ---------------------------------------------------------------- login limiter

// limiter allows a few failed logins per username per window.
type limiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
	max      int
	window   time.Duration
	calls    int
}

func newLimiter() *limiter {
	return &limiter{failures: map[string][]time.Time{}, max: 10, window: 15 * time.Minute}
}

func (l *limiter) blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-l.window)
	recent := l.failures[key][:0]
	for _, t := range l.failures[key] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(l.failures, key)
		return false
	}
	l.failures[key] = recent
	return len(recent) >= l.max
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures[key] = append(l.failures[key], time.Now())
	if l.calls++; l.calls%256 == 0 { // drop keys nobody has used for a whole window
		cutoff := time.Now().Add(-l.window)
		for k, ts := range l.failures {
			if len(ts) == 0 || ts[len(ts)-1].Before(cutoff) {
				delete(l.failures, k)
			}
		}
	}
}

// resetPrefix forgets every key starting with prefix ("ann|" = Ann from any address).
func (l *limiter) resetPrefix(prefix string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k := range l.failures {
		if strings.HasPrefix(k, prefix) {
			delete(l.failures, k)
		}
	}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

// HashPassword hashes a password the way sign-in expects (for the
// reset-password command).
func HashPassword(pw string) (string, error) { return hashPassword(pw) }

// CheckPassword reports whether pw matches a hash from HashPassword.
func CheckPassword(pw, hash string) bool { return checkPassword(pw, hash) }
