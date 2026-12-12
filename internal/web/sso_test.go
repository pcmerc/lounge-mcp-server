package web

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/oidc/oidctest"
)

// ssoClient signs in through the fake provider; it returns where the
// Lounge sent the browser at the end.
func ssoSignIn(t *testing.T, r *rig, idp *oidctest.FakeIdP, c *client, query string, tamper func(code, state string) (string, string)) string {
	t.Helper()
	noFollow := *c.c
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Get(r.ts.URL + "/ui/auth/sso/start" + query)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, idp.Srv.URL+"/auth?") {
		return loc // an error, back at the Lounge
	}
	code, state := idp.Approve(loc)
	if tamper != nil {
		code, state = tamper(code, state)
	}
	resp, err = noFollow.Get(r.ts.URL + "/ui/auth/sso/callback?code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Header.Get("Location")
}

func newSSORig(t *testing.T) (*rig, *client, *oidctest.FakeIdP) {
	r := newRig(t)
	ann := r.signup(t, "ann") // the first account: admin
	idp := oidctest.New(t)
	ssoTestClient = idp.Srv.Client()
	t.Cleanup(func() { ssoTestClient = nil })
	return r, ann, idp
}

func ssoSettings(idp *oidctest.FakeIdP, extra map[string]any) map[string]any {
	c := map[string]any{"enabled": true, "label": "Sign in with Example", "issuer": idp.Srv.URL, "client_id": idp.ClientID,
		"client_secret": idp.Secret, "redirect_url": "https://lounge.test/ui/auth/sso/callback", "domains": []string{"example.com"}}
	for k, v := range extra {
		c[k] = v
	}
	return map[string]any{"config": c}
}

func freshClient(t *testing.T, r *rig) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, c: &http.Client{Jar: jar}, ts: r.ts}
}

