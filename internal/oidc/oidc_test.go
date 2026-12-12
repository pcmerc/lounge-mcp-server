package oidc

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"mcpserver/internal/oidc/oidctest"
	"strings"
	"testing"
	"time"
)

func provider(t *testing.T, f *oidctest.FakeIdP) *Provider {
	p, err := New(Config{Issuer: f.Srv.URL, ClientID: f.ClientID, ClientSecret: f.Secret, RedirectURL: "https://lounge.test/ui/auth/sso/callback"}, f.Srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSignIn(t *testing.T) {
	f := oidctest.New(t)
	ctx := context.Background()
	for _, alg := range []string{"RS256", "PS256", "ES256"} {
		f.Alg = alg
		p := provider(t, f)
		st := NewStart()
		u, err := p.AuthURL(ctx, st, "")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(u, "code_challenge_method=S256") || !strings.Contains(u, "nonce=") {
			t.Fatal(u)
		}
		code, state := f.Approve(u)
		if state != st.State {
			t.Fatal("state not sent")
		}
		c, err := p.Exchange(ctx, code, st)
		if err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
		if c.String("email") != "ann@example.com" || !c.Bool("email_verified") {
			t.Fatalf("%v", c)
		}
		// A code works once, and only with its verifier.
		if _, err := p.Exchange(ctx, code, st); err == nil {
			t.Fatal("a code was used twice")
		}
	}
}

func TestBadTokens(t *testing.T) {
	f := oidctest.New(t)
	ctx := context.Background()
	p := provider(t, f)
	now := time.Now().Unix()
	good := func() map[string]any {
		return map[string]any{"iss": f.Srv.URL, "aud": "lounge", "sub": "u", "iat": now, "exp": now + 300, "nonce": "n1"}
	}
	if _, err := p.Verify(ctx, f.Sign(good()), "n1"); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func() (map[string]any, string){
		"wrong audience": func() (map[string]any, string) { c := good(); c["aud"] = "other"; return c, "" },
		"several aud, azp": func() (map[string]any, string) {
			c := good()
			c["aud"] = []string{"lounge", "x"}
			c["azp"] = "x"
			return c, ""
		},
		"wrong issuer":    func() (map[string]any, string) { c := good(); c["iss"] = "https://evil.example"; return c, "" },
		"expired":         func() (map[string]any, string) { c := good(); c["exp"] = now - 3600; return c, "" },
		"from the future": func() (map[string]any, string) { c := good(); c["iat"] = now + 3600; return c, "" },
		"no times":        func() (map[string]any, string) { c := good(); delete(c, "exp"); return c, "" },
		"wrong nonce":     func() (map[string]any, string) { return good(), "n2" },
		"no subject":      func() (map[string]any, string) { c := good(); delete(c, "sub"); return c, "" },
		"HS256":           func() (map[string]any, string) { f.Alg = "HS256"; return good(), "" },
		"alg none":        func() (map[string]any, string) { f.Alg = "none"; return good(), "" },
	}
	for name, mk := range cases {
		f.Alg = ""
		c, nonce := mk()
		if nonce == "" {
			nonce = "n1"
		}
		if _, err := p.Verify(ctx, f.Sign(c), nonce); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	f.Alg = ""
	// A token whose body was changed after signing.
	tok := f.Sign(good())
	parts := strings.Split(tok, ".")
	c := good()
	c["sub"] = "admin"
	body, _ := json.Marshal(c)
	if _, err := p.Verify(ctx, parts[0]+"."+oidctest.B64(body)+"."+parts[2], "n1"); err == nil {
		t.Fatal("a changed token was accepted")
	}
	// Signed by a key the provider doesn't publish.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	real := f.RSA
	f.RSA = other
	forged := f.Sign(good())
	f.RSA = real
	if _, err := p.Verify(ctx, forged, "n1"); err == nil {
		t.Fatal("a token from another key was accepted")
	}
}

func TestDiscoveryChecks(t *testing.T) {
	f := oidctest.New(t)
	f.Issuer = "https://someone-else.example"
	p := provider(t, f)
	if _, err := p.Discover(context.Background()); err == nil {
		t.Fatal("metadata for another issuer was accepted")
	}
	for _, bad := range []string{"http://idp.example", "https://u:p@idp.example", "ftp://x", ""} {
		if _, err := New(Config{Issuer: bad, ClientID: "x", RedirectURL: "https://l/cb"}, nil); err == nil {
			t.Errorf("issuer %q accepted", bad)
		}
	}
	if _, err := New(Config{Issuer: "https://idp.example", ClientID: "x", RedirectURL: "http://lounge.example/cb"}, nil); err == nil {
		t.Error("an http redirect (not localhost) accepted")
	}
	// The safe client won't reach a private address unless allowed.
	c := SafeClient(false)
	if _, err := c.Get(f.Srv.URL + "/.well-known/openid-configuration"); err == nil {
		t.Fatal("reached a loopback address")
	}
}
