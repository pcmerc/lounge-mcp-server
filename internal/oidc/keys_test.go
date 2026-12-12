package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A published EC key whose point isn't on P-256 is left out.
func TestFetchKeysDropsPointsOffTheCurve(t *testing.T) {
	good, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	coord := func(v byte) []byte { b := make([]byte, 32); b[31] = v; return b }
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth",
				"token_endpoint": srv.URL + "/token", "jwks_uri": srv.URL + "/keys"})
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{
				{"kty": "EC", "kid": "off", "crv": "P-256", "x": b64(coord(1)), "y": b64(coord(1))},
				{"kty": "EC", "kid": "short", "crv": "P-256", "x": b64(good.X.Bytes()[:31]), "y": b64(good.Y.FillBytes(make([]byte, 32)))},
				{"kty": "EC", "kid": "good", "crv": "P-256", "x": b64(good.X.FillBytes(make([]byte, 32))), "y": b64(good.Y.FillBytes(make([]byte, 32)))},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := New(Config{Issuer: srv.URL, ClientID: "lounge", ClientSecret: "s", RedirectURL: "https://lounge.test/cb"}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.fetchKeys(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(p.keys) != 1 || p.keys["good"] == nil {
		t.Fatalf("keys = %v, want only the one on the curve", p.keys)
	}
	if k := p.keys["good"].(*ecdsa.PublicKey); !k.Equal(&good.PublicKey) {
		t.Fatal("the good key changed on the way")
	}
}
