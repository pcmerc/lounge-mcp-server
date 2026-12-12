package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// signIn posts a password from an address, with any cookies given.
func signIn(h http.Handler, ip, user, pass string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/ui/auth/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, user, pass)))
	r.RemoteAddr = ip
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Lounge", "1")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func deviceCookieOf(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == deviceCookie && c.Value != "" {
			if !c.HttpOnly || c.Path != "/ui/auth/" {
				t.Fatalf("device cookie %+v", c)
			}
			return c
		}
	}
	t.Fatal("no device cookie after signing in")
	return nil
}

// Audit finding: wrong passwords from many addresses could lock a person
// out of password sign-in. Their own browser keeps working.
func TestKnownDeviceNotLockedOut(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	r.signup(t, "bob")
	h := r.gw.Handler()

	w := signIn(h, "198.51.100.7:1000", "ann", "correct horse")
	if w.Code != 200 {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	annDevice := deviceCookieOf(t, w)
	bobDevice := deviceCookieOf(t, signIn(h, "198.51.100.8:1000", "bob", "correct horse"))

	// 100 wrong guesses spread over addresses (under each one's limits).
	for i := 0; i < 100; i++ {
		ip := fmt.Sprintf("203.0.%d.%d:1000", 113+i/5, i%5+1)
		if w := signIn(h, ip, "ann", "wrong-guess"); w.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d: %d %s", i, w.Code, w.Body)
		}
	}
	// A browser that never signed in to Ann's account is held back, even
	// with the right password, from a fresh address...
	if w := signIn(h, "192.0.2.1:1000", "ann", "correct horse"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("unknown browser after 100 guesses: %d", w.Code)
	}
	// ...and so is one known for someone else's account.
	if w := signIn(h, "192.0.2.2:1000", "ann", "correct horse", bobDevice); w.Code != http.StatusTooManyRequests {
		t.Fatalf("Bob's device signing in as Ann: %d", w.Code)
	}
	// A cookie that isn't the server's counts for nothing.
	forged := &http.Cookie{Name: deviceCookie, Value: strings.Replace(annDevice.Value, ".", ".x", 1)}
	if w := signIn(h, "192.0.2.3:1000", "ann", "correct horse", forged); w.Code != http.StatusTooManyRequests {
		t.Fatalf("forged device cookie: %d", w.Code)
	}
	// Ann's own browser signs in, from wherever she is.
	if w := signIn(h, "192.0.2.4:1000", "ann", "correct horse", annDevice); w.Code != 200 {
		t.Fatalf("Ann locked out of her own browser: %d %s", w.Code, w.Body)
	}

	// A known browser's failures go on its own counter (100 per 15 minutes),
	// not the account's: Bob's guesses from his browser don't lock him out
	// elsewhere.
	for i := 0; i < 100; i++ {
		ip := fmt.Sprintf("203.0.%d.%d:1000", 140+i/5, i%5+1)
		signIn(h, ip, "bob", "wrong-guess", bobDevice)
	}
	if w := signIn(h, "192.0.2.5:1000", "bob", "correct horse", bobDevice); w.Code != http.StatusTooManyRequests {
		t.Fatalf("a known browser has no limit of its own: %d", w.Code)
	}
	if w := signIn(h, "192.0.2.6:1000", "bob", "correct horse"); w.Code != 200 {
		t.Fatalf("a browser's guesses locked the account: %d %s", w.Code, w.Body)
	}
}

// Attempts from one IPv6 /64 count together, so moving to the next address
// in it doesn't start again.
func TestLimitsCountIPv6Networks(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	h := r.gw.Handler()
	for i := 1; i <= 10; i++ {
		signIn(h, fmt.Sprintf("[2001:db8:1:2::%x]:1000", i), "ann", "wrong-guess")
	}
	if w := signIn(h, "[2001:db8:1:2::ff]:1000", "ann", "correct horse"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("a new address in the same /64 started over: %d", w.Code)
	}
	if w := signIn(h, "[2001:db8:1:3::1]:1000", "ann", "correct horse"); w.Code != 200 {
		t.Fatalf("another /64 was held back: %d %s", w.Code, w.Body)
	}
}
