package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// A server that restarts with the same secret keeps everyone signed in; one
// with another secret doesn't accept the old cookies.
func TestSignInsSurviveARestart(t *testing.T) {
	r := newRig(t)
	secret := bytes.Repeat([]byte("k"), 32)
	cfg := r.cfg
	cfg.Secret = secret
	gw, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	before := httptest.NewServer(gw.Handler())
	defer before.Close()
	r.ts, r.gw = before, gw
	ann := r.signup(t, "ann")
	cookies := ann.c.Jar.Cookies(mustURL(before.URL))

	whoOn := func(secret []byte) string {
		cfg := r.cfg
		cfg.Secret = secret
		gw, err := New(cfg) // "after the restart": a new gateway, same accounts
		if err != nil {
			t.Fatal(err)
		}
		after := httptest.NewServer(gw.Handler())
		defer after.Close()
		req, _ := http.NewRequest("GET", after.URL+"/ui/auth/session", nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			User *struct{ ID string } `json:"user"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Errorf("json.NewDecoder(resp.Body).Decode: %v", err)
		}
		if out.User == nil {
			return ""
		}
		return out.User.ID
	}
	if who := whoOn(secret); who != "ann" {
		t.Errorf("same secret after a restart: signed in as %q, want ann", who)
	}
	if who := whoOn(bytes.Repeat([]byte("x"), 32)); who != "" {
		t.Errorf("another secret accepted the old cookie (%q)", who)
	}
}

func mustURL(s string) *url.URL { u, _ := url.Parse(s); return u }
