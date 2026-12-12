package web

import (
	"strings"
	"testing"

	"mcpserver/internal/netproxy"
)

func TestProxySettings(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	t.Cleanup(func() { _ = netproxy.Use("environment", netproxy.Settings{}) })
	if _, e := bo.rpc("adminSaveProxyConfig", map[string]any{"mode": "off"}); e == nil {
		t.Fatal("a person changed the proxy")
	}
	if _, e := ann.rpc("adminSaveProxyConfig", map[string]any{"mode": "custom", "url": "ftp://x:21"}); e == nil {
		t.Fatal("an ftp proxy was accepted")
	}
	out := ann.must("adminSaveProxyConfig", map[string]any{"mode": "custom", "url": "http://sam:hunter22@proxy.corp.example:3128", "no_proxy": "git.corp.example"})
	if strings.Contains(stringify(out), "hunter22") || out["has_password"] != true || out["url"] != "http://sam@proxy.corp.example:3128" {
		t.Fatalf("%v", out)
	}
	if u, _, src := netproxy.Current(); u != "http://sam@proxy.corp.example:3128" || src != "admin" {
		t.Fatalf("not in use: %s %s", u, src)
	}
	// Saved again without the password: kept (same proxy and user).
	ann.must("adminSaveProxyConfig", map[string]any{"mode": "custom", "url": "http://sam@proxy.corp.example:3128"})
	if c := r.svc.Proxy(); !strings.Contains(c.URL, "hunter22") {
		t.Fatal("the password was lost")
	}
	// Pointed elsewhere: the saved password doesn't follow.
	ann.must("adminSaveProxyConfig", map[string]any{"mode": "custom", "url": "http://sam@evil.example:3128"})
	if c := r.svc.Proxy(); strings.Contains(c.URL, "hunter22") {
		t.Fatal("the saved password went to another proxy")
	}
	// Stored sealed.
	vals, _ := r.svc.Store().Settings(t.Context())
	if strings.Contains(vals["proxy.config"], "sam@evil") && r.svc.Proxy().URL == vals["proxy.config"] {
		t.Fatal("stored in the clear")
	}
	ann.must("adminSaveProxyConfig", map[string]any{"mode": "off"})
	if _, _, src := netproxy.Current(); src != "off" {
		t.Fatal(src)
	}
	// The test refuses local targets.
	if res := ann.must("adminTestProxy", map[string]any{"mode": "off", "target": "https://127.0.0.1:9/"}); res["ok"] != false {
		t.Fatalf("%v", res)
	}
}
