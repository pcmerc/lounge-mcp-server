package web

// Single sign-on (chat/sso.go has the settings and accounts; internal/oidc
// checks the provider). The flow:
//
//	GET /ui/auth/sso/start            → the provider (state, nonce and PKCE
//	                                     verifier kept in a signed cookie)
//	GET /ui/auth/sso/callback?code&state → checked; signed in → /
//	                                     (two-step on: /#sso-mfa=<ticket>)
//	GET /ui/auth/sso/start?confirm=1  → "confirm it's you" by signing in
//	                                     at the provider again
//
// Errors come back as /#sso-error=<code>: the page shows its own sentence
// for each code, so nothing the provider (or a link) says is shown as is.

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/oidc"
)

const (
	ssoCookie = "lounge_sso"
	ssoTTL    = 10 * time.Minute
)

func init() {
	methods["adminSSOConfig"] = adminMethod((*Gateway).adminSSOConfig)
	methods["adminSaveSSOConfig"] = adminMethod((*Gateway).adminSaveSSOConfig)
	methods["adminTestSSO"] = adminMethod((*Gateway).adminTestSSO)
	setLimit("adminTestSSO", 20, 10*time.Minute)
	sensitiveMethods["adminSaveSSOConfig"] = true // it decides who can sign in
}

// ssoFlow is what one sign-in remembers until the provider sends the
// person back.
type ssoFlow struct {
	oidc.Start
	Confirm string `json:"c,omitempty"` // confirming it's them: their user id
	Exp     int64  `json:"e"`
}

// ssoProvider: the provider for the current settings (kept while they're
// the same, so its metadata and keys are reused).
type ssoCache struct {
	mu  sync.Mutex
	key string
	p   *oidc.Provider
}

var ssoTestClient *http.Client // tests: trusts the fake provider's certificate

func (g *Gateway) ssoProvider() (*oidc.Provider, chat.SSOConfig, error) {
	c := g.chat.SSO()
	if !g.chat.SSOActive() {
		return nil, c, oidc.ErrConfig
	}
	key := strings.Join([]string{c.Issuer, c.ClientID, c.ClientSecret, c.RedirectURL, strings.Join(c.Scopes, " "), map[bool]string{true: "lan"}[c.AllowLAN]}, "\x00")
	g.ssoC.mu.Lock()
	defer g.ssoC.mu.Unlock()
	if g.ssoC.p != nil && g.ssoC.key == key {
		return g.ssoC.p, c, nil
	}
	client := ssoTestClient
	if client == nil {
		client = oidc.SafeClient(c.AllowLAN)
	}
	p, err := oidc.New(oidc.Config{Issuer: c.Issuer, ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: c.RedirectURL, Scopes: c.Scopes}, client)
	if err != nil {
		return nil, c, err
	}
	g.ssoC.key, g.ssoC.p = key, p
	return p, c, nil
}

// ssoFail goes back to the page with a code. When confirming it's them
// (in a small window of its own), the code says so: that window tells the
// one that opened it, and closes.
func (g *Gateway) ssoFail(w http.ResponseWriter, r *http.Request, code string, confirm ...bool) {
	kind := "sso-error"
	if len(confirm) > 0 && confirm[0] {
		kind = "sso-confirm-error"
	}
	http.Redirect(w, r, "/#"+kind+"="+code, http.StatusSeeOther)
}

func (g *Gateway) setFlowCookie(w http.ResponseWriter, r *http.Request, f ssoFlow) {
	payload, _ := json.Marshal(f)
	value := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(g.sess.sign(append([]byte("lounge-sso:"), payload...)))
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: value, Path: "/ui/auth/sso/", MaxAge: int(ssoTTL.Seconds()),
		HttpOnly: true, Secure: g.sess.secure || (g.sess.https != nil && g.sess.https(r)), SameSite: http.SameSiteLaxMode})
}

func (g *Gateway) takeFlowCookie(w http.ResponseWriter, r *http.Request) (ssoFlow, error) {
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: "", Path: "/ui/auth/sso/", MaxAge: -1, HttpOnly: true,
		Secure: g.sess.secure || (g.sess.https != nil && g.sess.https(r)), SameSite: http.SameSiteLaxMode}) // used once
	c, err := r.Cookie(ssoCookie)
	if err != nil {
		return ssoFlow{}, err
	}
	p64, s64, ok := strings.Cut(c.Value, ".")
	payload, err1 := base64.RawURLEncoding.DecodeString(p64)
	sig, err2 := base64.RawURLEncoding.DecodeString(s64)
	if !ok || err1 != nil || err2 != nil || subtle.ConstantTimeCompare(sig, g.sess.sign(append([]byte("lounge-sso:"), payload...))) != 1 {
		return ssoFlow{}, errors.New("bad sign-in cookie")
	}
	var f ssoFlow
	if err := json.Unmarshal(payload, &f); err != nil || time.Now().Unix() > f.Exp {
		return ssoFlow{}, errors.New("the sign-in took too long")
	}
	return f, nil
}

