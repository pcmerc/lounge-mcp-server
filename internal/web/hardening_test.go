package web

import (
	"net/url"
	"time"

	"bytes"
	"context"
	"encoding/json"
	"mcpserver/internal/chat"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"mcpserver/internal/tools"
)

func anonClient(t *testing.T, r *rig) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, c: &http.Client{Jar: jar}, ts: r.ts}
}

// The audit's H4: the first account needs the setup token from the log, and
// names given in -admins can't be claimed by signing up.
func TestFirstAccountNeedsSetupToken(t *testing.T) {
	r := newRig(t)
	anon := anonClient(t, r)
	var status int
	var body []byte
	var sess map[string]any
	resp, _ := anon.c.Get(r.ts.URL + "/ui/auth/session")
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		t.Fatalf("json.NewDecoder(resp.Body).Decode: %v", err)
	}
	resp.Body.Close()
	if sess["needs_setup"] != true {
		t.Fatalf("session: %v", sess)
	}
	if status, body = anon.post("/ui/auth/signup", map[string]string{"username": "eve", "password": "password123"}); status != http.StatusForbidden {
		t.Fatalf("first account without the token: %d %s", status, body)
	}
	if status, _ = anon.post("/ui/auth/signup", map[string]string{"username": "eve", "password": "password123", "setup": "guess"}); status != http.StatusForbidden {
		t.Fatalf("wrong token accepted: %d", status)
	}
	token := r.gw.SetupToken()
	ann := anonClient(t, r)
	if status, body = ann.post("/ui/auth/signup", map[string]string{"username": "ann", "password": "password123", "setup": token}); status != 200 || !bytes.Contains(body, []byte(`"is_admin":true`)) {
		t.Fatalf("first account: %d %s", status, body)
	}
	if r.gw.SetupToken() != "" {
		t.Fatal("setup token not used up")
	}
	// Second account: an ordinary one, token or not.
	bo := anonClient(t, r)
	if status, body = bo.post("/ui/auth/signup", map[string]string{"username": "bo", "password": "password123", "setup": token}); status != 200 || bytes.Contains(body, []byte(`"is_admin":true`)) {
		t.Fatalf("second account: %d %s", status, body)
	}
	// A name from -admins can't be taken by signing up.
	r.gw.admins["root"] = true
	if status, _ = anonClient(t, r).post("/ui/auth/signup", map[string]string{"username": "root", "password": "password123"}); status != http.StatusForbidden {
		t.Fatalf("reserved admin name claimed: %d", status)
	}
}

// The audit's H3 and H2 at the browser API.
func TestRestrictedBotsAndRecall(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")
	reg := r.cfg.Tools
	if err := reg.Register(&tools.FuncTool{ToolName: "restart_service", Fn: func(context.Context, []string) (string, error) { return "done", nil }}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "ops", "backend": "echo", "tools": []string{"restart_service"}}})
	if _, e := bo.rpc("openDirect", map[string]any{"kind": "bot", "id": "ops"}); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin opened a restricted bot: %+v", e)
	}
	if _, e := bo.rpc("createRoom", map[string]any{"title": "x", "bots": []string{"ops"}}); e == nil {
		t.Fatal("non-admin put a restricted bot in a room")
	}
	room := bo.must("createRoom", map[string]any{"title": "Mine"})
	if _, e := bo.rpc("invite", map[string]any{"conversation_id": room["id"], "bot": "ops"}); e == nil {
		t.Fatal("non-admin invited a restricted bot")
	}
	ann.must("openDirect", map[string]any{"kind": "bot", "id": "ops"})
	// Person-wide recall is admin-only to set.
	if _, e := bo.rpc("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "nosy", "backend": "echo", "recall": 5, "recall_scope": "user"}}); e == nil {
		t.Fatal("non-admin set person-wide recall")
	}
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "helper", "backend": "echo", "recall": 5, "recall_scope": "user"}})
}

