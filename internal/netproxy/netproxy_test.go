package netproxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func fakeDNS(t *testing.T, names map[string]string) {
	old := resolve
	resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		if a, ok := names[host]; ok {
			return []netip.Addr{netip.MustParseAddr(a)}, nil
		}
		return nil, errors.New("no such host")
	}
	clear(lookups)
	t.Cleanup(func() { resolve = old; clear(lookups); _ = Use("environment", Settings{}) })
}

func TestRules(t *testing.T) {
	fakeDNS(t, map[string]string{"api.openai.com": "104.18.1.1", "ollama.example.com": "192.168.1.20", "git.corp.example": "8.8.4.4"})
	if err := Use("custom", Settings{URL: "http://user:pw@proxy.corp.example:3128", NoProxy: "corp.example, 203.0.113.0/24"}); err != nil {
		t.Fatal(err)
	}
	via := func(raw string) bool { u, _ := url.Parse(raw); return For(u) != nil }
	for raw, want := range map[string]bool{
		"https://api.openai.com/v1":       true,
		"http://127.0.0.1:11434":          false,
		"http://192.168.1.5:7860":         false,
		"http://[fd00::5]:80":             false,
		"http://comfy.lan:8188":           false,
		"http://silero:8001":              false,
		"http://ollama.example.com:11434": false, // resolves to the local network
		"https://git.corp.example":        false, // NO_PROXY
		"https://203.0.113.9":             false, // NO_PROXY range
		"https://8.8.8.8":                 true,
	} {
		if via(raw) != want {
			t.Errorf("%s: through the proxy = %v", raw, !want)
		}
	}
	p, _, src := Current()
	if p != "http://user@proxy.corp.example:3128" || src != "admin" {
		t.Fatalf("%q %q (the password must not show)", p, src)
	}
	_ = Use("off", Settings{})
	if via("https://api.openai.com") {
		t.Fatal("off still proxies")
	}
	for _, bad := range []string{"ftp://proxy:21", "http://proxy:3128/path", "http://"} {
		if Check(Settings{URL: bad}) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// A client that checks where it connects still checks the destination
// when a proxy carries the request, and can reach a proxy on this machine.
func TestGuard(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, "via proxy: "+r.URL.String()); err != nil {
			t.Errorf("io.WriteString: %v", err)
		} // (a forward proxy gets the full address)
	}))
	defer proxy.Close()
	fakeDNS(t, map[string]string{"public.example.com": "93.184.216.34", "sneaky.example.com": "10.0.0.5"})
	if err := Use("custom", Settings{URL: proxy.URL}); err != nil {
		t.Fatal(err)
	}
	g := Guard{Check: func(a netip.Addr) error {
		if Local(a) {
			return errors.New("private")
		}
		return nil
	}}
	c := &http.Client{Transport: &http.Transport{Proxy: g.Proxy, DialContext: g.Dial}}
	resp, err := c.Get("http://public.example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "via proxy: http://public.example.com/x" {
		t.Fatalf("%q", b)
	}
	// A name that resolves to the local network goes direct, and is refused.
	if _, err := c.Get("http://sneaky.example.com/"); err == nil {
		t.Fatal("reached a private address")
	}
	// An IP literal on the local network: refused too.
	if _, err := c.Get("http://10.1.2.3/"); err == nil {
		t.Fatal("reached a private address")
	}
}
