// Package oidc signs people in with an OpenID Connect provider (Microsoft
// Entra ID, Google, Okta, Keycloak, Authentik…): the authorization code flow
// with PKCE, state and nonce, and ID tokens checked against the provider's
// published keys. Only the standard library is used.
//
// What is checked, and why:
//
//   - The issuer is an https:// URL, and its discovery document must name
//     that same issuer (a document for another issuer is refused).
//   - Every endpoint it names is https://.
//   - ID tokens must be signed with RS256, PS256 or ES256 by a key in the
//     provider's key set ("none" and shared-secret HS* are refused: a token
//     signed with the client secret would be forgeable by anyone holding it).
//   - iss must be the issuer, aud must hold the client id (with several
//     audiences, azp must be the client id), exp must be in the future and
//     iat not in the future (a minute's slack for clocks), and nonce must be
//     the one this sign-in sent.
//   - Codes are exchanged with the PKCE verifier, so a code caught on its
//     way back is useless on its own.
package oidc

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mcpserver/internal/netproxy"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Config is a provider as an admin sets it up.
type Config struct {
	Issuer       string // e.g. https://login.microsoftonline.com/<tenant>/v2.0
	ClientID     string
	ClientSecret string
	RedirectURL  string // https://lounge.example.com/ui/auth/sso/callback
	Scopes       []string
}

// Discovery is the part of the provider's metadata used here.
type Discovery struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
	EndSessionEndpoint    string   `json:"end_session_endpoint,omitempty"`
}

// Claims are an ID token's claims (all of them, as JSON values).
type Claims map[string]any

// String returns a claim as a string ("" if missing or not a string).
func (c Claims) String(k string) string {
	s, _ := c[k].(string)
	return s
}

// Bool reads a boolean claim (some providers send "true" as a string).
func (c Claims) Bool(k string) bool {
	switch v := c[k].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	}
	return false
}

// Strings reads a claim that is a list of strings (or one string).
func (c Claims) Strings(k string) []string {
	switch v := c[k].(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Provider talks to one identity provider. Its metadata and keys are kept
// for an hour (keys are fetched again when a token names a key it hasn't
// seen, at most once a minute).
type Provider struct {
	cfg    Config
	client *http.Client

	mu       sync.Mutex
	disc     *Discovery
	discAt   time.Time
	keys     map[string]crypto.PublicKey
	keysAt   time.Time
	keysTry  time.Time
	now      func() time.Time
	AllowLAN bool // the provider may be on the local network (a Keycloak on your network)
}

// Errors people (and logs) can tell apart.
var (
	ErrConfig   = errors.New("single sign-on isn't set up correctly")
	ErrProvider = errors.New("the sign-in provider couldn't be reached or answered strangely")
	ErrToken    = errors.New("the sign-in provider's answer didn't check out")
)

const cacheFor = time.Hour

// New checks a configuration and makes a provider for it.
func New(cfg Config, client *http.Client) (*Provider, error) {
	cfg.Issuer = strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	if err := httpsURL(cfg.Issuer); err != nil {
		return nil, fmt.Errorf("%w: the issuer %v", ErrConfig, err)
	}
	if err := httpsURL(cfg.RedirectURL); err != nil && !isLocalHTTP(cfg.RedirectURL) {
		return nil, fmt.Errorf("%w: the redirect address %v", ErrConfig, err)
	}
	if cfg.ClientID == "" {
		return nil, fmt.Errorf("%w: the client id is missing", ErrConfig)
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "email", "profile"}
	}
	if !contains(cfg.Scopes, "openid") {
		cfg.Scopes = append([]string{"openid"}, cfg.Scopes...)
	}
	p := &Provider{cfg: cfg, client: client, now: time.Now}
	if p.client == nil {
		p.client = SafeClient(false)
	}
	return p, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func httpsURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("must be an https:// address")
	}
	return nil
}

// isLocalHTTP allows http://localhost redirects (testing a Lounge on your
// own computer; providers allow those too).
func isLocalHTTP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	h := u.Hostname()
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// SafeClient is an HTTP client for talking to a provider: no proxy from
// the environment, time limits, https-only redirects (at most three), and
// never link-local or cloud metadata addresses; private addresses only when
// allowLAN (an admin set up a provider on their own network).
func SafeClient(allowLAN bool) *http.Client {
	// Through the outbound proxy when there is one (netproxy), with the
	// destination's addresses checked either way.
	g := netproxy.Guard{Timeout: 10 * time.Second, Check: func(a netip.Addr) error {
		ip := net.IP(a.AsSlice())
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return errors.New("that address isn't allowed")
		}
		if !allowLAN && (ip.IsPrivate() || ip.IsLoopback()) {
			return errors.New("that address is on a private network")
		}
		return nil
	}}
	tr := &http.Transport{Proxy: g.Proxy, DialContext: g.Dial, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second, MaxIdleConns: 4, IdleConnTimeout: time.Minute}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" {
			return errors.New("redirected away from https")
		}
		return nil
	}}
}

