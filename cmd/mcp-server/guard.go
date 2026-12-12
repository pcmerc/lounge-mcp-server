package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Request guards for the HTTP listeners.
//
// /mcp is a full-control API (it can create users and run shell tools), so it
// always needs a key, loopback included: a web page in the operator's browser
// can reach 127.0.0.1, and with DNS rebinding even read the answers. Browsers
// also send an Origin header and can't send JSON without a CORS preflight,
// which is never granted, so those are checked too.
//
// Host names are checked on every listener: a DNS-rebinding page reaches the
// server under the attacker's own domain name, which isn't one of ours. IP
// addresses are always fine (rebinding needs a name).

// loadKey reads a key file that must already exist.
func loadKey(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(b))
	if len(key) < 24 {
		return "", fmt.Errorf("%s: the key in it is too short (24+ characters)", path)
	}
	return key, nil
}

// loadOrCreateKey returns a key from a file, making one the first time.
func loadOrCreateKey(path string) (key string, created bool, err error) {
	if b, err := os.ReadFile(path); err == nil {
		key = strings.TrimSpace(string(b))
		if len(key) < 24 {
			return "", false, fmt.Errorf("%s: the key in it is too short (24+ characters)", path)
		}
		return key, false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", false, err
	}
	key = base64.RawURLEncoding.EncodeToString(raw)
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", false, err
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	if _, err := f.WriteString(key + "\n"); err != nil {
		return "", false, err
	}
	return key, true, nil
}

// mcpGuard admits API clients only: the right key, JSON, and not from a web page.
func mcpGuard(key string, next http.Handler) http.Handler {
	want := []byte("Bearer " + key)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "/mcp doesn't take requests from web pages", http.StatusForbidden)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "missing or wrong API key", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost && !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			http.Error(w, "send Content-Type: application/json", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostSet is the names this server answers to.
type hostSet struct {
	any      bool
	names    map[string]bool
	suffixes []string // from *.example.com
	dynamic  func() []string
}

func newHostSet(extra ...string) *hostSet {
	h := &hostSet{names: map[string]bool{"localhost": true}}
	if name, err := os.Hostname(); err == nil && name != "" {
		name = strings.ToLower(name)
		short := strings.SplitN(name, ".", 2)[0]
		for _, n := range []string{name, short, short + ".local", short + ".lan", short + ".home", short + ".home.arpa", short + ".localdomain"} {
			h.names[n] = true
		}
	}
	for _, e := range extra {
		h.add(e)
	}
	return h
}

func (h *hostSet) add(list string) {
	for _, n := range strings.Split(list, ",") {
		n = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), ".")
		switch {
		case n == "":
		case n == "*":
			h.any = true
		case strings.HasPrefix(n, "*."):
			h.suffixes = append(h.suffixes, n[1:])
		default:
			if strings.Contains(n, "://") { // a URL: take its host
				n = strings.SplitN(strings.SplitN(n, "://", 2)[1], "/", 2)[0]
			}
			h.names[hostOnly(n)] = true
		}
	}
}

func (h *hostSet) allows(hostport string) bool {
	host := strings.TrimSuffix(strings.ToLower(hostOnly(hostport)), ".")
	if host == "" || h.any || net.ParseIP(strings.Trim(host, "[]")) != nil || h.names[host] || strings.HasSuffix(host, ".localhost") {
		return true
	}
	for _, s := range h.suffixes {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	if h.dynamic != nil {
		for _, n := range h.dynamic() {
			if strings.EqualFold(strings.TrimSuffix(hostOnly(n), "."), host) {
				return true
			}
		}
	}
	return false
}

func (h *hostSet) String() string {
	if h.any {
		return "any"
	}
	var out []string
	for n := range h.names {
		out = append(out, n)
	}
	sort.Strings(out)
	for _, s := range h.suffixes {
		out = append(out, "*"+s)
	}
	return strings.Join(out, ", ") + " and IP addresses"
}

// hostGuard refuses requests for names that aren't this server's (DNS rebinding).
func hostGuard(hosts *hostSet, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hosts.allows(r.Host) {
			http.Error(w, fmt.Sprintf("This server doesn't answer to %q. If that's its name, start it with -allowed-hosts %s.", hostOnly(r.Host), hostOnly(r.Host)), http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}

// checkKeyFile makes sure only the server's own user can read a key file:
// one others can read (group or everyone) is set back to 0600, and said.
func checkKeyFile(logger *log.Logger, path string) {
	if runtime.GOOS == "windows" {
		return // permissions there aren't mode bits
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm()&0o077 == 0 {
		return
	}
	if err := os.Chmod(path, 0o600); err != nil {
		logger.Printf("WARNING: %s can be read by other users on this computer (%v), and couldn't be changed: %v. Run: chmod 600 %s", path, fi.Mode().Perm(), err, path)
		return
	}
	logger.Printf("%s could be read by other users on this computer (%v): set it to 0600", path, fi.Mode().Perm())
}
