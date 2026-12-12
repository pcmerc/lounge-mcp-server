package web

import "testing"

func TestModeration(t *testing.T) {
	r := newRig(t)
	ann, bo, cy, di := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy"), r.signup(t, "di")
	_ = ann // the first account is the admin; bo creates the room
	room := bo.must("createRoom", map[string]any{"title": "Club", "visibility": "public", "users": []string{"cy", "di"}})["id"].(string)
	msg := di.must("send", map[string]any{"conversation_id": room, "content": "spam", "reply": false})["message"].(map[string]any)

	if _, e := cy.rpc("deleteMessage", map[string]any{"conversation_id": room, "message_id": msg["id"]}); e == nil {
		t.Fatal("a member deleted someone else's message")
	}
	if _, e := cy.rpc("setModerator", map[string]any{"conversation_id": room, "user_id": "cy", "on": true}); e == nil {
		t.Fatal("made themselves moderator")
	}
	bo.must("setModerator", map[string]any{"conversation_id": room, "user_id": "cy", "on": true})
	st := cy.must("roomSettings", map[string]any{"conversation_id": room})
	if st["can_moderate"] != true || st["can_appoint"] != false || st["can_keep"] != true {
		t.Fatalf("%v", st)
	}
	cy.must("deleteMessage", map[string]any{"conversation_id": room, "message_id": msg["id"]})
	if _, e := cy.rpc("removeMember", map[string]any{"conversation_id": room, "user_id": "bo"}); e == nil {
		t.Fatal("a moderator removed the creator")
	}
	if _, e := cy.rpc("removeMember", map[string]any{"conversation_id": room, "user_id": "ann"}); e == nil {
		t.Fatal("removed someone who isn't there")
	}
	cy.must("removeMember", map[string]any{"conversation_id": room, "user_id": "di"})
	if _, e := di.rpc("send", map[string]any{"conversation_id": room, "content": "back?", "reply": false}); e == nil {
		t.Fatal("a removed person could still post")
	}
	cy.must("setKeepDays", map[string]any{"conversation_id": room, "days": 30})
	if st := bo.must("roomSettings", map[string]any{"conversation_id": room}); st["keep_days"] != float64(30) {
		t.Fatalf("%v", st)
	}
	if _, e := cy.rpc("setKeepDays", map[string]any{"conversation_id": room, "days": 13}); e == nil {
		t.Fatal("odd period")
	}
	bo.must("setModerator", map[string]any{"conversation_id": room, "user_id": "cy", "on": false})
	if _, e := cy.rpc("setKeepDays", map[string]any{"conversation_id": room, "days": 0}); e == nil {
		t.Fatal("an ex-moderator changed auto-delete")
	}
	// In a direct chat, either person sets auto-delete.
	dm := cy.must("openDirect", map[string]any{"kind": "user", "id": "bo"})["id"].(string)
	bo.must("setKeepDays", map[string]any{"conversation_id": dm, "days": 7})
}

func TestRemovedStayOut(t *testing.T) {
	r := newRig(t)
	_, bo, cy, di := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy"), r.signup(t, "di")
	room := bo.must("createRoom", map[string]any{"title": "Open", "visibility": "public", "users": []string{"cy", "di"}})["id"].(string)
	bo.must("removeMember", map[string]any{"conversation_id": room, "user_id": "di"})
	if _, e := di.rpc("join", map[string]any{"conversation_id": room}); e == nil {
		t.Fatal("rejoined after being removed")
	}
	if _, e := di.rpc("send", map[string]any{"conversation_id": room, "content": "hi", "reply": false}); e == nil {
		t.Fatal("posted after being removed")
	}
	if _, e := cy.rpc("invite", map[string]any{"conversation_id": room, "user_id": "di"}); e == nil {
		t.Fatal("a plain member invited a removed person back")
	}
	bo.must("invite", map[string]any{"conversation_id": room, "user_id": "di"})
	di.must("send", map[string]any{"conversation_id": room, "content": "thanks", "reply": false})
}