// getJSON fetches a small JSON document.
func (p *Provider) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// Discover fetches (or returns the kept) metadata.
func (p *Provider) Discover(ctx context.Context) (*Discovery, error) {
	p.mu.Lock()
	if p.disc != nil && p.now().Sub(p.discAt) < cacheFor {
		d := p.disc
		p.mu.Unlock()
		return d, nil
	}
	p.mu.Unlock()
	var d Discovery
	if err := p.getJSON(ctx, p.cfg.Issuer+"/.well-known/openid-configuration", &d); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrProvider, err)
	}
	if strings.TrimRight(d.Issuer, "/") != p.cfg.Issuer {
		return nil, fmt.Errorf("%w: its metadata names the issuer %q, not %q", ErrConfig, d.Issuer, p.cfg.Issuer)
	}
	for _, u := range []string{d.AuthorizationEndpoint, d.TokenEndpoint, d.JWKSURI} {
		if httpsURL(u) != nil {
			return nil, fmt.Errorf("%w: its metadata has an endpoint that isn't https:// (%q)", ErrProvider, u)
		}
	}
	p.mu.Lock()
	p.disc, p.discAt = &d, p.now()
	p.mu.Unlock()
	return &d, nil
}

// ---------------------------------------------------------------- starting a sign-in

// Start is what one sign-in needs to remember until the provider sends the
// person back (kept in a short-lived, signed cookie).
type Start struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"` // PKCE
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewStart makes fresh state, nonce and PKCE verifier.
func NewStart() Start {
	return Start{State: random(32), Nonce: random(32), Verifier: random(48)}
}

// AuthURL is where to send the person to sign in. prompt may be "login"
// (to make them sign in again, for "confirm it's you").
func (p *Provider) AuthURL(ctx context.Context, st Start, prompt string) (string, error) {
	d, err := p.Discover(ctx)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(st.Verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.cfg.ClientID},
		"redirect_uri":          {p.cfg.RedirectURL},
		"scope":                 {strings.Join(p.cfg.Scopes, " ")},
		"state":                 {st.State},
		"nonce":                 {st.Nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if prompt != "" {
		q.Set("prompt", prompt)
		q.Set("max_age", "0")
	}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return d.AuthorizationEndpoint + sep + q.Encode(), nil
}

// ---------------------------------------------------------------- finishing it

// Exchange trades the code for tokens and returns the checked ID token's
// claims.
func (p *Provider) Exchange(ctx context.Context, code string, st Start) (Claims, error) {
	if code == "" || len(code) > 4096 {
		return nil, fmt.Errorf("%w: no code", ErrToken)
	}
	d, err := p.Discover(ctx)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.cfg.RedirectURL},
		"code_verifier": {st.Verifier},
		"client_id":     {p.cfg.ClientID},
	}
	basic := p.cfg.ClientSecret != "" && (len(d.TokenAuthMethods) == 0 || contains(d.TokenAuthMethods, "client_secret_basic"))
	if p.cfg.ClientSecret != "" && !basic {
		form.Set("client_secret", p.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		req.SetBasicAuth(url.QueryEscape(p.cfg.ClientID), url.QueryEscape(p.cfg.ClientSecret))
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrProvider, err)
	}
	defer resp.Body.Close()
	var tok struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
		Desc    string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return nil, fmt.Errorf("%w: the token answer wasn't JSON (%s)", ErrProvider, resp.Status)
	}
	if resp.StatusCode != http.StatusOK || tok.IDToken == "" {
		return nil, fmt.Errorf("%w: %s %s %s", ErrProvider, resp.Status, tok.Error, clip(tok.Desc, 200))
	}
	return p.Verify(ctx, tok.IDToken, st.Nonce)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// Verify checks an ID token (signature, issuer, audience, times, nonce).
func (p *Provider) Verify(ctx context.Context, raw, nonce string) (Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || len(raw) > 64<<10 {
		return nil, fmt.Errorf("%w: not a token", ErrToken)
	}
	var head struct {
		Alg  string   `json:"alg"`
		Kid  string   `json:"kid"`
		Crit []string `json:"crit"`
	}
	if err := decodePart(parts[0], &head); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrToken, err)
	}
	if len(head.Crit) > 0 {
		return nil, fmt.Errorf("%w: it needs extensions this server doesn't know", ErrToken)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("%w: bad signature encoding", ErrToken)
	}
	key, err := p.key(ctx, head.Kid)
	if err != nil {
		return nil, err
	}
	signed := []byte(parts[0] + "." + parts[1])
	if err := checkSig(head.Alg, key, signed, sig); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrToken, err)
	}
	var c Claims
	dec := json.NewDecoder(bytes.NewReader(mustDecode(parts[1])))
	dec.UseNumber()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%w: bad claims", ErrToken)
	}
	now := p.now()
	const skew = time.Minute
	if strings.TrimRight(c.String("iss"), "/") != p.cfg.Issuer {
		return nil, fmt.Errorf("%w: issued by %q", ErrToken, c.String("iss"))
	}
	aud := c.Strings("aud")
	if !contains(aud, p.cfg.ClientID) {
		return nil, fmt.Errorf("%w: it's for another application", ErrToken)
	}
	if len(aud) > 1 && c.String("azp") != p.cfg.ClientID {
		return nil, fmt.Errorf("%w: it was issued to another application", ErrToken)
	}
	exp, ok1 := numClaim(c, "exp")
	iat, ok2 := numClaim(c, "iat")
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("%w: it has no times", ErrToken)
	}
	if now.After(time.Unix(exp, 0).Add(skew)) {
		return nil, fmt.Errorf("%w: it has expired", ErrToken)
	}
	if time.Unix(iat, 0).After(now.Add(skew)) {
		return nil, fmt.Errorf("%w: it's from the future", ErrToken)
	}
	if nonce == "" || c.String("nonce") != nonce {
		return nil, fmt.Errorf("%w: it isn't for this sign-in (nonce)", ErrToken)
	}
	if c.String("sub") == "" {
		return nil, fmt.Errorf("%w: it doesn't say who", ErrToken)
	}
	return c, nil
}

