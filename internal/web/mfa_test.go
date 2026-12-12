package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mail/mailfake"
)

// fresh is a new browser with no session.
func (r *rig) fresh(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, c: &http.Client{Jar: jar}, ts: r.ts}
}

func postJSON(c *client, path string, v any) (int, map[string]any) {
	c.t.Helper()
	status, body := c.post(path, v)
	return status, c.parseJSON(body)
}

func signedIn(c *client) bool {
	resp, err := c.c.Get(c.ts.URL + "/ui/auth/me")
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

var codeRe = regexp.MustCompile(`\b(\d{6})\b`)

func TestTwoStepSignIn(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")

	st := bo.must("mfaStatus", nil)
	if st["available"] != true || st["totp"] != false {
		t.Fatalf("status: %v", st)
	}
	setup := bo.must("mfaBeginTOTP", nil)
	secret := setup["secret"].(string)
	if !strings.HasPrefix(setup["uri"].(string), "otpauth://totp/Lounge:bo?") || len(setup["qr"].([]any)) < 21 {
		t.Fatalf("setup: %v", setup)
	}
	if _, e := bo.rpc("mfaConfirmTOTP", map[string]any{"code": "000000"}); e == nil && chat.TOTPCode(secret, time.Now()) != "000000" {
		t.Fatal("wrong code turned it on")
	}
	done := bo.must("mfaConfirmTOTP", map[string]any{"code": chat.TOTPCode(secret, time.Now())})
	recovery := done["recovery_codes"].([]any)
	if len(recovery) != 10 {
		t.Fatalf("recovery codes: %v", done)
	}
	for _, u := range ann.must("adminUsers", nil)["users"].([]any) {
		u := u.(map[string]any)
		if (u["id"] == "bo") != (u["mfa"] == true) {
			t.Fatalf("admin list two-step flag wrong: %v", u)
		}
	}

	login := func(c *client) map[string]any {
		status, res := postJSON(c, "/ui/auth/login", map[string]string{"username": "bo", "password": "correct horse"})
		if status != 200 || res["mfa_required"] != true || res["ticket"] == "" {
			t.Fatalf("login: %d %v", status, res)
		}
		return res
	}
	verify := func(c *client, ticket, method, code string) (int, map[string]any) {
		return postJSON(c, "/ui/auth/mfa/verify", map[string]string{"ticket": ticket, "method": method, "code": code})
	}

	// The password alone doesn't sign in.
	b2 := r.fresh(t)
	ch := login(b2)
	if signedIn(b2) {
		t.Fatal("signed in without the second step")
	}
	if m := mustJSON(ch["methods"]); m != `["totp","recovery"]` {
		t.Fatalf("methods %s", m)
	}
	ticket := ch["ticket"].(string)
	if status, res := verify(b2, ticket, "totp", "123456"); status != 401 || res["tries_left"] != float64(4) {
		t.Fatalf("wrong code: %d %v", status, res)
	}
	// The setup code is used up (replay); the next one works.
	if status, _ := verify(b2, ticket, "totp", chat.TOTPCode(secret, time.Now())); status != 401 {
		t.Fatal("setup code replayed at sign-in")
	}
	next := chat.TOTPCode(secret, time.Now().Add(30*time.Second))
	if status, res := verify(b2, ticket, "totp", next); status != 200 || res["user"] == nil {
		t.Fatalf("right code: %d %v", status, res)
	}
	if !signedIn(b2) {
		t.Fatal("not signed in after the second step")
	}
	if status, _ := verify(r.fresh(t), ticket, "totp", next); status != 401 {
		t.Fatal("ticket worked twice")
	}

	// A tampered ticket, and a ticket that's had its tries.
	b3 := r.fresh(t)
	ticket = login(b3)["ticket"].(string)
	swap := "x"
	if ticket[10] == 'x' { // (a change, whatever the character was)
		swap = "y"
	}
	if status, res := verify(b3, ticket[:10]+swap+ticket[11:], "totp", "111111"); status != 401 || res["restart"] != true {
		t.Fatalf("tampered ticket: %d %v", status, res)
	}
	for i := 0; i < 5; i++ {
		verify(b3, ticket, "recovery", "nope-nope-nope")
	}
	if status, res := verify(b3, ticket, "recovery", recovery[0].(string)); status != 401 || res["restart"] != true {
		t.Fatalf("ticket after five wrong codes: %d %v", status, res)
	}

	// Recovery codes work once.
	b4 := r.fresh(t)
	if status, _ := verify(b4, login(b4)["ticket"].(string), "recovery", strings.ToUpper(recovery[1].(string))); status != 200 {
		t.Fatal("recovery code refused")
	}
	b5 := r.fresh(t)
	if status, _ := verify(b5, login(b5)["ticket"].(string), "recovery", recovery[1].(string)); status != 401 {
		t.Fatal("recovery code used twice")
	}

	// A password change ends tickets issued before it.
	b6 := r.fresh(t)
	ticket = login(b6)["ticket"].(string)
	ann.must("adminSetPassword", map[string]any{"id": "bo", "password": "correct horse"}) // same words, new hash
	if status, res := verify(b6, ticket, "totp", chat.TOTPCode(secret, time.Now().Add(30*time.Second))); status != 401 || res["restart"] != true {
		t.Fatalf("ticket after password change: %d %v", status, res)
	}

	// A reset link sets the password but doesn't skip the second step.
	raw := "reset-token-for-bo-0123456789abcdef0123"
	if err := r.svc.Store().SaveToken(context.Background(), chat.Token{Hash: hashToken(raw), Kind: tokenReset, UserID: "bo", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatalf("r.svc.Store().SaveToken: %v", err)
	}
	b7 := r.fresh(t)
	if status, res := postJSON(b7, "/ui/auth/reset", map[string]string{"token": raw, "password": "brand new pass"}); status != 200 || res["sign_in"] != true || signedIn(b7) {
		t.Fatalf("reset with two-step on: %d %v signedIn=%v", status, res, signedIn(b7))
	}

	// Switched off by an admin: nobody new sets it up, but bo keeps it.
	ann.must("adminSaveSettings", map[string]any{"values": map[string]bool{chat.FeatureMFA: false}})
	if _, e := ann.rpc("mfaBeginTOTP", nil); e == nil {
		t.Fatal("setup allowed while switched off")
	}
	if status, res := postJSON(r.fresh(t), "/ui/auth/login", map[string]string{"username": "bo", "password": "brand new pass"}); status != 200 || res["mfa_required"] != true {
		t.Fatalf("switching the feature off removed bo's second step: %v", res)
	}
	ann.must("adminSaveSettings", map[string]any{"values": map[string]bool{chat.FeatureMFA: true}})

	// Admins can reset it (lost phone); others can't.
	// (bo's own sessions ended with the password change, so ask as someone else.)
	if _, e := r.signup(t, "di").rpc("adminResetMFA", map[string]any{"id": "bo"}); e == nil {
		t.Fatal("non-admin reset two-step")
	}
	ann.must("adminResetMFA", map[string]any{"id": "bo"})
	if status, res := postJSON(r.fresh(t), "/ui/auth/login", map[string]string{"username": "bo", "password": "brand new pass"}); status != 200 || res["user"] == nil {
		t.Fatalf("login after admin reset: %v", res)
	}
}

func TestTwoStepByEmail(t *testing.T) {
	r := newRig(t)
	smtp := mailfake.New(t)
	ann := r.signup(t, "ann")
	ann.must("adminSaveMailSettings", map[string]any{"host": smtp.Host, "port": smtp.Port, "security": "none",
		"from": "lounge@example.com", "from_name": "Lounge", "base_url": "https://lounge.example.com/"})
	cy := r.signup(t, "cy")
	if _, e := cy.rpc("mfaBeginEmail", nil); e == nil {
		t.Fatal("email codes without a confirmed address")
	}
	if err := r.svc.Store().SetUserEmail(context.Background(), "cy", "cy@example.com", true); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	cy.must("mfaBeginEmail", nil)
	m, _ := waitMail(t, smtp, 1)
	code := codeRe.FindStringSubmatch(m.Body)[1]
	if _, e := cy.rpc("mfaConfirmEmail", map[string]any{"code": "000000"}); e == nil && code != "000000" {
		t.Fatal("wrong email code accepted")
	}
	if res := cy.must("mfaConfirmEmail", map[string]any{"code": code}); res["email"] != true || len(res["recovery_codes"].([]any)) != 10 {
		t.Fatalf("confirm: %v", res)
	}
	waitMail(t, smtp, 2) // the "two-step is on" notice

	c2 := r.fresh(t)
	_, ch := postJSON(c2, "/ui/auth/login", map[string]string{"username": "cy", "password": "correct horse"})
	if ch["mfa_required"] != true || ch["email_hint"] != "c…@example.com" {
		t.Fatalf("challenge: %v", ch)
	}
	if status, _ := postJSON(c2, "/ui/auth/mfa/send", map[string]string{"ticket": ch["ticket"].(string)}); status != 200 {
		t.Fatal("send failed")
	}
	m, _ = waitMail(t, smtp, 3)
	code = codeRe.FindStringSubmatch(m.Body)[1]
	if status, _ := postJSON(c2, "/ui/auth/mfa/verify", map[string]string{"ticket": ch["ticket"].(string), "method": "email", "code": code}); status != 200 || !signedIn(c2) {
		t.Fatal("email code didn't sign in")
	}
	// Used once only.
	c3 := r.fresh(t)
	_, ch = postJSON(c3, "/ui/auth/login", map[string]string{"username": "cy", "password": "correct horse"})
	if status, _ := postJSON(c3, "/ui/auth/mfa/verify", map[string]string{"ticket": ch["ticket"].(string), "method": "email", "code": code}); status != 401 {
		t.Fatal("email code reused")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
