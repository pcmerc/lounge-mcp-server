package web

import (
	"context"
	"testing"
	"time"

	"mcpserver/internal/mail/mailfake"
)

func TestMuteStopsNotifications(t *testing.T) {
	oldAway, oldFirst, oldGap := awayAfter, firstDelay, minGap
	awayAfter, firstDelay, minGap = 200*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { awayAfter, firstDelay, minGap = oldAway, oldFirst, oldGap })
	r := newRig(t)
	smtp := mailfake.New(t)
	ann := r.signup(t, "ann")
	ann.must("adminSaveMailSettings", map[string]any{"host": smtp.Host, "port": smtp.Port, "security": "none",
		"from": "lounge@example.com", "base_url": "https://lounge.example.com/"})
	bo, cy := r.signup(t, "bo"), r.signup(t, "cy")
	if err := r.svc.Store().SetUserEmail(context.Background(), "bo", "bo@example.com", true); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	bo.must("setMyNotifications", map[string]any{"email": true, "direct": true, "mentions": true})
	dm := cy.must("openDirect", map[string]any{"kind": "user", "id": "bo"})["id"].(string)

	muted := bo.must("setMute", map[string]any{"conversation_id": dm, "on": true, "minutes": 60})["muted"].(map[string]any)
	if _, ok := muted[dm]; !ok {
		t.Fatal("not muted")
	}
	if m := bo.must("myConversations", nil)["muted"].(map[string]any); m[dm] == "" {
		t.Fatalf("no end time: %v", m)
	}
	time.Sleep(awayAfter)
	cy.must("send", map[string]any{"conversation_id": dm, "content": "psst"})
	time.Sleep(600 * time.Millisecond)
	if n := len(smtp.Messages()); n != 0 {
		t.Fatalf("emailed about a muted chat (%d)", n)
	}
	bo.must("setMute", map[string]any{"conversation_id": dm, "on": false})
	time.Sleep(awayAfter)
	cy.must("send", map[string]any{"conversation_id": dm, "content": "now?"})
	waitMail(t, smtp, 1)
	if _, e := cy.rpc("setMute", map[string]any{"conversation_id": "nope", "on": true}); e == nil {
		t.Fatal("muted a conversation that doesn't exist")
	}
}

func TestReadsPresenceAndThreads(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "public", "users": []string{"bo"}})["id"].(string)
	m1 := ann.must("send", map[string]any{"conversation_id": room, "content": "hello", "reply": false})["message"].(map[string]any)
	seq := m1["seq"].(float64)
	bo.must("markRead", map[string]any{"conversation_id": room, "seq": seq})
	if ok := cy.must("markRead", map[string]any{"conversation_id": room, "seq": seq})["ok"]; ok != false {
		t.Fatal("a non-member's look counted as a read")
	}
	got := ann.must("getReads", map[string]any{"conversation_id": room})
	if rd := got["reads"].(map[string]any); rd["bo"] == nil || len(rd) != 1 {
		t.Fatalf("reads %v", got)
	}
	bo.must("bootstrap", nil)
	if on := got["online"].([]any); len(on) != 1 || on[0] != "bo" {
		t.Fatalf("online %v", got["online"])
	}
	if on := ann.must("myConversations", nil)["online"].([]any); len(on) != 1 {
		t.Fatalf("sidebar online %v", on)
	}
	// bo stops sharing: he disappears, and sees nobody's.
	bo.must("setPrivacy", map[string]any{"private": true})
	got = ann.must("getReads", map[string]any{"conversation_id": room})
	if len(got["reads"].(map[string]any)) != 0 || len(got["online"].([]any)) != 0 {
		t.Fatalf("private bo still shown: %v", got)
	}
	ann.must("markRead", map[string]any{"conversation_id": room, "seq": seq})
	if got := bo.must("getReads", map[string]any{"conversation_id": room}); len(got["reads"].(map[string]any)) != 0 || got["private"] != true {
		t.Fatalf("private bo sees others: %v", got)
	}
	if bo.must("myConversations", nil)["private"] != true {
		t.Fatal("privacy not in the sidebar data")
	}

	// Threads.
	rep := bo.must("send", map[string]any{"conversation_id": room, "content": "in a thread", "thread": m1["id"], "reply": false})["message"].(map[string]any)
	if rep["data"].(map[string]any)["thread"] != m1["id"] {
		t.Fatalf("%v", rep)
	}
	th := cy.must("getThread", map[string]any{"conversation_id": room, "message_id": rep["id"]})
	if th["root"].(map[string]any)["id"] != m1["id"] || len(th["messages"].([]any)) != 1 {
		t.Fatalf("thread %v", th)
	}
	if info := th["root"].(map[string]any)["data"].(map[string]any)["thread_info"].(map[string]any); info["count"] != float64(1) {
		t.Fatalf("summary %v", info)
	}
	if _, e := bo.rpc("send", map[string]any{"conversation_id": room, "content": "x", "thread": "nope"}); e == nil {
		t.Fatal("a thread on a missing message")
	}
	priv := ann.must("createRoom", map[string]any{"title": "Secret", "visibility": "private"})["id"].(string)
	if _, e := cy.rpc("getThread", map[string]any{"conversation_id": priv, "message_id": "x"}); e == nil {
		t.Fatal("read a private room's thread")
	}
}

func TestActivityRPC(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "private", "users": []string{"bo"}})["id"].(string)
	bo.must("send", map[string]any{"conversation_id": room, "content": "@ann look", "reply": false})
	if n := ann.must("myConversations", nil)["activity_unread"]; n != float64(1) {
		t.Fatalf("unread %v", n)
	}
	got := ann.must("myActivity", nil)
	if items := got["items"].([]any); len(items) != 1 || items[0].(map[string]any)["kind"] != "mention" {
		t.Fatalf("%v", got)
	}
	ann.must("markActivitySeen", nil)
	if n := ann.must("myConversations", nil)["activity_unread"]; n != float64(0) {
		t.Fatalf("unread after looking %v", n)
	}
	// Removed from the room: its activity is hidden.
	ann.must("removeMember", map[string]any{"conversation_id": room, "user_id": "bo"})
	_ = cy
	ann.must("send", map[string]any{"conversation_id": room, "content": "@bo are you there", "reply": false})
	if items := bo.must("myActivity", nil)["items"].([]any); len(items) != 0 {
		t.Fatalf("activity from a room he left: %v", items)
	}
}
