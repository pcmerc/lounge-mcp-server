package web

import (
	"testing"
	"time"
)

func messagesOf(c *client, conv any) []map[string]any {
	var out []map[string]any
	for _, m := range c.must("getMessages", map[string]any{"conversation_id": conv})["messages"].([]any) {
		out = append(out, m.(map[string]any))
	}
	return out
}

func waitBotReply(t *testing.T, c *client, conv any) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, m := range messagesOf(c, conv) {
			if m["author_kind"] == "bot" && m["kind"] == "message" {
				return m
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no bot reply")
	return nil
}

func TestDeleteMessages(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy") // ann is admin
	bo.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "bobot", "backend": "echo"}})
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo"}})

	room := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "public", "users": []string{"bo", "cy"}})
	bo.must("send", map[string]any{"conversation_id": room["id"], "content": "hello from bo"})
	cy.must("send", map[string]any{"conversation_id": room["id"], "content": "hello from cy"})
	msgs := messagesOf(bo, room["id"])
	var boMsg, cyMsg string
	for _, m := range msgs {
		switch m["content"] {
		case "hello from bo":
			boMsg = m["id"].(string)
		case "hello from cy":
			cyMsg = m["id"].(string)
		}
	}
	// Not someone else's message; your own, yes; admins anything.
	if _, e := bo.rpc("deleteMessage", map[string]any{"conversation_id": room["id"], "message_id": cyMsg}); e == nil || e.Code != codeForbidden {
		t.Fatalf("bo deleted cy's message: %+v", e)
	}
	bo.must("deleteMessage", map[string]any{"conversation_id": room["id"], "message_id": boMsg})
	ann.must("deleteMessage", map[string]any{"conversation_id": room["id"], "message_id": cyMsg})
	if n := len(messagesOf(cy, room["id"])); n != 0 {
		t.Fatalf("%d messages left", n)
	}

	// Bot replies: in your own direct chat with the bot, yes.
	dm := cy.must("openDirect", map[string]any{"kind": "bot", "id": "parrot"})
	cy.must("send", map[string]any{"conversation_id": dm["id"], "content": "polly?"})
	reply := waitBotReply(t, cy, dm["id"])
	cy.must("deleteMessage", map[string]any{"conversation_id": dm["id"], "message_id": reply["id"]})

	// In a room: the bot's maker can, others can't.
	bo.must("invite", map[string]any{"conversation_id": room["id"], "bot": "bobot"})
	cy.must("send", map[string]any{"conversation_id": room["id"], "content": "@bobot hi"})
	reply = waitBotReply(t, cy, room["id"])
	if _, e := cy.rpc("deleteMessage", map[string]any{"conversation_id": room["id"], "message_id": reply["id"]}); e == nil {
		t.Fatal("cy deleted bo's bot's reply in a room")
	}
	bo.must("deleteMessage", map[string]any{"conversation_id": room["id"], "message_id": reply["id"]})
	if _, e := bo.rpc("deleteMessage", map[string]any{"conversation_id": room["id"], "message_id": reply["id"]}); e == nil {
		t.Fatal("deleted twice")
	}

	// Stop: members only; nothing running is fine.
	if res := cy.must("stop", map[string]any{"conversation_id": room["id"]}); res["stopped"] != 0.0 {
		t.Fatalf("stop: %v", res)
	}
	priv := ann.must("createRoom", map[string]any{"title": "Private", "visibility": "private"})
	if _, e := cy.rpc("stop", map[string]any{"conversation_id": priv["id"]}); e == nil {
		t.Fatal("outsider stopped replies in a private room")
	}
}
