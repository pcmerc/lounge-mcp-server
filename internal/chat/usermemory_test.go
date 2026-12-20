package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

func TestUserMemory(t *testing.T) {
	offered := false
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		for _, d := range req.Tools {
			if d.Name == "suggest_memory" && !offered {
				offered = true
				return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "1", Name: "suggest_memory", Arguments: json.RawMessage(`{"fact":"Likes tabs over spaces."}`)}}}
			}
		}
		return llm.ChatResponse{Content: "ok"}
	}}
	svc, ctx := newService(t, model)
	for _, u := range []string{"ann", "bo"} {
		if _, err := svc.CreateUser(ctx, User{ID: u, DisplayName: u}); err != nil {
			t.Fatalf("svc.CreateUser: %v", err)
		}
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake", Tools: []string{"word_count"}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveMemoryItem(ctx, "ann", "", "Writes Go at work.", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RenameMemoryProject(ctx, "ann", "", "Lounge"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveMemoryItem(ctx, "ann", "", "The Lounge is a Go chat server.", "Lounge"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveMemoryItem(ctx, "ann", "", "secret project note", "Other"); err != nil { // a new project
		t.Fatal(err)
	}

	// Her direct chat with the bot gets general notes, and the project's once it's in one.
	direct, err := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kai"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: direct.ID, User: Participant{ID: "ann"}, Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the reply", func() bool { model.mu.Lock(); defer model.mu.Unlock(); return len(model.reqs) >= 2 })
	sys := model.reqs[0].Messages[0].Content
	if !strings.Contains(sys, "Writes Go at work.") || strings.Contains(sys, "Go chat server") || strings.Contains(sys, "secret project") {
		t.Fatalf("prompt: %s", sys)
	}
	m := svc.UserMemoryOf("ann")
	if len(m.Pending) != 1 || m.Pending[0].Text != "Likes tabs over spaces." || len(m.Items) != 3 {
		t.Fatalf("suggestion not waiting: %+v", m)
	}
	if acts, _ := svc.Activities("ann"); len(acts) == 0 || acts[0].Kind != ActMemory {
		t.Fatalf("no activity: %+v", acts)
	}
	if _, err := svc.SetChatProject(ctx, "ann", direct.ID, "Lounge"); err != nil {
		t.Fatal(err)
	}
	if got := svc.userMemoryContext(&direct, Bot{Name: "kai", Backend: "fake"}); !strings.Contains(got, "Go chat server") || strings.Contains(got, "secret project") || strings.Contains(got, "tabs") {
		t.Fatalf("project context: %s", got)
	}
	if _, err := svc.ApproveMemory(ctx, "ann", m.Pending[0].ID, "Prefers tabs.", ""); err != nil {
		t.Fatal(err)
	}
	if got := svc.userMemoryContext(&direct, Bot{Name: "kai", Backend: "fake"}); !strings.Contains(got, "Prefers tabs.") {
		t.Fatal("approved note not used")
	}

	// A room with someone else: no memory, no suggest_memory.
	room, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", CreatedBy: "ann", Users: []Participant{{ID: "ann"}, {ID: "bo"}}, Bots: []string{"kai"}})
	if svc.userMemoryContext(&room, Bot{Name: "kai", Backend: "fake"}) != "" {
		t.Fatal("memory in a room with someone else")
	}
	// Rooms and groups she's alone in: no memory either. Anyone can read a
	// public room, and whoever joins later reads what the bot said.
	for _, nc := range []NewConversation{
		{Kind: ConvRoom, Visibility: VisPublic, Title: "open", CreatedBy: "ann", Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}},
		{Kind: ConvRoom, Visibility: VisPrivate, Title: "mine", CreatedBy: "ann", Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}},
		{Kind: ConvGroup, CreatedBy: "ann", Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}},
	} {
		c, err := svc.CreateConversation(ctx, nc)
		if err != nil {
			t.Fatalf("CreateConversation(%s %s): %v", nc.Kind, nc.Visibility, err)
		}
		if got := svc.userMemoryContext(&c, Bot{Name: "kai", Backend: "fake"}); got != "" {
			t.Fatalf("memory in a %s %s with only her: %q", c.Visibility, c.Kind, got)
		}
		if defs := svc.memoryTools(&c, Bot{Name: "kai", Backend: "fake"}, map[string]tools.Tool{}, []llm.ToolDef{{Name: "word_count"}}); len(defs) != 1 {
			t.Fatalf("suggest_memory offered in a %s %s", c.Visibility, c.Kind)
		}
	}
	// Paused, or a cloud bot without permission: nothing.
	if _, err := svc.SaveMemorySettings(ctx, "ann", false, true); err != nil {
		t.Fatalf("svc.SaveMemorySettings: %v", err)
	}
	if svc.userMemoryContext(&direct, Bot{Name: "kai", Backend: "fake"}) != "" {
		t.Fatal("paused memory used")
	}
	if _, err := svc.SaveMemorySettings(ctx, "ann", false, false); err != nil {
		t.Fatalf("svc.SaveMemorySettings: %v", err)
	}
	svc.SetFeatureDefault(FeatureUserMemory, false)
	if svc.userMemoryContext(&direct, Bot{Name: "kai", Backend: "fake"}) != "" {
		t.Fatal("memory used with the feature off")
	}
	svc.SetFeatureDefault(FeatureUserMemory, true)

	// memory.md out and back in: nothing doubled; Claude-style files import.
	md := svc.UserMemoryOf("ann").Markdown("Ann")
	if !strings.Contains(md, "## General\n\n- Writes Go at work.") || !strings.Contains(md, "## Lounge\n\n- The Lounge is a Go chat server.") {
		t.Fatalf("markdown:\n%s", md)
	}
	_, n, err := svc.ImportMemory(ctx, "ann", md+"\n## Garden\n\n* Grows tomatoes\n  in pots.\n1. Has a cat.\n\nLives near the coast.\n```\ncode is skipped\n```\n")
	if err != nil || n != 3 {
		t.Fatalf("import added %d (%v)", n, err)
	}
	m = svc.UserMemoryOf("ann")
	var garden []string
	for _, it := range m.Items {
		if it.Project == "Garden" {
			garden = append(garden, it.Text)
		}
	}
	if strings.Join(garden, "|") != "Grows tomatoes in pots.|Has a cat.|Lives near the coast." {
		t.Fatalf("garden: %q", garden)
	}

	// Stored sealed; deleted with the account.
	raw, _ := svc.recGet(recUserMemory, "ann")
	if strings.Contains(raw, "tomatoes") && svc.sealer.seal("x") != "x" {
		t.Fatal("memory stored in the clear")
	}
	svc.forgetUserRecords(ctx, "ann")
	if len(svc.UserMemoryOf("ann").Items) != 0 {
		t.Fatal("memory outlived the account")
	}
}
