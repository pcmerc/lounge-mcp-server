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
	svc.SaveBot(ctx, Bot{Name: "tim", Backend: "fake", Model: "tim-model"})
	svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann", Profile: Profile{Persona: "Ann loves sailing."}})
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "tim"})
	svc.BotTurn(ctx, conv.ID, "tim")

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
	svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindUser, ID: "ann", Enabled: false, Backend: "fake", Model: "ann-model", Instructions: "no emoji"})
	svc.DraftReply(ctx, DraftParams{ConversationID: conv.ID, UserID: "ann"})
	if req := model.last(); req.Model != "ann-model" || !strings.Contains(req.Messages[0].Content, "no emoji") {
		t.Fatalf("auto-reply model not used: %s", req.Model)
	}
}
