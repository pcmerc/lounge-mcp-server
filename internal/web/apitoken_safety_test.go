package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mail/mailfake"
)

// staleClient is a browser signed in as user hours ago: the session works,
// but the password wasn't typed lately (like a stolen cookie).
func staleClient(t *testing.T, r *rig, user string) *client {
	t.Helper()
	c := anonClient(t, r)
	w := httptest.NewRecorder()
	ctx := context.Background()
	epoch, _ := r.gw.chat.EnsureSessionEpoch(ctx, user)
	u := mustUser(t, r, user)
	sid, _ := r.gw.chat.AddDevice(ctx, user, chat.Device{Pass: passMark(u.PasswordHash)})
	r.gw.sess.issue(w, httptest.NewRequest("GET", "/", nil), user, u.PasswordHash, epoch, time.Now().Add(-2*time.Hour), sid)
	base, _ := url.Parse(r.ts.URL)
	c.c.Jar.SetCookies(base, w.Result().Cookies())
	c.must("bootstrap", nil)
	return c
}

// tokenWorks: whether an API token is still accepted.
func tokenWorks(t *testing.T, r *rig, tok string) bool {
	t.Helper()
	code, _ := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"})
	return code == 200
}

func revokedCount(t *testing.T, body []byte) float64 {
	t.Helper()
	var out struct {
		Revoked float64 `json:"tokens_revoked"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("json.Unmarshal(%s): %v", body, err)
	}
	return out.Revoked
}

// The audit's M2: a token outlasts the session that makes it, so making one
// needs the password typed lately, and a new password or signing out
// everywhere revokes the person's tokens (not their agents').
func TestAPITokensNeedThePasswordAndEndWithIt(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // the admin
	bo := r.signup(t, "bo")
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	ann.must("adminCreateAgent", map[string]any{"id": "hermes", "display_name": "Hermes"})

	// A session alone can't make a token: not for yourself, not for an agent.
	stale := staleClient(t, r, "ann")
	for method, params := range map[string]map[string]any{
		"createApiToken":        {"name": "backdoor", "scopes": []string{"read", "admin"}},
		"adminCreateAgentToken": {"user": "hermes", "name": "backdoor", "scopes": []string{"read"}},
		"agentNewToken":         {"user": "hermes", "name": "backdoor", "scopes": []string{"read"}},
	} {
		if _, e := stale.rpc(method, params); e == nil || e.Code != codeReauth {
			t.Fatalf("%s without the password: %+v", method, e)
		}
	}
	if n := len(r.svc.AllAPITokens()); n != 0 {
		t.Fatalf("%d tokens made", n)
	}
	if status, _ := stale.post("/ui/auth/confirm", map[string]string{"password": "correct horse"}); status != 200 {
		t.Fatalf("confirm: %d", status)
	}
	annTok := makeAPIToken(t, stale, "read")
	agentTok := stale.must("adminCreateAgentToken", map[string]any{"user": "hermes", "name": "server", "scopes": []string{"read"}})["secret"].(string)
	if !tokenWorks(t, r, annTok) || !tokenWorks(t, r, agentTok) {
		t.Fatal("new tokens don't work")
	}

	// Signing out everywhere revokes Ann's own token; Hermes's stays.
	status, body := ann.post("/ui/auth/logout-others", nil)
	if status != 200 || revokedCount(t, body) != 1 {
		t.Fatalf("sign out everywhere: %d %s", status, body)
	}
	if tokenWorks(t, r, annTok) {
		t.Fatal("Ann's token works after signing out everywhere")
	}
	if !tokenWorks(t, r, agentTok) {
		t.Fatal("signing out everywhere revoked an agent's token")
	}

	// A new password: changed, set by an admin, or from a reset link.
	tok := makeAPIToken(t, bo, "read")
	status, body = bo.post("/ui/auth/password", map[string]string{"current": "correct horse", "new": "battery staple"})
	if status != 200 || revokedCount(t, body) != 1 || tokenWorks(t, r, tok) {
		t.Fatalf("password change: %d %s", status, body)
	}
	tok = makeAPIToken(t, bo, "read") // (the change gave Bo a fresh sign-in)
	if res := ann.must("adminSetPassword", map[string]any{"id": "bo", "password": "correct horse"}); res["tokens_revoked"] != float64(1) || tokenWorks(t, r, tok) {
		t.Fatalf("admin set password: %v", res)
	}
	bo, _ = r.login(t, "bo", "correct horse")
	tok = makeAPIToken(t, bo, "read")
	raw := "reset-token-for-bo-0123456789abcdef0123"
	if err := r.svc.Store().SaveToken(context.Background(), chat.Token{Hash: hashToken(raw), Kind: tokenReset, UserID: "bo", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatalf("SaveToken: %v", err)
	}
	if status, body := anonClient(t, r).post("/ui/auth/reset", map[string]string{"token": raw, "password": "brand new pass"}); status != 200 || tokenWorks(t, r, tok) {
		t.Fatalf("reset link: %d %s, token works: %v", status, body, tokenWorks(t, r, tok))
	}

	// An admin signing someone out.
	bo, _ = r.login(t, "bo", "brand new pass")
	tok = makeAPIToken(t, bo, "read")
	if res := ann.must("adminEndSessions", map[string]any{"id": "bo"}); res["tokens_revoked"] != float64(1) || tokenWorks(t, r, tok) {
		t.Fatalf("admin sign-out: %v", res)
	}
	if !tokenWorks(t, r, agentTok) {
		t.Fatal("the agent's token went too")
	}
}

// Making a token is a change to how someone gets in: they're told by email.
func TestMakingATokenSendsASecurityEmail(t *testing.T) {
	r := newRig(t)
	smtp := mailfake.New(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	ann.must("adminSaveMailSettings", map[string]any{"host": smtp.Host, "port": smtp.Port, "security": "none",
		"from": "lounge@example.com", "from_name": "Lounge", "base_url": "https://lounge.example.com/"})
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	if e := r.gw.setEmail(context.Background(), "bo", "bo@example.com", true); e != nil {
		t.Fatalf("setEmail: %v", e)
	}
	bo.must("createApiToken", map[string]any{"name": "Hermes on my laptop", "scopes": []string{"read", "post"}, "days": 30})
	m, _ := waitMail(t, smtp, 1)
	if m.To != "bo@example.com" || m.Subject != "A Lounge API token was made" ||
		!strings.Contains(m.Body, `"Hermes on my laptop"`) || !strings.Contains(m.Body, "read, post") || !strings.Contains(m.Body, "It expires on") {
		t.Fatalf("mail: %+v", m)
	}
}