func TestSSOSignIn(t *testing.T) {
	r, ann, idp := newSSORig(t)
	// Not set up: the start page says so.
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", nil); loc != "/#sso-error=off" {
		t.Fatalf("%q", loc)
	}
	bo := r.signup(t, "bo")
	if _, e := bo.rpc("adminSaveSSOConfig", ssoSettings(idp, nil)); e == nil {
		t.Fatal("a person changed the SSO settings")
	}
	if _, e := ann.rpc("adminSaveSSOConfig", ssoSettings(idp, map[string]any{"issuer": "http://idp.example"})); e == nil {
		t.Fatal("an http issuer was accepted")
	}
	if _, e := ann.rpc("adminSaveSSOConfig", ssoSettings(idp, map[string]any{"domains": []string{}})); e == nil {
		t.Fatal("no domains accepted")
	}
	got := ann.must("adminSaveSSOConfig", ssoSettings(idp, nil))
	if cfg := got["config"].(map[string]any); cfg["client_secret"] != nil && cfg["client_secret"] != "" || got["config"].(map[string]any)["has_secret"] != true {
		t.Fatalf("the secret came back to the page: %v", cfg)
	}
	if out := ann.must("adminTestSSO", map[string]any{}); out["ok"] != true {
		t.Fatalf("%v", out)
	}

	// A new person: an account is made, signed in, email confirmed.
	c := freshClient(t, r)
	if loc := ssoSignIn(t, r, idp, c, "", nil); loc != "/" {
		t.Fatalf("%q", loc)
	}
	me := c.must("bootstrap", nil)["me"].(map[string]any)
	if me["id"] != "ann2" && me["id"] != "ann" && !strings.HasPrefix(me["id"].(string), "ann") || me["is_admin"] == true {
		t.Fatalf("%v", me)
	}
	newID := me["id"].(string)
	if newID == "ann" {
		t.Fatal("took over ann's account by name")
	}
	u, _ := r.svc.Store().GetUser(t.Context(), newID)
	if u.Email != "ann@example.com" || !u.EmailVerified || u.PasswordHash != "" {
		t.Fatalf("%+v", u)
	}
	// The same subject again: the same account, even if the address changed.
	idp.Claims = func(nonce string) map[string]any {
		now := time.Now().Unix()
		return map[string]any{"iss": idp.Srv.URL, "aud": idp.ClientID, "sub": "user-1", "email": "ann.new@example.com", "email_verified": true, "iat": now, "exp": now + 300, "nonce": nonce}
	}
	c2 := freshClient(t, r)
	ssoSignIn(t, r, idp, c2, "", nil)
	if c2.must("bootstrap", nil)["me"].(map[string]any)["id"] != newID {
		t.Fatal("a returning person got another account")
	}

	// Refusals: another domain, an unconfirmed address, a replayed or forged state.
	claims := func(sub, email string, verified bool) func(string) map[string]any {
		return func(nonce string) map[string]any {
			now := time.Now().Unix()
			return map[string]any{"iss": idp.Srv.URL, "aud": idp.ClientID, "sub": sub, "email": email, "email_verified": verified, "iat": now, "exp": now + 300, "nonce": nonce}
		}
	}
	idp.Claims = claims("x-1", "eve@evil.example", true)
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", nil); loc != "/#sso-error=domain" {
		t.Fatalf("other domain: %q", loc)
	}
	idp.Claims = claims("x-2", "cy@example.com", false)
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", nil); loc != "/#sso-error=no-email" {
		t.Fatalf("unverified: %q", loc)
	}
	idp.Claims = claims("x-3", "dee@example.com", true)
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", func(code, state string) (string, string) { return code, state + "x" }); loc != "/#sso-error=expired" {
		t.Fatalf("forged state: %q", loc)
	}
	// Without the start's cookie (another browser), the callback is refused.
	other := freshClient(t, r)
	noFollow := *other.c
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, _ := noFollow.Get(r.ts.URL + "/ui/auth/sso/callback?code=x&state=y")
	resp.Body.Close()
	if resp.Header.Get("Location") != "/#sso-error=expired" {
		t.Fatalf("%q", resp.Header.Get("Location"))
	}

	// An existing account with that address, confirmed: linked, not duplicated.
	if err := r.svc.Store().SetUserEmail(t.Context(), "bo", "bo@example.com", true); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	idp.Claims = claims("bo-sub", "bo@example.com", true)
	c3 := freshClient(t, r)
	ssoSignIn(t, r, idp, c3, "", nil)
	if c3.must("bootstrap", nil)["me"].(map[string]any)["id"] != "bo" {
		t.Fatal("not linked to bo")
	}
	// Unconfirmed: refused (it might not be theirs).
	cy := r.signup(t, "cy")
	_ = cy
	if err := r.svc.Store().SetUserEmail(t.Context(), "cy", "cy2@example.com", false); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	idp.Claims = claims("cy-sub", "cy2@example.com", true)
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", nil); loc != "/#sso-error=unverified" {
		t.Fatalf("unconfirmed link: %q", loc)
	}
	// An admin's account isn't linked by address (the provider would hold the keys to it).
	if err := r.svc.Store().SetUserEmail(t.Context(), "ann", "boss@example.com", true); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	idp.Claims = claims("boss-sub", "boss@example.com", true)
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", nil); loc != "/#sso-error=exists" {
		t.Fatalf("admin linked: %q", loc)
	}
	// Trusted-but-unconfirmed addresses make accounts, but don't take over one.
	ann.must("adminSaveSSOConfig", ssoSettings(idp, map[string]any{"trust_email": true}))
	r.signup(t, "gus")
	if err := r.svc.Store().SetUserEmail(t.Context(), "gus", "gus@example.com", true); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	idp.Claims = claims("gus-sub", "gus@example.com", false)
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", nil); loc != "/#sso-error=exists" {
		t.Fatalf("trusted address took over an account: %q", loc)
	}
	idp.Claims = claims("hal-sub", "hal@example.com", false)
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "", nil); loc != "/" {
		t.Fatalf("trusted address, new person: %q", loc)
	}
}

