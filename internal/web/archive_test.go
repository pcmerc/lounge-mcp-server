package web

import (
	"strings"
	"testing"
)

func TestArchiving(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "echoey", "backend": "echo"}})
	room := ann.must("createRoom", map[string]any{"title": "Project X", "visibility": "public", "users": []string{"bo"}, "bots": []string{"echoey"}})
	id := room["id"].(string)
	archivedFor := func(c *client) map[string]any { return c.must("myConversations", nil)["archived"].(map[string]any) }

	// Archive for me: only bo's list changes.
	bo.must("archive", map[string]any{"conversation_id": id, "archived": true})
	if _, ok := archivedFor(bo)[id]; !ok {
		t.Fatal("not in bo's archive")
	}
	if _, ok := archivedFor(ann)[id]; ok {
		t.Fatal("bo's archive leaked into ann's")
	}
	// Posting brings it back.
	bo.must("send", map[string]any{"conversation_id": id, "content": "back again", "bot": "echoey"})
	if _, ok := archivedFor(bo)[id]; ok {
		t.Fatal("posting should unarchive for the poster")
	}
	if _, e := cy.rpc("archive", map[string]any{"conversation_id": id, "archived": true}); e == nil {
		t.Fatal("non-member archived a room for themselves")
	}

	// Archive for everyone: creator or admin only.
	if _, e := bo.rpc("archive", map[string]any{"conversation_id": id, "archived": true, "everyone": true}); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-creator archived for everyone: %+v", e)
	}
	c := ann.must("archive", map[string]any{"conversation_id": id, "archived": true, "everyone": true})
	if c["archived_at"] == nil || c["archived_by"] != "ann" {
		t.Fatalf("archive: %v", c)
	}
	// Read-only for everyone, but still readable.
	for name, call := range map[string]func() error{
		"send": func() error {
			_, e := bo.rpc("send", map[string]any{"conversation_id": id, "content": "hello?"})
			return asErr(e)
		},
		"botTurn": func() error {
			_, e := ann.rpc("botTurn", map[string]any{"conversation_id": id, "bot": "echoey"})
			return asErr(e)
		},
		"join": func() error { _, e := cy.rpc("join", map[string]any{"conversation_id": id}); return asErr(e) },
		"picture": func() error {
			_, e := bo.rpc("generateImage", map[string]any{"conversation_id": id, "prompt": "x"})
			return asErr(e)
		},
	} {
		if err := call(); err == nil || !strings.Contains(err.Error(), "archived") {
			t.Errorf("%s in an archived room: %v", name, err)
		}
	}
	if code, out := bo.share(id, "photo", map[string][]byte{"p.png": testPNG(t, 4, 4)}); code != 400 || !strings.Contains(out["error"].(string), "archived") {
		t.Errorf("upload into archived room: %d %v", code, out)
	}
	msgs := bo.must("getMessages", map[string]any{"conversation_id": id})["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if !strings.Contains(last["content"].(string), "archived this room") {
		t.Fatalf("no archive notice: %v", last)
	}
	for _, rr := range cy.must("listRooms", nil)["rooms"].([]any) {
		if rr.(map[string]any)["id"] == id {
			t.Fatal("archived room still advertised")
		}
	}
	// Reopen: posting works again.
	ann.must("archive", map[string]any{"conversation_id": id, "archived": false, "everyone": true})
	bo.must("send", map[string]any{"conversation_id": id, "content": "we're back", "reply": false})

	// Direct conversations can only be archived for yourself.
	dm := ann.must("openDirect", map[string]any{"kind": "user", "id": "bo"})["id"].(string)
	if _, e := ann.rpc("archive", map[string]any{"conversation_id": dm, "archived": true, "everyone": true}); e == nil {
		t.Fatal("direct archived for everyone")
	}
	ann.must("archive", map[string]any{"conversation_id": dm, "archived": true})
	if _, ok := archivedFor(ann)[dm]; !ok {
		t.Fatal("direct not archived for ann")
	}
	// Deleting a conversation clears it from archives.
	ann.must("deleteDirect", map[string]any{"conversation_id": dm})
	if _, ok := archivedFor(ann)[dm]; ok {
		t.Fatal("deleted conversation still archived")
	}
}

type rpcErr struct{ msg string }

func (e rpcErr) Error() string { return e.msg }

func asErr(e *struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}) error {
	if e == nil {
		return nil
	}
	return rpcErr{e.Message}
}