func numClaim(c Claims, k string) (int64, bool) {
	switch v := c[k].(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n, true
		}
		if f, err := v.Float64(); err == nil {
			return int64(f), true
		}
	case float64:
		return int64(v), true
	}
	return 0, false
}

func decodePart(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return errors.New("bad encoding")
	}
	return json.Unmarshal(b, v)
}

func mustDecode(s string) []byte {
	b, _ := base64.RawURLEncoding.DecodeString(s)
	return b
}

// checkSig verifies a JWS signature with an allowed algorithm.
func checkSig(alg string, key crypto.PublicKey, signed, sig []byte) error {
	sum := sha256.Sum256(signed)
	switch alg {
	case "RS256", "PS256":
		k, ok := key.(*rsa.PublicKey)
		if !ok {
			return errors.New("the key doesn't match the algorithm")
		}
		if k.N.BitLen() < 2048 {
			return errors.New("the key is too weak")
		}
		if alg == "RS256" {
			return rsa.VerifyPKCS1v15(k, crypto.SHA256, sum[:], sig)
		}
		return rsa.VerifyPSS(k, crypto.SHA256, sum[:], sig, nil)
	case "ES256":
		k, ok := key.(*ecdsa.PublicKey)
		if !ok || k.Curve != elliptic.P256() || len(sig) != 64 {
			return errors.New("the key doesn't match the algorithm")
		}
		r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
		if !ecdsa.Verify(k, sum[:], r, s) {
			return errors.New("bad signature")
		}
		return nil
	}
	return fmt.Errorf("the algorithm %q isn't accepted", alg)
}

// ---------------------------------------------------------------- keys

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// key finds the signing key a token names (fetching the key set when it's
// old, or names a key not seen yet, at most once a minute).
func (p *Provider) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	p.mu.Lock()
	fresh := p.keys != nil && p.now().Sub(p.keysAt) < cacheFor
	k, have := p.keys[kid]
	canTry := p.now().Sub(p.keysTry) > time.Minute
	p.mu.Unlock()
	if have && fresh {
		return k, nil
	}
	if !canTry && p.keys != nil {
		if have {
			return k, nil
		}
		return nil, fmt.Errorf("%w: signed with an unknown key", ErrToken)
	}
	if err := p.fetchKeys(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if k, ok := p.keys[kid]; ok {
		return k, nil
	}
	if kid == "" && len(p.keys) == 1 { // a provider with one key may leave kid out
		for _, k := range p.keys {
			return k, nil
		}
	}
	return nil, fmt.Errorf("%w: signed with an unknown key", ErrToken)
}

func (p *Provider) fetchKeys(ctx context.Context) error {
	p.mu.Lock()
	p.keysTry = p.now()
	p.mu.Unlock()
	d, err := p.Discover(ctx)
	if err != nil {
		return err
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := p.getJSON(ctx, d.JWKSURI, &set); err != nil {
		return fmt.Errorf("%w: keys: %v", ErrProvider, err)
	}
	keys := map[string]crypto.PublicKey{}
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		switch k.Kty {
		case "RSA":
			n, err1 := base64.RawURLEncoding.DecodeString(k.N)
			e, err2 := base64.RawURLEncoding.DecodeString(k.E)
			if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
				continue
			}
			ei := 0
			for _, b := range e {
				ei = ei<<8 | int(b)
			}
			keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: ei}
		case "EC":
			if k.Crv != "P-256" {
				continue
			}
			x, err1 := base64.RawURLEncoding.DecodeString(k.X)
			y, err2 := base64.RawURLEncoding.DecodeString(k.Y)
			if err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
				continue
			}
			// crypto/ecdh checks the point is on the curve.
			if _, err := ecdh.P256().NewPublicKey(append(append([]byte{4}, x...), y...)); err != nil {
				continue
			}
			pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
			keys[k.Kid] = pub
		}
	}
	if len(keys) == 0 {
		return fmt.Errorf("%w: it published no signing keys this server can use", ErrProvider)
	}
	p.mu.Lock()
	p.keys, p.keysAt = keys, p.now()
	p.mu.Unlock()
	return nil
}