func TestSSORequiredAndGroups(t *testing.T) {
	r, ann, idp := newSSORig(t)
	g := ann.must("adminSaveGroup", map[string]any{"name": "Engineering"})
	gid := g["id"].(string)
	stay := ann.must("adminSaveGroup", map[string]any{"name": "Hand-made", "members": []string{"ann"}})
	ann.must("adminSaveSSOConfig", ssoSettings(idp, map[string]any{"require": true, "group_map": []map[string]any{{"value": "eng-guid", "group": gid}}}))
	anon := freshClient(t, r)
	if status, _ := anon.post("/ui/auth/signup", map[string]string{"username": "zed", "password": "correct horse"}); status != 403 {
		t.Fatalf("sign-up with SSO required: %d", status)
	}
	// An admin can still use the password (the provider may be down).
	if status, _ := freshClient(t, r).post("/ui/auth/login", map[string]string{"username": "ann", "password": "correct horse"}); status != 200 {
		t.Fatalf("admin password sign-in: %d", status)
	}
	// Groups follow the provider; the provider never makes an admin.
	idp.Claims = func(nonce string) map[string]any {
		now := time.Now().Unix()
		return map[string]any{"iss": idp.Srv.URL, "aud": idp.ClientID, "sub": "e-1", "email": "eli@example.com", "email_verified": true,
			"groups": []string{"eng-guid", "admins"}, "is_admin": true, "iat": now, "exp": now + 300, "nonce": nonce}
	}
	c := freshClient(t, r)
	if loc := ssoSignIn(t, r, idp, c, "", nil); loc != "/" {
		t.Fatalf("%q", loc)
	}
	me := c.must("bootstrap", nil)["me"].(map[string]any)
	if me["is_admin"] == true {
		t.Fatal("the provider made an admin")
	}
	inGroup := func(id, user string) bool {
		gs, _ := r.svc.Groups(t.Context())
		for _, x := range gs {
			if x.ID == id {
				for _, m := range x.Members {
					if m == user {
						return true
					}
				}
			}
		}
		return false
	}
	eli := me["id"].(string)
	if !inGroup(gid, eli) {
		t.Fatal("not added to the mapped group")
	}
	// Out of the provider's group: out of the mapped one; others untouched.
	idp.Claims = func(nonce string) map[string]any {
		now := time.Now().Unix()
		return map[string]any{"iss": idp.Srv.URL, "aud": idp.ClientID, "sub": "e-1", "email": "eli@example.com", "email_verified": true, "iat": now, "exp": now + 300, "nonce": nonce}
	}
	ssoSignIn(t, r, idp, freshClient(t, r), "", nil)
	if inGroup(gid, eli) || !inGroup(stay["id"].(string), "ann") {
		t.Fatal("groups not kept in step")
	}
	// Someone with a password, not an admin: refused while SSO is required.
	ann.must("adminSaveSSOConfig", ssoSettings(idp, map[string]any{"require": false}))
	r.signup(t, "fay")
	ann.must("adminSaveSSOConfig", ssoSettings(idp, map[string]any{"require": true}))
	if status, body := freshClient(t, r).post("/ui/auth/login", map[string]string{"username": "fay", "password": "correct horse"}); status != 403 || !strings.Contains(string(body), "single sign-on") {
		t.Fatalf("password with SSO required: %d %s", status, body)
	}
	if status, _ := freshClient(t, r).post("/ui/auth/login", map[string]string{"username": "fay", "password": "wrong one"}); status != 401 {
		t.Fatal("a wrong password should still just be wrong")
	}
	// The session tells the sign-in page about the button.
	resp, _ := http.Get(r.ts.URL + "/ui/auth/session")
	var s struct {
		SSO    map[string]any `json:"sso"`
		Signup bool           `json:"signup"`
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	if s.SSO["label"] != "Sign in with Example" || s.Signup {
		t.Fatalf("%+v", s)
	}
}

// Confirming it's you with SSO: only the same person counts.
func TestSSOConfirm(t *testing.T) {
	r, ann, idp := newSSORig(t)
	ann.must("adminSaveSSOConfig", ssoSettings(idp, nil))
	c := freshClient(t, r)
	ssoSignIn(t, r, idp, c, "", nil)
	if loc := ssoSignIn(t, r, idp, c, "?confirm=1", nil); loc != "/#sso-confirmed" {
		t.Fatalf("%q", loc)
	}
	idp.Claims = func(nonce string) map[string]any {
		now := time.Now().Unix()
		return map[string]any{"iss": idp.Srv.URL, "aud": idp.ClientID, "sub": "someone-else", "email": "mal@example.com", "email_verified": true, "iat": now, "exp": now + 300, "nonce": nonce}
	}
	if loc := ssoSignIn(t, r, idp, c, "?confirm=1", nil); loc != "/#sso-confirm-error=not-you" {
		t.Fatalf("%q", loc)
	}
	if loc := ssoSignIn(t, r, idp, freshClient(t, r), "?confirm=1", nil); loc != "/#sso-confirm-error=signed-out" {
		t.Fatalf("%q", loc)
	}
}
