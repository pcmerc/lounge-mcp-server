package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAPIKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "mcp-api-key")
	k1, created, err := loadOrCreateKey(path)
	if err != nil || !created || len(k1) < 40 {
		t.Fatalf("create: %q %v %v", k1, created, err)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows: no Unix modes
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	k2, created, err := loadOrCreateKey(path)
	if err != nil || created || k2 != k1 {
		t.Fatalf("reload: %q %v %v", k2, created, err)
	}
	if err := os.WriteFile(path, []byte("short\n"), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	if _, _, err := loadOrCreateKey(path); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestMCPGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	h := mcpGuard("k-0123456789abcdefghijklmn", ok)
	try := func(mod func(r *http.Request)) int {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer k-0123456789abcdefghijklmn")
		r.Header.Set("Content-Type", "application/json")
		mod(r)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	cases := map[string]struct {
		mod  func(*http.Request)
		want int
	}{
		"api client":        {func(*http.Request) {}, 204},
		"no key":            {func(r *http.Request) { r.Header.Del("Authorization") }, 401},
		"wrong key":         {func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }, 401},
		"from a web page":   {func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		"cross-site fetch":  {func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		"text/plain (CSRF)": {func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		"form post (CSRF)":  {func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, 415},
		"json with charset": {func(r *http.Request) { r.Header.Set("Content-Type", "application/json; charset=utf-8") }, 204},
	}
	for name, c := range cases {
		if got := try(c.mod); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

func TestHostGuard(t *testing.T) {
	hosts := newHostSet("lounge.example.com, *.lan", "https://preview.lounge.example.com")
	hosts.dynamic = func() []string { return []string{"mail-link.example.org"} }
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	h := hostGuard(hosts, ok)
	for host, want := range map[string]int{
		"127.0.0.1:8080": 204, "[::1]:8080": 204, "192.168.1.20:8443": 204, "localhost:8080": 204, "app.localhost": 204,
		"lounge.example.com": 204, "LOUNGE.example.com.:443": 204, "box.lan": 204, "preview.lounge.example.com:8444": 204,
		"mail-link.example.org": 204,
		"attacker.example:8080": 421, "lounge.example.com.attacker.example": 421, "": 204,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("Host %q: %d, want %d", host, w.Code, want)
		}
	}
	if newHostSet("*").allows("anything.example") != true {
		t.Error("* should allow any name")
	}
}

func TestLoopbackAddr(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:8080": true, "[::1]:80": true, "localhost:1": true, ":8080": false, "0.0.0.0:8080": false, "192.168.1.5:80": false} {
		if loopbackAddr(addr) != want {
			t.Errorf("%s: want %v", addr, want)
		}
	}
}

// Stdio servers only read a key file; they never create one (MCP clients
// start them in folders that may not be writable).
func TestLoadKeyNeverCreates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lounge-secret-key")
	if _, err := loadKey(path); err == nil {
		t.Fatal("missing key file read as a key")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("loadKey created the file")
	}
	k, _, _ := loadOrCreateKey(path)
	if got, err := loadKey(path); err != nil || got != k {
		t.Fatalf("existing key: %q %v", got, err)
	}
}