func postFrom(h http.Handler, ip, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.RemoteAddr = ip + ":40000"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Lounge", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// The audit's M4: lockouts don't spill over to other addresses, and each
// address has a cap on sign-in attempts.
func TestSignInLimits(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	h := r.gw.Handler()
	for i := 0; i < 10; i++ {
		postFrom(h, "203.0.113.9", "/ui/auth/login", `{"username":"ann","password":"wrong-guess"}`)
	}
	if w := postFrom(h, "203.0.113.9", "/ui/auth/login", `{"username":"ann","password":"correct horse"}`); w.Code != http.StatusTooManyRequests {
		t.Fatalf("attacker's address not locked: %d", w.Code)
	}
	if w := postFrom(h, "198.51.100.7", "/ui/auth/login", `{"username":"ann","password":"correct horse"}`); w.Code != 200 {
		t.Fatalf("Ann locked out by someone else's guesses: %d %s", w.Code, w.Body)
	}
	// Per-address cap on all auth requests (60 per 10 minutes).
	var last int
	for i := 0; i < 70; i++ {
		last = postFrom(h, "192.0.2.50", "/ui/auth/forgot", `{"login":"x"}`).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("no per-address cap: %d", last)
	}
}

func TestTrustedProxies(t *testing.T) {
	r := newRig(t)
	cfg := r.cfg
	cfg.TrustedProxies = []string{"10.0.0.0/8", "127.0.0.1"}
	gw, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.2:5555"
	req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.0.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	if ip := gw.clientIP(req); ip != "203.0.113.5" || !gw.requestIsHTTPS(req) {
		t.Fatalf("behind a trusted proxy: %s https=%v", ip, gw.requestIsHTTPS(req))
	}
	req.RemoteAddr = "203.0.113.66:5555" // not a proxy: its headers are ignored
	if ip := gw.clientIP(req); ip != "203.0.113.66" || gw.requestIsHTTPS(req) {
		t.Fatalf("spoofed headers believed: %s", ip)
	}
	if _, err := parseProxies([]string{"not-an-ip"}); err == nil {
		t.Fatal("bad proxy accepted")
	}
}

// The audit's M6: a daily upload allowance per person (admins exempt).
func TestDailyUploadAllowance(t *testing.T) {
	old := dailyUploadBytes
	dailyUploadBytes = 3000
	defer func() { dailyUploadBytes = old }()
	r := newRig(t)
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")
	room := bo.must("createRoom", map[string]any{"title": "Uploads"})
	big := bytes.Repeat([]byte("a"), 2000)
	if status, res := bo.addFiles(map[string]string{"conversation_id": room["id"].(string)}, map[string][]byte{"a.txt": big}); status != 200 {
		t.Fatalf("first upload: %d %v", status, res)
	}
	if status, _ := bo.addFiles(map[string]string{"conversation_id": room["id"].(string)}, map[string][]byte{"b.txt": big}); status != http.StatusTooManyRequests {
		t.Fatalf("over the allowance: %d", status)
	}
	annRoom := ann.must("createRoom", map[string]any{"title": "Admin uploads"})
	for _, name := range []string{"a.txt", "b.txt"} {
		if status, _ := ann.addFiles(map[string]string{"conversation_id": annRoom["id"].(string)}, map[string][]byte{name: big}); status != 200 {
			t.Fatal("admin limited")
		}
	}
}

// The audit's L1: "sign out everywhere else" ends other sessions only.
func TestSignOutOtherDevices(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	phone, _ := r.login(t, "ann", "correct horse")
	laptop, _ := r.login(t, "ann", "correct horse")
	if status, _ := laptop.post("/ui/auth/logout-others", nil); status != 200 {
		t.Fatalf("logout-others: %d", status)
	}
	if status, _ := phone.post("/ui/rpc", map[string]any{"id": 1, "method": "bootstrap"}); status != http.StatusUnauthorized {
		t.Fatalf("the other device is still signed in: %d", status)
	}
	laptop.must("bootstrap", nil)
	// An admin can do it for someone else.
	r.signup(t, "bo")
	bo, _ := r.login(t, "bo", "correct horse")
	laptop.must("adminEndSessions", map[string]any{"id": "bo"})
	if status, _ := bo.post("/ui/rpc", map[string]any{"id": 1, "method": "bootstrap"}); status != http.StatusUnauthorized {
		t.Fatalf("Bo still signed in after an admin signed him out: %d", status)
	}
}

// The audit's L2: sensitive admin actions need the password typed recently.
func TestSensitiveActionsAskForThePassword(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	r.signup(t, "bo")
	// Ann's browser from yesterday: signed in, password not typed lately.
	stale := anonClient(t, r)
	w := httptest.NewRecorder()
	epoch, _ := r.gw.chat.EnsureSessionEpoch(context.Background(), "ann")
	sid, _ := r.gw.chat.AddDevice(context.Background(), "ann", chat.Device{Pass: passMark(mustUser(t, r, "ann").PasswordHash)})
	r.gw.sess.issue(w, httptest.NewRequest("GET", "/", nil), "ann", mustUser(t, r, "ann").PasswordHash, epoch, time.Now().Add(-2*time.Hour), sid)
	u, _ := url.Parse(r.ts.URL)
	stale.c.Jar.SetCookies(u, w.Result().Cookies())
	stale.must("bootstrap", nil) // ordinary use is fine
	if _, e := stale.rpc("adminSetAdmin", map[string]any{"id": "bo", "admin": true}); e == nil || e.Code != codeReauth {
		t.Fatalf("made an admin without the password: %+v", e)
	}
	if status, _ := stale.post("/ui/auth/confirm", map[string]string{"password": "wrong"}); status != http.StatusForbidden {
		t.Fatalf("wrong password confirmed: %d", status)
	}
	if status, _ := stale.post("/ui/auth/confirm", map[string]string{"password": "correct horse"}); status != 200 {
		t.Fatalf("confirm: %d", status)
	}
	stale.must("adminSetAdmin", map[string]any{"id": "bo", "admin": true})
}

func mustUser(t *testing.T, r *rig, id string) chat.User {
	u, err := r.svc.Store().GetUser(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// The audit's L3: typing someone's address first doesn't block them.
func TestUnconfirmedEmailsCantBeSquatted(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	cy := r.signup(t, "cy")
	cy.must("setMyEmail", map[string]any{"email": "eve@example.com", "password": "correct horse"}) // not Cy's, never confirmed
	eve := anonClient(t, r)
	if status, body := eve.post("/ui/auth/signup", map[string]string{"username": "eve", "password": "password123", "email": "eve@example.com"}); status != 200 {
		t.Fatalf("Eve blocked by an unconfirmed claim: %d %s", status, body)
	}
	if mustUser(t, r, "eve").Email != "eve@example.com" || mustUser(t, r, "cy").Email != "" {
		t.Fatal("the address didn't move to Eve")
	}
	// A confirmed address stays put.
	if err := r.svc.Store().SetUserEmail(context.Background(), "eve", "eve@example.com", true); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	if _, e := cy.rpc("setMyEmail", map[string]any{"email": "eve@example.com", "password": "correct horse"}); e == nil {
		t.Fatal("took a confirmed address")
	}
}

// The audit's L5: a bot's settings are for its owner and admins.
func TestBotInternalsArePrivate(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "sage", "backend": "echo", "bio": "Wise", "system_prompt": "SECRET-INSTRUCTIONS"}})
	if got := stringify(bo.must("listBots", nil)); strings.Contains(got, "SECRET-INSTRUCTIONS") || !strings.Contains(got, "Wise") {
		t.Fatalf("Bo sees: %s", got)
	}
	if got := stringify(bo.must("bootstrap", nil)["bots"]); strings.Contains(got, "SECRET-INSTRUCTIONS") {
		t.Fatal("system prompt in Bo's bootstrap")
	}
	if got := stringify(ann.must("listBots", nil)); !strings.Contains(got, "SECRET-INSTRUCTIONS") {
		t.Fatal("the admin can't see the bot's settings")
	}
	if got := stringify(bo.must("listUsers", nil)); strings.Contains(got, `"is_admin":true`) {
		t.Fatalf("admins revealed: %s", got)
	}
}
