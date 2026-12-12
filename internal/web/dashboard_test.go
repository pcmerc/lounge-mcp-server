package web

import (
	"strings"
	"testing"
	"time"
)

func TestDashboard(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "public", "users": []string{"bo"}})["id"].(string)
	bo.must("send", map[string]any{"conversation_id": room, "content": "hi", "reply": false})
	dm := cy.must("openDirect", map[string]any{"kind": "user", "id": "bo"})["id"].(string)
	cy.must("send", map[string]any{"conversation_id": dm, "content": "psst", "reply": false})
	cy.must("setPrivacy", map[string]any{"private": true})

	if _, e := bo.rpc("adminDashboard", nil); e == nil {
		t.Fatal("a non-admin opened the dashboard")
	}
	d := ann.must("adminDashboard", nil)
	people := d["people"].(map[string]any)
	if people["total"] != float64(3) || people["admins"] != float64(1) || people["active_today"] != float64(3) {
		t.Fatalf("people %v", people)
	}
	if m := d["messages"].(map[string]any); m["today"] != float64(2) {
		t.Fatalf("messages %v", m)
	}
	now := d["now"].(map[string]any)
	for _, id := range now["online"].([]any) {
		if id == "cy" {
			t.Fatal("named someone who keeps being online private")
		}
	}
	if now["online_hidden"] != float64(1) {
		t.Fatalf("now %v", now)
	}
	convs := d["conversations"].(map[string]any)
	busiest := convs["busiest_rooms"].([]any)
	if convs["rooms"] != float64(1) || convs["directs"] != float64(1) || len(busiest) != 1 || busiest[0].(map[string]any)["title"] != "Lobby" {
		t.Fatalf("conversations %v (direct chats must not be listed)", convs)
	}
	if len(d["series"].([]any)) != 30 || d["health"].(map[string]any)["version"] == nil {
		t.Fatalf("%v", d["health"])
	}
}

// An admin can leave a bot out of the dashboard: its replies, rooms' counts
// of them and the busiest bots.
func TestDashboardLeaveOutBot(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "testbot", "backend": "echo"}})
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "realbot", "backend": "echo"}})
	room := ann.must("createRoom", map[string]any{"title": "Lab", "visibility": "private", "bots": []string{"testbot", "realbot"}})
	ann.must("send", map[string]any{"conversation_id": room["id"], "content": "@testbot @realbot hi"})
	waitFor(t, func() bool {
		d := ann.must("adminDashboard", nil)
		return d["messages"].(map[string]any)["bot_today"] == float64(2)
	})
	if _, e := bo.rpc("adminSetDashboardHidden", map[string]any{"bot": "testbot", "hidden": true}); e == nil {
		t.Fatal("a non-admin left a bot out")
	}
	ann.must("adminSetDashboardHidden", map[string]any{"bot": "testbot", "hidden": true})
	d := ann.must("adminDashboard", nil)
	bots := d["bots"].(map[string]any)
	if d["messages"].(map[string]any)["bot_today"] != float64(1) || bots["total"] != float64(1) ||
		strings.Contains(asJSON(bots["busiest"]), "testbot") || !strings.Contains(asJSON(bots["hidden"]), `"name":"testbot"`) {
		t.Fatalf("left out: %v %v", d["messages"], bots)
	}
	rooms := asJSON(d["conversations"].(map[string]any)["busiest_rooms"])
	if !strings.Contains(rooms, `"messages":2`) { // ann's message and realbot's reply
		t.Fatalf("rooms: %s", rooms)
	}
	series := d["series"].([]any)
	if series[len(series)-1].(map[string]any)["bot_messages"] != float64(1) {
		t.Fatal("the chart still counts it")
	}
	// Back again.
	ann.must("adminSetDashboardHidden", map[string]any{"bot": "testbot", "hidden": false})
	if ann.must("adminDashboard", nil)["messages"].(map[string]any)["bot_today"] != float64(2) {
		t.Fatal("not back")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("timed out")
}
