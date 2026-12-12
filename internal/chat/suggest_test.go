package chat

import (
	"strings"
	"testing"

	"mcpserver/internal/llm"
)

func TestDraftReply(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		sys := req.Messages[0].Content
		if strings.HasPrefix(sys, "You write chat messages for Ann") {
			if !strings.Contains(sys, "loves sailing") || (!strings.Contains(sys, "no emoji") && !strings.Contains(sys, "say yes but ask for Saturday")) {
				t.Errorf("persona or wish missing: %s", sys)
			}
			return llm.ChatResponse{Content: `Ann: "Yes! Could we do Saturday instead?"`}
		}
		return llm.ChatResponse{Content: "Want to go sailing tomorrow?"}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "tim", Backend: "fake", Model: "tim-model"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann", Profile: Profile{Persona: "Ann loves sailing."}}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "tim"})
	if _, err := svc.BotTurn(ctx, conv.ID, "tim"); err != nil {
		t.Fatalf("svc.BotTurn: %v", err)
	}

	d, err := svc.DraftReply(ctx, DraftParams{ConversationID: conv.ID, UserID: "ann", Prompt: "say yes but ask for Saturday"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Text != "Yes! Could we do Saturday instead?" || d.Backend != "fake" {
		t.Fatalf("draft %+v", d)
	}
	if got := model.last().Model; got != "tim-model" {
		t.Fatalf("wrote with %q, want the bot's model", got)
	}
	msgs, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 10})
	if len(msgs) != 1 {
		t.Fatal("a suggestion was posted")
	}
	for _, bad := range []DraftParams{
		{ConversationID: conv.ID, UserID: "bob"},
		{ConversationID: conv.ID, UserID: "ann", Backend: "nope"},
		{ConversationID: conv.ID, UserID: "ann", Prompt: strings.Repeat("x", 1001)},
	} {
		if _, err := svc.DraftReply(ctx, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// The model chosen for auto replies wins, with its instructions.
	if _, err := svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindUser, ID: "ann", Enabled: false, Backend: "fake", Model: "ann-model", Instructions: "no emoji"}); err != nil {
		t.Fatalf("svc.SetAutoReply: %v", err)
	}
	if _, err := svc.DraftReply(ctx, DraftParams{ConversationID: conv.ID, UserID: "ann"}); err != nil {
		t.Fatalf("svc.DraftReply: %v", err)
	}
	if req := model.last(); req.Model != "ann-model" || !strings.Contains(req.Messages[0].Content, "no emoji") {
		t.Fatalf("auto-reply model not used: %s", req.Model)
	}
}
