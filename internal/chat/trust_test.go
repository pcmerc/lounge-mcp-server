package chat

import (
	"context"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

// The audit's H3: admin-only tools only run in turns an admin started.
func TestRestrictedToolsNeedAnAdminsTurn(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse { return llm.ChatResponse{Content: "ok"} }}
	svc, ctx := newService(t, model)
	if err := svc.tools.Register(&tools.FuncTool{ToolName: "restart_service", Fn: func(context.Context, []string) (string, error) { return "done", nil }}); err != nil {
		t.Fatalf("svc.tools.Register: %v", err)
	}
	if !IsRestrictedTool("restart_service") || IsRestrictedTool("current_time") || IsRestrictedTool("memory_search") {
		t.Fatal("restricted tool list is wrong")
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "ops", Backend: "fake", Tools: []string{"restart_service", "current_time"}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "ops"})
	offered := func() map[string]bool {
		got := map[string]bool{}
		for _, d := range model.last().Tools {
			got[d.Name] = true
		}
		return got
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if got := offered(); !got["restart_service"] || !got["current_time"] {
		t.Fatalf("admin/API turn: %v", got)
	}
	if _, err := svc.Send(WithUntrusted(ctx), SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi again"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if got := offered(); got["restart_service"] || !got["current_time"] {
		t.Fatalf("someone else's turn: %v", got)
	}
}
