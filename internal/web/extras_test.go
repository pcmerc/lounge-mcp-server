package web

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestExportPinsPolls(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Trip Plans", "visibility": "private", "users": []string{"bo"}})
	id := room["id"].(string)
	sent := bo.must("send", map[string]any{"conversation_id": id, "content": "meet at 9"})
	mid := sent["message"].(map[string]any)["id"].(string)

	// Pins: anyone in the room; outsiders can't.
	if _, e := cy.rpc("pinMessage", map[string]any{"conversation_id": id, "message_id": mid, "on": true}); e == nil {
		t.Fatal("outsider pinned")
	}
	pins := ann.must("pinMessage", map[string]any{"conversation_id": id, "message_id": mid, "on": true})["pins"].([]any)
	if len(pins) != 1 || pins[0].(map[string]any)["excerpt"] != "meet at 9" {
		t.Fatalf("%v", pins)
	}
	bo.must("saveMessage", map[string]any{"conversation_id": id, "message_id": mid, "on": true})
	if s := bo.must("listSaved", nil)["saved"].([]any); len(s) != 1 {
		t.Fatalf("%v", s)
	}
	if _, e := cy.rpc("saveMessage", map[string]any{"conversation_id": id, "message_id": mid, "on": true}); e == nil {
		t.Fatal("outsider saved a message from a private room")
	}

	// Polls: only the starter, room creator or an admin closes.
	poll := bo.must("createPoll", map[string]any{"conversation_id": id, "question": "Train or bus?", "options": []string{"Train", "Bus"}})
	pid := poll["message"].(map[string]any)["id"].(string)
	ann.must("votePoll", map[string]any{"conversation_id": id, "message_id": pid, "options": []string{"o2"}})
	if _, e := cy.rpc("votePoll", map[string]any{"conversation_id": id, "message_id": pid, "options": []string{"o1"}}); e == nil {
		t.Fatal("outsider voted")
	}
	bo.must("closePoll", map[string]any{"conversation_id": id, "message_id": pid, "closed": true})

	// Export: a signed link, only for the person it was made for.
	link := bo.must("exportLink", nil)["url"].(string)
	if status, _ := cy.get(link); status == 200 {
		t.Fatal("someone else used the link")
	}
	if _, e := bo.rpc("exportLink", map[string]any{"user_id": "ann"}); e == nil {
		t.Fatal("non-admin exported someone else")
	}
	status, body := bo.get(link)
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		var b bytes.Buffer
		if _, err := b.ReadFrom(rc); err != nil {
			t.Fatalf("b.ReadFrom: %v", err)
		}
		rc.Close()
		names[f.Name] = b.String()
	}
	var transcript, profile string
	for n, c := range names {
		if strings.HasPrefix(n, "conversations/trip-plans-") && strings.HasSuffix(n, "transcript.md") {
			transcript = c
		}
		if n == "profile.json" {
			profile = c
		}
	}
	if !strings.Contains(transcript, "meet at 9") || !strings.Contains(transcript, "Poll: Train or bus?") || names["saved.json"] == "" {
		t.Fatalf("export: %v\n%s", keys(names), transcript)
	}
	if strings.Contains(strings.ToLower(profile), "hash") || strings.Contains(profile, "password") {
		t.Fatalf("profile leaks: %s", profile)
	}
	// An admin can export someone.
	if status, _ := ann.get(ann.must("exportLink", map[string]any{"user_id": "bo"})["url"].(string)); status != 200 {
		t.Fatalf("admin export: %d", status)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
