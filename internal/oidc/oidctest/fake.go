// Package oidctest is a small OpenID Connect provider for tests: discovery,
// keys (RSA and P-256), and a token endpoint that checks the client secret,
// the PKCE verifier and the redirect address.
package oidctest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// FakeIdP is a small OpenID provider for tests (also used by other packages'
// tests through NewFakeIdP).
type FakeIdP struct {
	Srv      *httptest.Server
	RSA      *rsa.PrivateKey
	EC       *ecdsa.PrivateKey
	ClientID string
	Secret   string

	mu     sync.Mutex
	codes  map[string]fakeCode
	Claims func(nonce string) map[string]any // what the next ID token says
	Alg    string                            // RS256 (default), ES256, or a broken one for tests
	Issuer string                            // what discovery says (default: the server's URL)
}

type fakeCode struct {
	challenge, nonce, redirect string
}

// B64 is base64url without padding.
func B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// New starts a fake provider (closed when the test ends).
func New(t testing.TB) *FakeIdP {
	t.Helper()
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f := &FakeIdP{RSA: rk, EC: ek, ClientID: "lounge", Secret: "s3cret", codes: map[string]fakeCode{}}
	f.Srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Srv.Close)
	return f
}

// IssuerURL is what the provider calls itself.
func (f *FakeIdP) IssuerURL() string {
	if f.Issuer != "" {
		return f.Issuer
	}
	return f.Srv.URL
}

func (f *FakeIdP) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": f.IssuerURL(), "authorization_endpoint": f.Srv.URL + "/auth",
			"token_endpoint": f.Srv.URL + "/token", "jwks_uri": f.Srv.URL + "/keys", "token_endpoint_auth_methods_supported": []string{"client_secret_basic"}})
	case "/keys":
		e := big.NewInt(int64(f.RSA.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{
			{"kty": "RSA", "kid": "r1", "use": "sig", "n": B64(f.RSA.N.Bytes()), "e": B64(e)},
			{"kty": "EC", "kid": "e1", "crv": "P-256", "x": B64(f.EC.X.FillBytes(make([]byte, 32))), "y": B64(f.EC.Y.FillBytes(make([]byte, 32)))},
		}})
	case "/token":
		id, secret, ok := r.BasicAuth()
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
		if !ok || id != f.ClientID || secret != f.Secret {
			w.WriteHeader(401)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		c, found := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !found || B64(sum[:]) != c.challenge || r.Form.Get("redirect_uri") != c.redirect {
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id_token": f.Sign(f.claimsFor(c.nonce)), "access_token": "x", "token_type": "Bearer"})
	default:
		http.NotFound(w, r)
	}
}

func (f *FakeIdP) claimsFor(nonce string) map[string]any {
	if f.Claims != nil {
		return f.Claims(nonce)
	}
	now := time.Now().Unix()
	return map[string]any{"iss": f.IssuerURL(), "aud": f.ClientID, "sub": "user-1", "email": "ann@example.com", "email_verified": true,
		"name": "Ann Example", "iat": now, "exp": now + 300, "nonce": nonce}
}

// Approve is the provider's sign-in page: it takes the authorization URL
// and returns the code it would send back.
func (f *FakeIdP) Approve(authURL string) (code, state string) {
	u, _ := url.Parse(authURL)
	q := u.Query()
	code = "code-" + q.Get("state")[:8]
	f.mu.Lock()
	f.codes[code] = fakeCode{challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), redirect: q.Get("redirect_uri")}
	f.mu.Unlock()
	return code, q.Get("state")
}

// Sign makes an ID token.
func (f *FakeIdP) Sign(claims map[string]any) string {
	alg := f.Alg
	if alg == "" {
		alg = "RS256"
	}
	kid := map[string]string{"RS256": "r1", "PS256": "r1", "ES256": "e1"}[alg]
	head, _ := json.Marshal(map[string]any{"alg": alg, "kid": kid, "typ": "JWT"})
	body, _ := json.Marshal(claims)
	signed := B64(head) + "." + B64(body)
	sum := sha256.Sum256([]byte(signed))
	var sig []byte
	switch alg {
	case "RS256":
		sig, _ = rsa.SignPKCS1v15(rand.Reader, f.RSA, crypto.SHA256, sum[:])
	case "PS256":
		sig, _ = rsa.SignPSS(rand.Reader, f.RSA, crypto.SHA256, sum[:], nil)
	case "ES256":
		r, s, _ := ecdsa.Sign(rand.Reader, f.EC, sum[:])
		sig = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	case "HS256":
		m := hmac.New(sha256.New, []byte(f.Secret))
		m.Write([]byte(signed))
		sig = m.Sum(nil)
	case "none":
		sig = nil
	}
	return signed + "." + B64(sig)
}
