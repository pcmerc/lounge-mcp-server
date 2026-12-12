package web

import "testing"

func TestAutoReplyPermissions(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy") // ann is admin
	bo.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "bobot", "backend": "echo"}})
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo"}})
	room := cy.must("createRoom", map[string]any{"title": "Cy's room", "visibility": "public", "users": []string{"bo"}})
	cy.must("invite", map[string]any{"conversation_id": room["id"], "bot": "bobot"})
	cy.must("invite", map[string]any{"conversation_id": room["id"], "bot": "parrot"})
	id := func(c *client) string { return c.must("bootstrap", nil)["me"].(map[string]any)["id"].(string) }
	boID, cyID := id(bo), id(cy)

	// Your own stand-in: yes. Someone else's: never, not even as an admin.
	bo.must("setAutoReply", map[string]any{"conversation_id": room["id"], "kind": "user", "enabled": true, "backend": "echo", "instructions": "be brief"})
	if _, e := ann.rpc("setAutoReply", map[string]any{"conversation_id": room["id"], "kind": "user", "id": boID, "enabled": false}); e == nil || e.Code != codeForbidden {
		t.Fatalf("admin changed bo's stand-in: %+v", e)
	}
	// Bots in a room: the room's creator, the bot's maker, admins.
	cy.must("setAutoReply", map[string]any{"conversation_id": room["id"], "kind": "bot", "id": "parrot", "enabled": true, "often": "often"})
	bo.must("setAutoReply", map[string]any{"conversation_id": room["id"], "kind": "bot", "id": "bobot", "enabled": true})
	if _, e := bo.rpc("setAutoReply", map[string]any{"conversation_id": room["id"], "kind": "bot", "id": "parrot", "enabled": false}); e == nil {
		t.Fatal("bo changed parrot's auto replies in cy's room")
	}

	// cy sees bo's setting, but not bo's private instructions.
	list := cy.must("autoReplies", map[string]any{"conversation_id": room["id"]})
	for _, it := range list["auto_replies"].([]any) {
		item := it.(map[string]any)
		set := item["setting"].(map[string]any)
		if set["kind"] == "user" && (set["instructions"] != nil || item["can_change"] != false) {
			t.Fatalf("cy sees bo's stand-in: %v", item)
		}
	}
	if list["bots_you_can_set"].(map[string]any)["bobot"] != true || list["you_can_set_yours"] != true {
		t.Fatalf("cy's permissions: %v", list)
	}
	_ = cyID

	// Suggested replies: members only; nothing posted.
	bo.must("send", map[string]any{"conversation_id": room["id"], "content": "@parrot hello"})
	d := bo.must("draftReply", map[string]any{"conversation_id": room["id"], "prompt": "say thanks"})
	if d["text"] == "" || d["backend"] != "echo" {
		t.Fatalf("draft: %v", d)
	}
	priv := ann.must("createRoom", map[string]any{"title": "Private", "visibility": "private", "bots": []string{"parrot"}})
	if _, e := cy.rpc("draftReply", map[string]any{"conversation_id": priv["id"]}); e == nil {
		t.Fatal("outsider got a draft in a private room")
	}
}
