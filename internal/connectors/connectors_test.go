package connectors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeApp serves a little of each app's API.
func fakeApp(t *testing.T) *httptest.Server {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		if r.Method != "GET" && r.URL.Path != "/search/query" {
			t.Errorf("a %s request: the connectors only read", r.Method)
		}
		j := func(v any) {
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		}
		switch {
		case r.URL.Path == "/search/issues":
			j(map[string]any{"items": []any{map[string]any{"number": 7, "title": "Login breaks", "html_url": "https://github.com/acme/web/issues/7", "repository_url": "https://" + r.Host + "/repos/acme/web"}}})
		case r.URL.Path == "/search/code":
			j(map[string]any{"items": []any{map[string]any{"path": "docs/setup.md", "repository": map[string]any{"full_name": "acme/web"}}}})
		case r.URL.Path == "/repos/acme/web/issues/7":
			j(map[string]any{"title": "Login breaks", "body": "Steps: sign in twice.", "state": "open", "user": map[string]any{"login": "bo"}})
		case r.URL.Path == "/repos/acme/web/issues/7/comments":
			j([]any{map[string]any{"user": map[string]any{"login": "cy"}, "body": "Seen it too."}})
		case r.URL.Path == "/repos/acme/web/contents/docs/setup.md":
			if _, err := w.Write([]byte("# Setup\nRun make.")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		case r.URL.Path == "/drive/v3/files/abcdefgh12" && r.URL.Query().Get("fields") != "":
			j(map[string]any{"id": "abcdefgh12", "name": "Plan", "mimeType": "application/vnd.google-apps.document", "webViewLink": "https://docs.google.com/x"})
		case r.URL.Path == "/drive/v3/files/abcdefgh12/export":
			if r.URL.Query().Get("mimeType") != "text/plain" {
				t.Errorf("export as %s", r.URL.Query().Get("mimeType"))
			}
			if _, err := w.Write([]byte("The plan: ship it.")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		default:
			t.Logf("unexpected %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGitHubAndDrive(t *testing.T) {
	srv := fakeApp(t)
	ctx := context.Background()
	gh := *Providers["github"]
	gh.APIBase = srv.URL
	c := &Client{P: &gh, T: Token{Access: "tok"}, HTTP: srv.Client()}
	items, err := c.Search(ctx, "login")
	if err != nil || len(items) != 2 || items[0].ID != "issue:acme/web#7" || items[1].ID != "file:acme/web:docs/setup.md" {
		t.Fatalf("%v %+v", err, items)
	}
	d, err := c.Read(ctx, "issue:acme/web#7")
	if err != nil || !strings.Contains(d.Text, "sign in twice") || !strings.Contains(d.Text, "Seen it too") {
		t.Fatalf("%v %q", err, d.Text)
	}
	if d, err = c.Read(ctx, "file:acme/web:docs/setup.md"); err != nil || !strings.Contains(d.Text, "Run make") {
		t.Fatalf("%v %q", err, d.Text)
	}
	// Ids that would steer the request elsewhere are refused before any request.
	for _, bad := range []string{"file:acme/web:../../../user", "file:acme/web:/etc/passwd", "issue:../x#1", "issue:acme/web#1/../../x", "file:acme/web:a\\b", "file:acme/..:x", "https://evil.example/x"} {
		if _, err := c.Read(ctx, bad); err == nil || err != errBadID {
			t.Errorf("%q: %v", bad, err)
		}
	}
	gd := *Providers["google"]
	gd.APIBase = srv.URL
	c = &Client{P: &gd, T: Token{Access: "tok"}, HTTP: srv.Client()}
	if d, err := c.Read(ctx, "abcdefgh12"); err != nil || d.Text != "The plan: ship it." {
		t.Fatalf("%v %+v", err, d)
	}
	if _, err := c.Read(ctx, "abc/../../x"); err != errBadID {
		t.Fatal(err)
	}
	// A token the app no longer takes.
	c.T.Access = "old"
	if _, err := c.Read(ctx, "abcdefgh12"); err != ErrNotConnected {
		t.Fatal(err)
	}
}

func TestQuoting(t *testing.T) {
	if got := cqlString(`a" OR 1=1 \`); got != `"a\" OR 1=1 \\"` {
		t.Fatal(got)
	}
	if adfText(json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello"},{"type":"text","text":" there"}]}]}`)) != "Hello there" {
		t.Fatal("adf")
	}
	if CheckConfig("gitlab", Config{Enabled: true, ClientID: "x", ClientSecret: "y", BaseURL: "http://gitlab.lan"}) == nil {
		t.Fatal("http GitLab accepted")
	}
	p := Providers["microsoft"]
	if u := p.AuthCodeURL(Config{ClientID: "id", Tenant: "contoso.com"}, "https://l/cb", NewStart()); !strings.HasPrefix(u, "https://login.microsoftonline.com/contoso.com/") || !strings.Contains(u, "code_challenge=") {
		t.Fatal(u)
	}
}
