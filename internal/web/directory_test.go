package web

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Pages that are already open hear about new people, bots and settings.
func TestDirectoryUpdates(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // first account: admin
	bo := r.signup(t, "bo")
	room := bo.must("createRoom", map[string]any{"title": "Open", "visibility": "public"})

	v0 := bo.must("bootstrap", nil)["directory_version"].(string)
	if v0 == "" || bo.must("myConversations", nil)["directory_version"] != v0 {
		t.Fatalf("version missing or inconsistent: %q", v0)
	}
	// Ordinary activity doesn't move it.
	bo.must("send", map[string]any{"conversation_id": room["id"], "content": "hello"})
	if v := bo.must("myConversations", nil)["directory_version"]; v != v0 {
		t.Fatalf("a message changed the directory version: %v → %v", v0, v)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", r.ts.URL+"/ui/events?conversation_id="+room["id"].(string), nil)
	resp, err := bo.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	go func() {
		time.Sleep(100 * time.Millisecond)
		ann.must("adminCreateUser", map[string]any{"username": "cy", "display_name": "Cy Park", "password": "temporary1"})
	}()
	sc := bufio.NewScanner(resp.Body)
	var event, got string
	for sc.Scan() && got == "" {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
		}
		if event == "directory" && strings.HasPrefix(line, "data: ") {
			got = line
		}
	}
	if got == "" || strings.Contains(got, "Cy") || strings.Contains(got, "temporary1") {
		t.Fatalf("directory event %q (should carry only a version)", got)
	}
	v1 := bo.must("myConversations", nil)["directory_version"].(string)
	if v1 == v0 || !strings.Contains(got, v1) {
		t.Fatalf("version didn't move: %v → %v (event %s)", v0, v1, got)
	}
	users := bo.must("bootstrap", nil)["users"].(map[string]any)["users"].([]any)
	found := false
	for _, u := range users {
		found = found || u.(map[string]any)["id"] == "cy"
	}
	if !found {
		t.Fatal("new user not in the reloaded directory")
	}
	// Settings and bots count too.
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo"}})
	if v2 := bo.must("myConversations", nil)["directory_version"]; v2 == v1 {
		t.Fatal("a new bot didn't change the version")
	}
}
