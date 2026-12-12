package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mcpserver/internal/llm"
)

type downModel struct{}

func (downModel) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, errors.New("connection refused")
}
func (downModel) Complete(context.Context, string) (string, error) { return "", errors.New("down") }

func TestFallback(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	svc.models["down"] = downModel{}
	svc.models["echo"] = llm.Echo{}
	b := Bot{Name: "fb", Backend: "down", Fallbacks: []ModelChoice{{Backend: "echo"}}}
	if err := svc.checkFallbacks(&b); err != nil {
		t.Fatal(err)
	}
	cm, ok := svc.botModel(b)
	if !ok {
		t.Fatal("no model")
	}
	resp, err := cm.Chat(ctx, llm.ChatRequest{Messages: []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}}})
	if err != nil || !strings.Contains(resp.Content, "hi") {
		t.Fatalf("%v %q", err, resp.Content)
	}
	if used, backup := cm.Used(); !backup || used.Backend != "echo" {
		t.Fatal("not noted as a backup")
	}
	if svc.checkFallbacks(&Bot{Name: "x", Backend: "echo", Fallbacks: []ModelChoice{{Backend: "nope"}}}) == nil {
		t.Fatal("an unknown backup accepted")
	}
	// Stopped: no backups tried.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	cm2, _ := svc.botModel(Bot{Name: "fb2", Backend: "down", Fallbacks: []ModelChoice{{Backend: "echo"}}})
	if _, err := cm2.Chat(cctx, llm.ChatRequest{}); err == nil {
		t.Fatal("a stopped reply went to the backup")
	}
}
