package web

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"mcpserver/internal/chat"
)

func TestPublishing(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // admin
	cy := r.signup(t, "cy")
	bo := r.signup(t, "bo")
	room := cy.must("createRoom", map[string]any{"title": "Launch", "visibility": "private"})
	convID := room["id"].(string)
	status, res := cy.addFiles(map[string]string{"conversation_id": convID}, map[string][]byte{"plan.md": []byte("# Launch plan v1")})
	if status != 200 {
		t.Fatalf("upload: %d %v", status, res)
	}
	v1 := res["message"].(map[string]any)["id"].(string)

	// Only someone who can read the conversation can publish it.
	if _, e := bo.rpc("publishArtifact", map[string]any{"conversation_id": convID, "message_id": v1, "visibility": "users"}); e == nil {
		t.Fatal("an outsider published")
	}
	if _, e := cy.rpc("publishArtifact", map[string]any{"conversation_id": convID, "message_id": v1, "visibility": "world"}); e == nil {
		t.Fatal("bad visibility accepted")
	}
	pub := cy.must("publishArtifact", map[string]any{"conversation_id": convID, "message_id": v1, "visibility": "users"})
	id, url := pub["id"].(string), pub["url"].(string)
	if len(id) < 20 || url != "/share/"+id || pub["version"].(float64) != 1 || pub["title"] != "launch" {
		t.Fatalf("published: %v", pub)
	}

	noFollow := func(c *http.Client) *http.Client {
		cc := *c
		cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return &cc
	}
	open := func(c *http.Client) (int, string) {
		resp, err := noFollow(c).Get(r.ts.URL + url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Location")
	}
	jar, _ := cookiejar.New(nil)
	anon := &http.Client{Jar: jar}
	// Signed-in only: strangers are sent to sign in, then come back.
	if code, loc := open(anon); code != http.StatusFound || loc != "/#share="+id {
		t.Fatalf("anonymous, users-only: %d %s", code, loc)
	}
	// Anyone signed in may look, even outside the room; they get a sandboxed preview.
	code, loc := open(bo.c)
	if code != http.StatusFound || !strings.HasPrefix(loc, "/ui/preview/") {
		t.Fatalf("signed in: %d %s", code, loc)
	}
	if _, body := bo.get(loc); !strings.Contains(string(body), "Launch plan v1") {
		t.Fatalf("shared page: %s", body)
	}

	// A new version: publishing again keeps the link; "latest" moves it.
	status, res = cy.addFiles(map[string]string{"conversation_id": convID}, map[string][]byte{"plan.md": []byte("# Launch plan v2")})
	if status != 200 {
		t.Fatalf("upload 2: %d", status)
	}
	if l := cy.must("listPublished", map[string]any{"conversation_id": convID})["published"].([]any); len(l) != 1 ||
		l[0].(map[string]any)["latest_version"].(float64) != 2 || l[0].(map[string]any)["version"].(float64) != 1 {
		t.Fatalf("list: %v", l)
	}
	up := cy.must("updatePublished", map[string]any{"id": id, "latest": true})
	if up["version"].(float64) != 2 {
		t.Fatalf("latest: %v", up)
	}
	again := cy.must("publishArtifact", map[string]any{"conversation_id": convID, "message_id": up["message_id"], "visibility": "public", "title": "Our launch"})
	if again["id"] != id || again["visibility"] != "public" || again["title"] != "Our launch" {
		t.Fatalf("republish made a new link: %v", again)
	}
	// Public: no account needed.
	code, loc = open(anon)
	if code != http.StatusFound || !strings.HasPrefix(loc, "/ui/preview/") {
		t.Fatalf("public: %d %s", code, loc)
	}
	resp, err := anon.Get(r.ts.URL + loc)
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	resp.Body.Close()
	if !strings.Contains(sb.String(), "Launch plan v2") || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("public page: %s", sb.String())
	}

	// Others can't change or take it down; admins can see and do both.
	if _, e := bo.rpc("updatePublished", map[string]any{"id": id, "visibility": "users"}); e == nil {
		t.Fatal("someone else changed it")
	}
	if _, e := bo.rpc("unpublish", map[string]any{"id": id}); e == nil {
		t.Fatal("someone else took it down")
	}
	if _, e := bo.rpc("listPublished", map[string]any{"all": true}); e == nil {
		t.Fatal("non-admin listed everyone's links")
	}
	if all := ann.must("listPublished", map[string]any{"all": true})["published"].([]any); len(all) != 1 || all[0].(map[string]any)["mine"] != false {
		t.Fatalf("admin list: %v", all)
	}

	// Admin turns public links off: this one pauses, new ones are refused.
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeaturePublicLinks: false}); err != nil {
		t.Fatal(err)
	}
	if code, _ := open(anon); code != http.StatusNotFound {
		t.Fatalf("public link while off: %d", code)
	}
	if l := cy.must("listPublished", nil)["published"].([]any); l[0].(map[string]any)["paused"] != true {
		t.Fatalf("not shown as paused: %v", l)
	}
	if _, e := cy.rpc("updatePublished", map[string]any{"id": id, "visibility": "public"}); e == nil {
		t.Fatal("made public while public links are off")
	}
	cy.must("updatePublished", map[string]any{"id": id, "visibility": "users"})
	if code, _ := open(bo.c); code != http.StatusFound {
		t.Fatalf("users link while public is off: %d", code)
	}
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeaturePublicLinks: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}

	// Taken down: gone for everyone. Unknown ids look the same.
	ann.must("unpublish", map[string]any{"id": id})
	if code, _ := open(bo.c); code != http.StatusNotFound {
		t.Fatalf("after unpublish: %d", code)
	}
	if resp, _ := bo.fetch("/share/not-a-real-link"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown link: %d", resp.StatusCode)
	}

	// A link dies with its conversation.
	pub = cy.must("publishArtifact", map[string]any{"conversation_id": convID, "message_id": v1, "visibility": "public"})
	url = pub["url"].(string)
	cy.must("deleteRoom", map[string]any{"conversation_id": convID})
	if code, _ := open(anon); code != http.StatusNotFound {
		t.Fatalf("after the room was deleted: %d", code)
	}
	if l := cy.must("listPublished", nil)["published"].([]any); len(l) != 1 || l[0].(map[string]any)["gone"] != true {
		t.Fatalf("dead link not marked: %v", l)
	}
}