// handleSSOStart sends the person to the provider.
func (g *Gateway) handleSSOStart(w http.ResponseWriter, r *http.Request) {
	p, _, err := g.ssoProvider()
	if err != nil {
		g.ssoFail(w, r, "off", r.URL.Query().Get("confirm") == "1")
		return
	}
	f := ssoFlow{Start: oidc.NewStart(), Exp: time.Now().Add(ssoTTL).Unix()}
	prompt, confirm := "", r.URL.Query().Get("confirm") == "1"
	if confirm {
		me, err := g.sessionUser(r)
		if err != nil {
			g.ssoFail(w, r, "signed-out", true)
			return
		}
		f.Confirm, prompt = me.ID, "login"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	u, err := p.AuthURL(ctx, f.Start, prompt)
	if err != nil {
		g.log.Printf("sso: starting a sign-in: %v", err)
		g.ssoFail(w, r, "provider", confirm)
		return
	}
	g.setFlowCookie(w, r, f)
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, u, http.StatusFound)
}

// handleSSOCallback finishes a sign-in.
func (g *Gateway) handleSSOCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer") // the code is in this address
	f, err := g.takeFlowCookie(w, r)
	q := r.URL.Query()
	confirm := err == nil && f.Confirm != ""
	switch {
	case err != nil:
		g.note(r, "", "sign-in", "", false, "single sign-on: "+err.Error(), "how", "sso")
		g.ssoFail(w, r, "expired", confirm)
		return
	case subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(f.State)) != 1:
		g.note(r, "", "sign-in", "", false, "single sign-on: the state didn't match", "how", "sso")
		g.ssoFail(w, r, "expired", confirm)
		return
	case q.Get("error") != "":
		g.note(r, "", "sign-in", "", false, "single sign-on: the provider said "+clipText(q.Get("error"), 60), "how", "sso")
		g.ssoFail(w, r, "denied", confirm)
		return
	}
	p, c, err := g.ssoProvider()
	if err != nil {
		g.ssoFail(w, r, "off", confirm)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	claims, err := p.Exchange(ctx, q.Get("code"), f.Start)
	if err != nil {
		g.log.Printf("sso: a sign-in didn't check out: %v", err)
		g.note(r, "", "sign-in", "", false, "single sign-on: "+clipText(err.Error(), 120), "how", "sso")
		code := "failed"
		if errors.Is(err, oidc.ErrProvider) {
			code = "provider"
		}
		g.ssoFail(w, r, code, confirm)
		return
	}
	id := chat.SSOIdentity{Issuer: c.Issuer, Subject: claims.String("sub"), Email: claims.String("email"),
		EmailVerified: claims.Bool("email_verified"), Name: claims.String("name"), Groups: claims.Strings(c.GroupsClaim)}
	if id.Email == "" && c.TrustEmail { // Entra ID: the sign-in name is the address
		for _, k := range []string{"preferred_username", "upn"} {
			if v := claims.String(k); strings.Contains(v, "@") {
				id.Email = v
				break
			}
		}
	}

	if f.Confirm != "" { // confirming it's them: the same person, signed in again
		me, err := g.sessionUser(r)
		linked := false
		if err == nil && me.ID == f.Confirm {
			for _, l := range g.chat.SSOLinksOf(me.ID) {
				linked = linked || (l.Issuer == c.Issuer && l.Subject == id.Subject)
			}
		}
		if !linked {
			g.note(r, f.Confirm, "confirm-identity", "", false, "single sign-on: someone else signed in", "how", "sso")
			g.ssoFail(w, r, "not-you", confirm)
			return
		}
		g.note(r, me.ID, "confirm-identity", "", true, "", "how", "sso")
		g.startSession(w, r, me.ID, me.PasswordHash, time.Now(), "single sign-on")
		http.Redirect(w, r, "/#sso-confirmed", http.StatusSeeOther)
		return
	}

	u, made, err := g.chat.SSOSignIn(ctx, id)
	if err != nil {
		code := map[error]string{chat.ErrSSODomain: "domain", chat.ErrSSONoEmail: "no-email", chat.ErrSSOUnverified: "unverified", chat.ErrSSOOff: "off", chat.ErrSSOExists: "exists"}[err]
		if code == "" {
			code = "failed"
			g.log.Printf("sso: signing in %s: %v", id.Email, err)
		}
		g.note(r, "", "sign-in", id.Email, false, "single sign-on: "+err.Error(), "how", "sso")
		g.ssoFail(w, r, code)
		return
	}
	if made {
		g.note(r, u.ID, "account-created", "", true, "", "how", "single sign-on")
	}
	// Two-step sign-in, if they turned it on, still applies.
	if st, err := g.chat.MFA(r.Context(), u.ID); err == nil && st.On() {
		http.Redirect(w, r, "/#sso-mfa="+g.mfaTicket(&u), http.StatusSeeOther)
		return
	}
	g.note(r, u.ID, "sign-in", "", true, "", "how", "sso")
	g.startSession(w, r, u.ID, u.PasswordHash, time.Now(), "single sign-on")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// handleSSOMFA: the page, back from the provider with a two-step ticket,
// asks what the second step offers (POST /ui/auth/sso/mfa {ticket}).
func (g *Gateway) handleSSOMFA(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Ticket string `json:"ticket"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	u, _, err := g.readTicket(r.Context(), p.Ticket)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "That sign-in took too long. Sign in again.", "restart": true})
		return
	}
	st, err := g.chat.MFA(r.Context(), u.ID)
	if err != nil || !st.On() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Sign in again."})
		return
	}
	out := map[string]any{"mfa_required": true, "ticket": p.Ticket, "methods": st.Methods()}
	if st.EmailOn && u.Email != "" {
		out["email_hint"] = maskEmail(u.Email)
	}
	writeJSON(w, http.StatusOK, out)
}

// ssoBlocks: with SSO required, only admins (and -admins names) may sign
// in another way, so they can still get in when the provider is down.
func (g *Gateway) ssoBlocks(u *chat.User) bool {
	return g.chat.SSORequired() && !g.decorate(u).IsAdmin
}

const ssoRequiredMsg = "This server uses single sign-on: use the sign-in button for your organisation."

// ---------------------------------------------------------------- admin

type ssoView struct {
	chat.SSOConfig
	HasSecret bool `json:"has_secret"`
}

func (g *Gateway) adminSSOConfig(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	c := g.chat.SSO()
	v := ssoView{SSOConfig: c, HasSecret: c.ClientSecret != ""}
	v.ClientSecret = ""
	suggested := ""
	if mc, ok := g.mailConfig(context.Background()); ok && mc.BaseURL != "" {
		suggested = strings.TrimRight(mc.BaseURL, "/") + "/ui/auth/sso/callback"
	}
	groups, _ := g.chat.Groups(context.Background())
	return map[string]any{"config": v, "suggested_redirect": suggested, "groups": groups, "active": g.chat.SSOActive()}, nil
}

func (g *Gateway) adminSaveSSOConfig(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Config chat.SSOConfig `json:"config"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, err := g.chat.SaveSSO(ctx, p.Config)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s saved single sign-on (on=%v, required=%v, issuer %s, domains %v)", me.ID, c.Enabled, c.Require, c.Issuer, c.Domains)
	return g.adminSSOConfig(ctx, me, nil)
}

// adminTestSSO fetches the provider's metadata and keys for the settings
// as saved (or as given), and says what it found.
func (g *Gateway) adminTestSSO(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Issuer   string `json:"issuer"`
		AllowLAN bool   `json:"allow_lan"`
	}
	_ = decode(raw, &p)
	if p.Issuer == "" {
		p.Issuer = g.chat.SSO().Issuer
	}
	client := ssoTestClient
	if client == nil {
		client = oidc.SafeClient(p.AllowLAN)
	}
	prov, err := oidc.New(oidc.Config{Issuer: p.Issuer, ClientID: "test", RedirectURL: "https://example.invalid/ui/auth/sso/callback"}, client)
	if err != nil {
		return nil, badParams(sentence(err.Error()) + ".")
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	d, err := prov.Discover(tctx)
	if err != nil {
		return nil, badParams(sentence(err.Error()) + ".")
	}
	host := func(s string) string {
		if u, err := url.Parse(s); err == nil {
			return u.Host
		}
		return s
	}
	return map[string]any{"ok": true, "issuer": d.Issuer, "authorization": host(d.AuthorizationEndpoint), "token": host(d.TokenEndpoint)}, nil
}
