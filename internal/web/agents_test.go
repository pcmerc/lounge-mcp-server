package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/chat"
)

func TestManagingAgents(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	ann.must("adminCreateAgent", map[string]any{"id": "hermes", "display_name": "Hermes", "owner": "bo"})

	// bo owns it: sees it, makes its token; cy doesn't.
	if list := bo.must("agents", nil)["agents"].([]any); len(list) != 1 {
		t.Fatalf("%v", list)
	}
	if list := cy.must("agents", nil)["agents"].([]any); len(list) != 0 {
		t.Fatal("cy sees hermes")
	}
	if _, e := cy.rpc("agentPause", map[string]any{"id": "hermes", "paused": true}); e == nil {
		t.Fatal("cy paused hermes")
	}
	if _, e := bo.rpc("agentNewToken", map[string]any{"user": "hermes", "name": "x", "scopes": []string{"admin"}}); e == nil {
		t.Fatal("an agent token with admin")
	}
	tok := bo.must("agentNewToken", map[string]any{"user": "hermes", "name": "laptop", "scopes": []string{"read", "post", "bots"}})["secret"].(string)
	// Only admins change the owner.
	if _, e := bo.rpc("agentSave", map[string]any{"id": "hermes", "owner": "cy"}); e == nil {
		t.Fatal("an owner gave the agent away")
	}
	// An owner's webhook: https only.
	if _, e := bo.rpc("agentSave", map[string]any{"id": "hermes", "webhook": "http://127.0.0.1:9/x"}); e == nil {
		t.Fatal("an owner set an http webhook")
	}

	// New agents: no new rooms, no direct chats with people.
	if _, msg := mcpTool(t, r, tok, "create_room", map[string]any{"title": "Mine"}); !strings.Contains(msg, "isn't allowed to create rooms") {
		t.Fatalf("create_room: %q", msg)
	}
	if _, msg := mcpTool(t, r, tok, "open_direct", map[string]any{"user": "cy"}); !strings.Contains(msg, "direct chats") {
		t.Fatalf("open_direct: %q", msg)
	}
	// Rooms: only the listed ones.
	a := bo.must("createRoom", map[string]any{"title": "A", "visibility": "private", "users": []string{"hermes"}})["id"].(string)
	b := bo.must("createRoom", map[string]any{"title": "B", "visibility": "private", "users": []string{"hermes"}})["id"].(string)
	det := bo.must("agentDetail", map[string]any{"id": "hermes"})
	pol := det["policy"].(map[string]any)
	pol["rooms"] = []string{a}
	pol["messages_per_hour"] = 3
	pol["approval"] = "rooms"
	pol["approval_rooms"] = []string{a}
	bo.must("agentSave", map[string]any{"id": "hermes", "policy": pol, "about": "errands"})
	if _, msg := mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": b, "text": "hi"}); !strings.Contains(msg, "isn't allowed to post in that room") {
		t.Fatalf("room B: %q", msg)
	}
	// Room A: held for approval.
	out, msg := mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": a, "text": "The report is ready."})
	if msg != "" || out["held"] == nil {
		t.Fatalf("%v %q", out, msg)
	}
	msgs := bo.must("getMessages", map[string]any{"conversation_id": a})["messages"].([]any)
	for _, m := range msgs {
		if strings.Contains(asJSON(m), "report is ready") {
			t.Fatal("posted before approval")
		}
	}
	det = bo.must("agentDetail", map[string]any{"id": "hermes"})
	held := det["held"].([]any)
	if len(held) != 1 {
		t.Fatalf("%v", held)
	}
	bo.must("agentDecide", map[string]any{"id": "hermes", "post": held[0].(map[string]any)["id"], "approve": true})
	msgs = bo.must("getMessages", map[string]any{"conversation_id": a})["messages"].([]any)
	if !strings.Contains(asJSON(msgs), "report is ready") || !strings.Contains(asJSON(msgs), `"hermes"`) {
		t.Fatal("not posted as the agent after approval")
	}
	// Messages an hour: 3 (the held one counted).
	mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": a, "text": "two"})
	mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": a, "text": "three"})
	if _, msg := mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": a, "text": "four"}); !strings.Contains(msg, "messages an hour") {
		t.Fatalf("limit: %q", msg)
	}
	// The owner was told (in the Lounge).
	time.Sleep(100 * time.Millisecond)
	if acts := bo.must("myActivity", nil)["items"].([]any); !strings.Contains(asJSON(acts), `"kind":"agent"`) {
		t.Fatalf("no alert: %v", acts)
	}
	// Its log: what it did, not what it wrote.
	ev := bo.must("agentEvents", map[string]any{"id": "hermes"})["events"].([]any)
	if !strings.Contains(asJSON(ev), "send_message") || strings.Contains(asJSON(ev), "report is ready") {
		t.Fatalf("%v", ev)
	}

	// Paused: refused, and someone who mentions it hears so.
	bo.must("agentPause", map[string]any{"id": "hermes", "paused": true})
	if code, _ := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != http.StatusForbidden {
		t.Fatalf("paused agent answered %d", code)
	}
	cy2 := bo.must("createRoom", map[string]any{"title": "C", "visibility": "private", "users": []string{"hermes", "cy"}})["id"].(string)
	cy.must("send", map[string]any{"conversation_id": cy2, "content": "@hermes are you there?"})
	time.Sleep(200 * time.Millisecond)
	if acts := cy.must("myActivity", nil)["items"].([]any); !strings.Contains(asJSON(acts), "is paused") {
		t.Fatalf("no paused note: %v", acts)
	}
	bo.must("agentPause", map[string]any{"id": "hermes", "paused": false})
	if code, _ := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 200 {
		t.Fatalf("resumed agent: %d", code)
	}
	if h := bo.must("agentDetail", map[string]any{"id": "hermes"})["health"].(map[string]any); h["status"] != "active" {
		t.Fatalf("%v", h)
	}

	// Webhook failures are kept, with retries.
	var calls int
	fails := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(503) }))
	defer fails.Close()
	ann.must("agentSave", map[string]any{"id": "hermes", "webhook": fails.URL}) // an admin: may be on the network
	if res := ann.must("agentTestWebhook", map[string]any{"id": "hermes"}); res["ok"] != false {
		t.Fatalf("%v", res)
	}
	if d := ann.must("agentDetail", map[string]any{"id": "hermes"})["deliveries"].([]any); len(d) != 1 || calls != 1 {
		t.Fatalf("%v %d", d, calls)
	}
	// Admin settings.
	if _, e := bo.rpc("adminAgentSettings", map[string]any{"log_days": 30}); e == nil {
		t.Fatal("bo set the log's days")
	}
	if got := ann.must("adminAgentSettings", map[string]any{"log_days": 30}); got["log_days"].(float64) != 30 {
		t.Fatalf("%v", got)
	}
}
