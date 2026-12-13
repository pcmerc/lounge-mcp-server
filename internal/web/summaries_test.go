package web

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestConversationSummaries(t *testing.T) {
	r := newRig(t)
	ann, bo, cy, di := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy"), r.signup(t, "di")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "sam", "backend": "echo", "history_limit": 2}})
	room := bo.must("createRoom", map[string]any{"title": "Long talk", "visibility": "private", "users": []string{"cy"}, "bots": []string{"sam"}})["id"].(string)
	for i := 1; i <= 4; i++ {
		bo.must("send", map[string]any{"conversation_id": room, "content": fmt.Sprintf("@sam point %d", i)})
	}
	var list []any
	for wait := 0; wait < 100; wait++ { // replies run in the background
		list, _ = cy.must("conversationSummaries", map[string]any{"conversation_id": room})["summaries"].([]any)
		if len(list) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(list) != 1 {
		t.Fatalf("summaries: %v", list)
	}
	s := list[0].(map[string]any)
	if s["bot"] != "sam" || !strings.Contains(s["text"].(string), "point 1") {
		t.Errorf("summary: %v", s)
	}
	// Members read it; people who can't read the room can't.
	if got := cy.must("conversationSummaries", map[string]any{"conversation_id": room}); got["can_clear"] != false {
		t.Errorf("a plain member may clear: %v", got)
	}
	if _, e := di.rpc("conversationSummaries", map[string]any{"conversation_id": room}); e == nil {
		t.Fatal("an outsider read a private room's summary")
	}
	if _, e := cy.rpc("clearConversationSummary", map[string]any{"conversation_id": room}); e == nil {
		t.Fatal("a plain member cleared the summary")
	}
	if _, e := di.rpc("clearConversationSummary", map[string]any{"conversation_id": room}); e == nil {
		t.Fatal("an outsider cleared the summary")
	}
	if got := bo.must("conversationSummaries", map[string]any{"conversation_id": room}); got["can_clear"] != true {
		t.Errorf("the room's creator may not clear: %v", got)
	}
	bo.must("clearConversationSummary", map[string]any{"conversation_id": room})
	if got, _ := cy.must("conversationSummaries", map[string]any{"conversation_id": room})["summaries"].([]any); len(got) != 0 {
		t.Errorf("still there after clearing: %v", got)
	}

	// Any member may compact it, at once; outsiders can't.
	if _, e := di.rpc("compactConversation", map[string]any{"conversation_id": room}); e == nil {
		t.Fatal("an outsider compacted a private room")
	}
	if _, e := cy.rpc("compactConversation", map[string]any{"conversation_id": room, "bot": "@nobody"}); e == nil {
		t.Fatal("compacted for a bot that isn't there")
	}
	if got := cy.must("compactConversation", map[string]any{"conversation_id": room, "bot": "@sam", "focus": "point 2"}); fmt.Sprint(got["bots"]) != "[sam]" {
		t.Errorf("compact: %v", got)
	}
	for wait := 0; wait < 100; wait++ {
		list, _ = cy.must("conversationSummaries", map[string]any{"conversation_id": room})["summaries"].([]any)
		if len(list) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(list) != 1 {
		t.Fatalf("no summary after /compact: %v", list)
	}
	if _, e := cy.rpc("compactConversation", map[string]any{"conversation_id": room}); e == nil {
		t.Error("compacted again moments later")
	}
}
