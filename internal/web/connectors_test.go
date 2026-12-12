package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mcpserver/internal/chat"
	"mcpserver/internal/connectors"
)

func TestConnectors(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	var gotVerifier string
	fake := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/token":
			if err := q.ParseForm(); err != nil {
				t.Errorf("q.ParseForm: %v", err)
			}
			gotVerifier = q.Form.Get("code_verifier")
			if q.Form.Get("code") != "good-code" || q.Form.Get("client_secret") != "shh" {
				w.WriteHeader(400)
				if err := json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"}); err != nil {
					t.Errorf("json.NewEncoder(w).Encode: %v", err)
				}
				return
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "token_type": "bearer"}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		case "/user":
			if err := json.NewEncoder(w).Encode(map[string]string{"login": "bo-gh"}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()
	old := *connectors.Providers["github"]
	connectors.Providers["github"].AuthURL, connectors.Providers["github"].TokenURL, connectors.Providers["github"].APIBase = fake.URL+"/authorize", fake.URL+"/token", fake.URL
	defer func() { *connectors.Providers["github"] = old }()
	defer chat.TestConnectorHTTP(func() *http.Client { return fake.Client() })()

	if _, e := bo.rpc("adminSaveConnectors", map[string]any{"config": map[string]any{}}); e == nil {
		t.Fatal("a person set up connectors")
	}
	cfg := map[string]any{"config": map[string]any{"base_url": "https://lounge.test", "apps": map[string]any{"github": map[string]any{"enabled": true, "client_id": "cid", "client_secret": "shh"}}}}
	out := ann.must("adminSaveConnectors", cfg)
	if strings.Contains(stringify(out), "shh") {
		t.Fatal("the secret came back")
	}
	// Saved again without the secret: kept.
	cfg["config"].(map[string]any)["apps"].(map[string]any)["github"].(map[string]any)["client_secret"] = ""
	ann.must("adminSaveConnectors", cfg)
	if a, ok := r.svc.ConnectorOn("github"); !ok || a.ClientSecret != "shh" {
		t.Fatal("the secret was lost")
	}

	noFollow := *bo.c
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, _ := noFollow.Get(r.ts.URL + "/ui/connectors/start?app=github")
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if !strings.HasPrefix(loc.String(), fake.URL+"/authorize?") || loc.Query().Get("redirect_uri") != "https://lounge.test/ui/connectors/callback" || loc.Query().Get("code_challenge") == "" {
		t.Fatalf("%v", loc)
	}
	state := loc.Query().Get("state")
	// Someone else finishing bo's sign-in (their own session) is refused.
	other := *ann.c
	other.CheckRedirect = noFollow.CheckRedirect
	resp, _ = other.Get(r.ts.URL + "/ui/connectors/callback?code=good-code&state=" + state)
	resp.Body.Close()
	if resp.Header.Get("Location") != "/#connect-error=expired" {
		t.Fatalf("%q", resp.Header.Get("Location"))
	}
	// A forged state: refused.
	resp, _ = noFollow.Get(r.ts.URL + "/ui/connectors/callback?code=good-code&state=x" + state)
	resp.Body.Close()
	if resp.Header.Get("Location") != "/#connect-error=expired" {
		t.Fatalf("%q", resp.Header.Get("Location"))
	}
	// The real thing (the cookie was used up: start again).
	resp, _ = noFollow.Get(r.ts.URL + "/ui/connectors/start?app=github")
	resp.Body.Close()
	loc, _ = url.Parse(resp.Header.Get("Location"))
	resp, _ = noFollow.Get(r.ts.URL + "/ui/connectors/callback?code=good-code&state=" + loc.Query().Get("state"))
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Location"), "/#connected=") || gotVerifier == "" {
		t.Fatalf("%q %q", resp.Header.Get("Location"), gotVerifier)
	}
	mine := bo.must("myConnections", nil)["connections"].([]any)
	if len(mine) != 1 || mine[0].(map[string]any)["account"] != "bo-gh" {
		t.Fatalf("%v", mine)
	}
	id := mine[0].(map[string]any)["id"].(string)
	if len(ann.must("myConnections", nil)["connections"].([]any)) != 0 {
		t.Fatal("ann sees bo's connection")
	}
	if _, e := ann.rpc("deleteConnection", map[string]any{"id": id}); e == nil {
		t.Fatal("ann deleted bo's connection")
	}
	// The token is stored sealed or at least never in the connection.
	if strings.Contains(stringify(mine), "tok") {
		t.Fatal("the token is in what the page gets")
	}

	// Which bots may read it: bo picks one; it reads only in bo's direct chat with it.
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "helper", "backend": "echo"}})
	bo.must("setConnectionBots", map[string]any{"id": id, "bots": []string{"helper"}})
	b, _ := r.svc.Store().GetBot(t.Context(), "helper")
	dm := &chat.Conversation{Kind: chat.ConvDirect, Participants: []chat.Participant{{Kind: chat.KindUser, ID: "bo"}, {Kind: chat.KindBot, ID: "helper"}}}
	room := &chat.Conversation{Kind: chat.ConvRoom, Participants: []chat.Participant{{Kind: chat.KindUser, ID: "bo"}, {Kind: chat.KindUser, ID: "ann"}, {Kind: chat.KindBot, ID: "helper"}}}
	annDM := &chat.Conversation{Kind: chat.ConvDirect, Participants: []chat.Participant{{Kind: chat.KindUser, ID: "ann"}, {Kind: chat.KindBot, ID: "helper"}}}
	if n := len(r.svc.AppsForTest(b, dm)); n != 1 {
		t.Fatalf("bo's direct chat: %d", n)
	}
	if n := len(r.svc.AppsForTest(b, room)) + len(r.svc.AppsForTest(b, annDM)); n != 0 {
		t.Fatal("bo's account reached a room or someone else's chat")
	}
	bo.must("deleteConnection", map[string]any{"id": id})
	if len(r.svc.AppsForTest(b, dm)) != 0 {
		t.Fatal("still connected")
	}
}
