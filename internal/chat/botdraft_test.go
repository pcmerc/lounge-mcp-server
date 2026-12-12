package chat

import (
	"strings"
	"testing"

	"mcpserver/internal/llm"
)

func TestDraftBot(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if n == 0 { // not JSON at first: it's asked again
			return llm.ChatResponse{Content: "Sure! Here's a fun chef bot."}
		}
		return llm.ChatResponse{Content: "```json\n" + `{"handle":"Chef Marco!","display_name":"Chef Marco","bio":"A warm Italian chef who loves simple food.",
"persona":"You are Marco, a chef from Naples.","traits":["warm","opinionated about pasta","` + strings.Repeat("x", 60) + `"],
"avatar":"👨🏽‍🍳 extra","color":"#C0392B","appearance":"A stout man in a white apron.","system_prompt":"Keep replies short."}` + "\n```"}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "chef-marco", Backend: "echo"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	} // the handle is taken

	if _, err := svc.DraftBot(ctx, BotDraftParams{Description: "  ", Backend: "fake"}); err == nil {
		t.Fatal("empty description accepted")
	}
	d, err := svc.DraftBot(ctx, BotDraftParams{Description: "an Italian chef who teaches home cooking", Backend: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "chef-marco-2" || d.DisplayName != "Chef Marco" || d.Color != "#c0392b" || d.Avatar != "👨🏽‍🍳" {
		t.Fatalf("draft: %+v", d)
	}
	if len(d.Traits) != 3 || len(d.Traits[2]) > 40 || d.SystemPrompt != "Keep replies short." || d.Backend != "fake" {
		t.Fatalf("draft details: %+v", d)
	}
	if d.Tools == nil || len(d.Tools) != 0 { // a new bot starts with every tool off
		t.Fatalf("tools: %v", d.Tools)
	}
	if len(model.reqs) != 2 || !strings.Contains(model.reqs[0].Messages[0].Content, `"persona"`) || !strings.Contains(lastUser(model.reqs[0]), "Italian chef") {
		t.Fatalf("requests: %d", len(model.reqs))
	}
	// The draft saves as a bot as it is.
	if _, err := svc.SaveBot(ctx, Bot{Name: d.Name, DisplayName: d.DisplayName, Backend: "echo", Tools: d.Tools, SystemPrompt: d.SystemPrompt,
		Appearance: d.Appearance, Profile: Profile{Avatar: d.Avatar, Color: d.Color, Bio: d.Bio, Persona: d.Persona, Traits: d.Traits}}); err != nil {
		t.Fatalf("saving the draft: %v", err)
	}
	// Never JSON: a clear error.
	bad := &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{Content: "no"} }}
	svc2, _ := newService(t, bad)
	if _, err := svc2.DraftBot(ctx, BotDraftParams{Description: "a pirate", Backend: "fake"}); err == nil || !strings.Contains(err.Error(), "expected form") {
		t.Fatalf("garbage: %v", err)
	}
}

// Models name and shape fields their own way; a missing persona is asked for.
func TestDraftBotLooseAnswers(t *testing.T) {
	answers := []string{
		`{"Handle":"luna","Display Name":"Luna","Personality":{"background":"You are Luna, an astronomer.","voice":"You speak softly."},"traits":"calm, curious","emoji":"🌙","colour":"#123456"}`,
		`{"handle":"rex","display_name":"Rex","bio":"A grumpy mechanic.","traits":["gruff"]}`,
		"Persona: \"You are Rex, a mechanic who fixes anything with wheels.\"",
	}
	n := 0
	model := &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse {
		a := answers[n]
		n++
		return llm.ChatResponse{Content: a}
	}}
	svc, ctx := newService(t, model)
	d, err := svc.DraftBot(ctx, BotDraftParams{Description: "a stargazer", Backend: "fake"})
	if err != nil || d.Name != "luna" || d.DisplayName != "Luna" || d.Persona != "You are Luna, an astronomer. You speak softly." ||
		strings.Join(d.Traits, "|") != "calm|curious" || d.Avatar != "🌙" || d.Color != "#123456" {
		t.Fatalf("loose answer: %+v %v", d, err)
	}
	d, err = svc.DraftBot(ctx, BotDraftParams{Description: "a mechanic", Backend: "fake"})
	if err != nil || d.Persona != "You are Rex, a mechanic who fixes anything with wheels." {
		t.Fatalf("persona follow-up: %q %v", d.Persona, err)
	}
	if !strings.Contains(model.reqs[2].Messages[0].Content, "write personas") {
		t.Fatal("no persona follow-up request")
	}
}
