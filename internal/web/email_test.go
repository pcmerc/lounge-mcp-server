package web

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/mail/mailfake"
)

var linkRe = regexp.MustCompile(`https://lounge\.example\.com/#(verify|invite|reset)=([A-Za-z0-9_-]+)`)

// waitMail waits for the nth message (1-based) and returns its link's token.
func waitMail(t *testing.T, srv *mailfake.Server, n int) (mailfake.Message, string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(srv.Messages()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("only %d emails, wanted %d", len(srv.Messages()), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
	m := srv.Messages()[n-1]
	tok := ""
	if l := linkRe.FindStringSubmatch(m.Body); l != nil {
		tok = l[2]
	}
	return m, tok
}

func TestEmailFlows(t *testing.T) {
	r := newRig(t)
	smtp := mailfake.New(t)
	smtp.RequireLogin("lounge", "pw")
	ann := r.signup(t, "ann") // admin
	cfg := map[string]any{"host": smtp.Host, "port": smtp.Port, "security": "none", "username": "lounge", "password": "pw",
		"from": "lounge@example.com", "from_name": "Lounge", "base_url": "https://lounge.example.com/"}

	// Settings: admin only; the password never comes back; a test message.
	bo := r.signup(t, "bo")
	if _, e := bo.rpc("adminSaveMailSettings", cfg); e == nil {
		t.Fatal("non-admin saved email settings")
	}
	saved := ann.must("adminSaveMailSettings", cfg)["settings"].(map[string]any)
	if saved["password"] != nil || saved["has_password"] != true || saved["base_url"] != "https://lounge.example.com" {
		t.Fatalf("saved %v", saved)
	}
	delete(cfg, "password") // the saved one is kept
	if res := ann.must("adminTestMail", map[string]any{"to": "ann@example.com", "host": cfg["host"], "port": cfg["port"], "security": "none",
		"username": "lounge", "from": "lounge@example.com", "base_url": "https://lounge.example.com"}); res["ok"] != true {
		t.Fatalf("test mail: %v", res)
	}
	waitMail(t, smtp, 1)

	// Your own address: set, confirm with the link.
	if _, e := bo.rpc("setMyEmail", map[string]any{"email": "Bo@Example.com", "password": "not it"}); e == nil || e.Code != codeForbidden {
		t.Fatalf("email changed without the password: %+v", e)
	}
	res := bo.must("setMyEmail", map[string]any{"email": "Bo@Example.com", "password": "correct horse"})
	if res["sent"] != true || res["verified"] != false {
		t.Fatalf("set email: %v", res)
	}
	m, tok := waitMail(t, smtp, 2)
	if m.To != "bo@example.com" || tok == "" || !strings.Contains(m.Body, "username: bo") {
		t.Fatalf("confirmation %+v", m)
	}
	anon := &client{t: t, c: &http.Client{}, ts: r.ts}
	if status, body := anon.post("/ui/auth/verify", map[string]string{"token": tok}); status != 200 {
		t.Fatalf("verify: %d %s", status, body)
	}
	if status, _ := anon.post("/ui/auth/verify", map[string]string{"token": tok}); status == 200 {
		t.Fatal("a link worked twice")
	}
	if bo.must("myEmail", nil)["verified"] != true {
		t.Fatal("not confirmed")
	}
	if _, e := ann.rpc("setMyEmail", map[string]any{"email": "bo@example.com", "password": "correct horse"}); e == nil {
		t.Fatal("two accounts with one address")
	}

	// Forgot password: same answer either way; a link only to a confirmed address.
	before := len(smtp.Messages())
	for _, login := range []string{"nobody", "ann", "BO@example.com"} {
		if status, _ := anon.post("/ui/auth/forgot", map[string]string{"login": login}); status != 200 {
			t.Fatalf("forgot %s: %d", login, status)
		}
	}
	m, tok = waitMail(t, smtp, before+1)
	time.Sleep(50 * time.Millisecond)
	if len(smtp.Messages()) != before+1 || m.To != "bo@example.com" || tok == "" {
		t.Fatalf("reset mails: %d, %+v", len(smtp.Messages())-before, m)
	}
	if status, _ := anon.post("/ui/auth/reset", map[string]string{"token": tok, "password": "short"}); status == 200 {
		t.Fatal("accepted a short password")
	}
	if status, _ := anon.post("/ui/auth/reset", map[string]string{"token": tok, "password": "brand-new-pw"}); status != 200 {
		t.Fatal("reset failed")
	}
	if status, _ := bo.post("/ui/rpc", map[string]any{"id": 1, "method": "bootstrap"}); status != http.StatusUnauthorized {
		t.Fatal("old session survived the reset")
	}
	if _, status := r.login(t, "bo", "brand-new-pw"); status != 200 {
		t.Fatal("new password doesn't work")
	}
	m, _ = waitMail(t, smtp, before+2) // "your password was changed"
	if !strings.Contains(m.Subject, "password was changed") {
		t.Fatalf("notice %q", m.Subject)
	}

	// Invitations work with sign-ups closed, and come with a confirmed address.
	ann.must("adminSaveSettings", map[string]any{"values": map[string]bool{"signup": false}})
	inv := ann.must("adminInvite", map[string]any{"email": "cy@example.com", "display_name": "Cy", "send": true})
	if inv["sent"] != true || !strings.HasPrefix(inv["link"].(string), "https://lounge.example.com/#invite=") {
		t.Fatalf("invite %v", inv)
	}
	m, tok = waitMail(t, smtp, len(smtp.Messages()))
	if m.To != "cy@example.com" || !strings.Contains(m.Subject, "invited you") {
		t.Fatalf("invite mail %+v", m)
	}
	if status, body := anon.post("/ui/auth/invite", map[string]string{"token": tok}); status != 200 || !strings.Contains(string(body), "cy@example.com") {
		t.Fatalf("invite info %d %s", status, body)
	}
	if status, _ := anon.post("/ui/auth/accept", map[string]any{"token": tok, "username": "bo", "password": "password1"}); status == 200 {
		t.Fatal("took a taken username")
	}
	if status, _ := anon.post("/ui/auth/accept", map[string]any{"token": tok, "username": "cy", "password": "password1"}); status != 200 {
		t.Fatal("couldn't accept after fixing the form") // the invitation came back after the failed try
	}
	cy, _ := r.login(t, "cy", "password1")
	if e := cy.must("myEmail", nil); e["email"] != "cy@example.com" || e["verified"] != true {
		t.Fatalf("invited account email %v", e)
	}
	if status, _ := anon.post("/ui/auth/accept", map[string]any{"token": tok, "username": "dee", "password": "password1"}); status == 200 {
		t.Fatal("an invitation worked twice")
	}

	// Requiring a confirmed email: unconfirmed people can only reach their email.
	ann.must("adminSaveSettings", map[string]any{"values": map[string]bool{"signup": true, "verify_email": true}})
	if status, _ := anon.post("/ui/auth/signup", map[string]string{"username": "eve", "password": "password1"}); status != http.StatusBadRequest {
		t.Fatal("signed up without an email while one is required")
	}
	eve := &client{t: t, c: (&http.Client{Jar: newJar()}), ts: r.ts}
	if status, _ := eve.post("/ui/auth/signup", map[string]string{"username": "eve", "password": "password1", "email": "eve@example.com"}); status != 200 {
		t.Fatal("signup with email failed")
	}
	_, tok = waitMail(t, smtp, len(smtp.Messages()))
	if _, e := eve.rpc("bootstrap", nil); e == nil || e.Code != codeVerify {
		t.Fatalf("unconfirmed account used the Lounge: %+v", e)
	}
	if status, _ := eve.get("/ui/events?conversation_id=x"); status != http.StatusForbidden {
		t.Fatalf("events while unconfirmed: %d", status)
	}
	eve.must("myEmail", nil)
	anon.post("/ui/auth/verify", map[string]string{"token": tok})
	eve.must("bootstrap", nil) // confirmed: in
	ann.must("bootstrap", nil) // admins never blocked

	// Admins see addresses; others don't.
	users := ann.must("adminUsers", nil)["users"].([]any)
	found := false
	for _, u := range users {
		um := u.(map[string]any)
		found = found || (um["id"] == "cy" && um["email"] == "cy@example.com" && um["email_verified"] == true)
	}
	if !found {
		t.Fatalf("admin list %v", users)
	}
	for _, u := range eve.must("bootstrap", nil)["users"].(map[string]any)["users"].([]any) {
		if strings.Contains(stringify(u), "@example.com") {
			t.Fatal("an email address leaked into the directory")
		}
	}

	// Moving a confirmed address away tells the old one (audit M5).
	n := len(smtp.Messages())
	bo2, _ := r.login(t, "bo", "brand-new-pw") // Bo reset his password above
	bo2.must("setMyEmail", map[string]any{"email": "bo.new@example.com", "password": "brand-new-pw"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(stringify(smtp.Messages()[n:]), "was changed") {
		time.Sleep(20 * time.Millisecond)
	}
	if got := stringify(smtp.Messages()[n:]); !strings.Contains(got, "bo@example.com") || !strings.Contains(got, "was changed") {
		t.Fatalf("old address not told: %s", got)
	}
}

func newJar() http.CookieJar { j, _ := cookiejar.New(nil); return j }

func stringify(v any) string { b, _ := json.Marshal(v); return string(b) }
