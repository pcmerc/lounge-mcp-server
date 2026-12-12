package web

import (
	"strings"
	"testing"
)

func botNames(c *client) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, b := range c.must("listBots", nil)["bots"].([]any) {
		m := b.(map[string]any)
		out[m["name"].(string)] = m
	}
	return out
}

func convIDs(c *client) map[string]bool {
	out := map[string]bool{}
	for _, cv := range c.must("myConversations", nil)["conversations"].([]any) {
		out[cv.(map[string]any)["id"].(string)] = true
	}
	return out
}

func TestBotAccess(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")
	cy := r.signup(t, "cy")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "open", "backend": "echo"}})
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "secret", "backend": "echo",
		"access": map[string]any{"restricted": true, "users": []string{"BO"}}}})

	// Only people it's shared with see it or can talk to it.
	if b := botNames(cy); b["open"] == nil || b["secret"] != nil {
		t.Fatalf("cy sees %v", b)
	}
	if b := botNames(bo); b["secret"] == nil || b["secret"]["locked"] != nil || b["secret"]["access"] != nil {
		t.Fatalf("bo sees %v", b["secret"])
	}
	if _, e := cy.rpc("openDirect", map[string]any{"kind": "bot", "id": "secret"}); e == nil || !strings.Contains(e.Message, "isn't shared") {
		t.Fatalf("cy opened a chat with secret: %v", e)
	}
	dm := bo.must("openDirect", map[string]any{"kind": "bot", "id": "secret"})["id"].(string)

	// Groups.
	if _, e := bo.rpc("adminSaveGroup", map[string]any{"name": "Family", "members": []string{"cy"}}); e == nil {
		t.Fatal("non-admin made a group")
	}
	fam := ann.must("adminSaveGroup", map[string]any{"name": "Family & Friends", "members": []string{"cy"}})
	if fam["id"] != "family-friends" {
		t.Fatalf("group: %v", fam)
	}
	if _, e := ann.rpc("adminSaveGroup", map[string]any{"name": "family & friends"}); e == nil {
		t.Fatal("duplicate group name")
	}
	if _, e := ann.rpc("adminSaveGroup", map[string]any{"name": "Ghosts", "members": []string{"nobody"}}); e == nil {
		t.Fatal("unknown member accepted")
	}
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "fam", "backend": "echo",
		"access": map[string]any{"restricted": true, "groups": []string{"family-friends"}}}})
	if botNames(cy)["fam"] == nil || botNames(bo)["fam"] != nil {
		t.Fatal("group sharing wrong")
	}
	gs := ann.must("adminGroups", nil)["groups"].([]any)
	if len(gs) != 1 || mustJSON(gs[0].(map[string]any)["bots"]) != `["fam"]` {
		t.Fatalf("groups: %v", gs)
	}

	// In a room, cy sees secret's name but can't call on it or bring it elsewhere.
	room := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "public", "users": []string{"bo", "cy"}, "bots": []string{"secret", "open"}})
	if b := botNames(cy)["secret"]; b == nil || b["locked"] != true || b["system_prompt"] != nil {
		t.Fatalf("cy's view of secret in a shared room: %v", b)
	}
	res := cy.must("send", map[string]any{"conversation_id": room["id"], "content": "@secret @open hello"})
	if note, _ := res["note"].(string); !strings.Contains(note, "Secret only replies to people it's shared with") && !strings.Contains(note, "secret only replies") {
		t.Fatalf("send result: %v", res)
	}
	if _, e := cy.rpc("send", map[string]any{"conversation_id": room["id"], "content": "hi", "bot": "secret"}); e == nil {
		t.Fatal("cy picked secret to reply")
	}
	if _, e := cy.rpc("botTurn", map[string]any{"conversation_id": room["id"], "bot": "secret"}); e == nil {
		t.Fatal("cy made secret speak")
	}
	mine := cy.must("createRoom", map[string]any{"title": "Mine", "visibility": "private"})
	if _, e := cy.rpc("invite", map[string]any{"conversation_id": mine["id"], "bot": "secret"}); e == nil {
		t.Fatal("cy added secret to a room")
	}
	if _, e := cy.rpc("setAutoReply", map[string]any{"conversation_id": room["id"], "kind": "bot", "id": "secret", "enabled": true}); e == nil {
		t.Fatal("cy set secret's auto replies")
	}
	bo.must("send", map[string]any{"conversation_id": room["id"], "content": "@secret hello", "reply": false})

	// People's own bots: everyone, nobody else, or named people; not groups.
	bo.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "bobot", "backend": "echo", "access": map[string]any{"restricted": true}}})
	if botNames(cy)["bobot"] != nil || botNames(bo)["bobot"] == nil || botNames(ann)["bobot"] == nil {
		t.Fatal("private bot visibility")
	}
	if _, e := bo.rpc("saveBot", map[string]any{"bot": map[string]any{"name": "bobot", "backend": "echo",
		"access": map[string]any{"restricted": true, "groups": []string{"family-friends"}}}}); e == nil {
		t.Fatal("non-admin shared with a group")
	}
	if _, e := bo.rpc("saveBot", map[string]any{"bot": map[string]any{"name": "bobot", "backend": "echo",
		"access": map[string]any{"restricted": true, "users": []string{"ghost"}}}}); e == nil {
		t.Fatal("shared with someone who doesn't exist")
	}
	bo.must("saveBot", map[string]any{"bot": map[string]any{"name": "bobot", "backend": "echo", "access": map[string]any{"restricted": true, "users": []string{"cy"}}}})
	if botNames(cy)["bobot"] == nil {
		t.Fatal("sharing with cy didn't work")
	}

	// Taking bo off the list: the direct chat drops out and can't be used.
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "secret", "backend": "echo", "access": map[string]any{"restricted": true}}})
	if convIDs(bo)[dm] {
		t.Fatal("direct chat with an unshared bot still listed")
	}
	if _, e := bo.rpc("send", map[string]any{"conversation_id": dm, "content": "still there?"}); e == nil {
		t.Fatal("sent to an unshared bot")
	}
	// And back to everyone.
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "secret", "backend": "echo", "access": map[string]any{"restricted": false, "users": []string{"x"}}}})
	if b := botNames(cy)["secret"]; b == nil || b["locked"] != nil {
		t.Fatalf("open again: %v", b)
	}
	if acc := botNames(ann)["secret"]["access"]; acc != nil {
		t.Fatalf("everyone should store no access list: %v", acc)
	}

	// Deleting a group takes it off bots; deleting a person takes them off lists.
	ann.must("adminDeleteGroup", map[string]any{"id": "family-friends"})
	if botNames(cy)["fam"] != nil {
		t.Fatal("deleted group still opens fam")
	}
	if acc := botNames(ann)["fam"]["access"].(map[string]any); acc["groups"] != nil {
		t.Fatalf("fam access after group delete: %v", acc)
	}
	ann.must("adminDeleteUser", map[string]any{"id": "cy"})
	if acc := botNames(bo)["bobot"]["access"].(map[string]any); acc["users"] != nil {
		t.Fatalf("bobot access after cy deleted: %v", acc)
	}
}
