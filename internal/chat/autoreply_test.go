package chat

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

// waitMessages polls until match returns true for the conversation's messages.
func waitMessages(t *testing.T, svc *Service, convID string, match func([]Message) bool) []Message {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		msgs, _ := svc.store.ListMessages(context.Background(), convID, MessageQuery{Limit: 200, IncludeTools: true})
		if match(msgs) {
			return msgs
		}
		if time.Now().After(deadline) {
			var lines []string
			for _, m := range msgs {
				lines = append(lines, m.AuthorID+": "+m.Content)
			}
			t.Fatalf("timed out; messages:\n%s", strings.Join(lines, "\n"))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func count(msgs []Message, f func(Message) bool) int {
	n := 0
	for _, m := range msgs {
		if f(m) {
			n++
		}
	}
	return n
}

func TestAutoReplyValidation(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}}})
	for _, bad := range []AutoReply{
		{ConversationID: conv.ID, Kind: "robot", ID: "x", Enabled: true},
		{ConversationID: conv.ID, Kind: KindUser, ID: "ann", Enabled: true, Often: "hourly", Backend: "fake"},
		{ConversationID: conv.ID, Kind: KindUser, ID: "ann", Enabled: true, DelayMin: 9, DelayMax: 3, Backend: "fake"},
		{ConversationID: conv.ID, Kind: KindUser, ID: "ann", Enabled: true, Backend: "nope"},
		{ConversationID: conv.ID, Kind: KindUser, ID: "bob", Enabled: true, Backend: "fake"}, // not here
	} {
		if _, err := svc.SetAutoReply(ctx, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	a, err := svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindUser, ID: "ann", Enabled: true, Backend: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Often != AutoAddressed || a.DelayMin != 0 || a.DelayMax != 0 || a.MaxPerHour != 20 {
		t.Fatalf("defaults %+v", a)
	}
}

func TestBotsJoinInAndPause(t *testing.T) {
	var n atomic.Int32
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		if !strings.Contains(req.Messages[0].Content, "joining in on your own") && !strings.Contains(req.Messages[0].Content, "doesn't name anyone") {
			t.Error("auto instruction missing")
		}
		return llm.ChatResponse{Content: "thought " + string(rune('A'+n.Add(1)))}
	}}
	svc, ctx := newService(t, model)
	for _, b := range []string{"ada", "bea"} {
		if _, err := svc.SaveBot(ctx, Bot{Name: b, Backend: "fake"}); err != nil {
			t.Fatalf("svc.SaveBot: %v", err)
		}
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"ada", "bea"}})
	for _, b := range []string{"ada", "bea"} {
		if _, err := svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindBot, ID: b, Enabled: true, Often: AutoAlways, DelayMin: 0, DelayMax: 0, MaxPerHour: 50}); err != nil {
			t.Fatal(err)
		}
	}
	// No @mention, two bots: each answers (an open turn); with auto replies they keep talking, then pause.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "what does everyone think?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	msgs := waitMessages(t, svc, conv.ID, func(m []Message) bool {
		return count(m, func(x Message) bool { return x.Data["event"] == "auto_paused" }) == 1
	})
	time.Sleep(100 * time.Millisecond)
	msgs, _ = svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 200, IncludeTools: true})
	bots := count(msgs, func(x Message) bool { return x.AuthorKind == KindBot && x.Kind == MsgMessage })
	if bots != maxAutoChain {
		t.Fatalf("%d auto replies before pausing", bots)
	}
	for i := 1; i < len(msgs); i++ { // nobody answers itself
		if msgs[i].AuthorKind == KindBot && msgs[i].AuthorID == msgs[i-1].AuthorID && msgs[i-1].Kind == MsgMessage {
			t.Fatalf("%s answered itself", msgs[i].AuthorID)
		}
	}
	// A person writing resumes them.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "go on"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	waitMessages(t, svc, conv.ID, func(m []Message) bool {
		return count(m, func(x Message) bool { return x.AuthorKind == KindBot && autoReplied(x) }) > bots
	})
}

func TestBotMayPass(t *testing.T) {
	model := &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{Content: "PASS."} }}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "ada", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "bea", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"ada", "bea"}})
	if _, err := svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindBot, ID: "ada", Enabled: true, Often: AutoAlways, DelayMax: 0}); err != nil {
		t.Fatalf("svc.SetAutoReply: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "anyone?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		model.mu.Lock()
		asked := len(model.reqs)
		model.mu.Unlock()
		if asked > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	msgs, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 50})
	if len(msgs) != 1 {
		t.Fatalf("a PASS was posted: %+v", msgs)
	}
}

func TestStandInWritesAsPerson(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		sys := req.Messages[0].Content
		if strings.HasPrefix(sys, "You write chat messages for Ann") {
			if !strings.Contains(sys, "loves sailing") || !strings.Contains(sys, "keep it short") {
				t.Errorf("persona or instructions missing: %s", sys)
			}
			return llm.ChatResponse{Content: "Ann: Sounds great, see you at the marina!"}
		}
		return llm.ChatResponse{Content: "Want to go sailing tomorrow?"}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "tim", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann", Profile: Profile{Persona: "Ann loves sailing."}}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "tim"})
	if _, err := svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindUser, ID: "ann", Enabled: true, Backend: "fake",
		DelayMax: 0, MaxPerHour: 1, Instructions: "keep it short"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BotTurn(ctx, conv.ID, "tim"); err != nil {
		t.Fatal(err)
	}
	// tim speaks → Ann's stand-in answers → tim answers that → the stand-in has used its one reply this hour.
	msgs := waitMessages(t, svc, conv.ID, func(m []Message) bool { return len(m) >= 3 })
	time.Sleep(150 * time.Millisecond)
	msgs, _ = svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 50})
	if len(msgs) != 3 {
		t.Fatalf("messages: %+v", msgs)
	}
	ann := msgs[1]
	if ann.AuthorID != "ann" || !autoReplied(ann) || ann.Content != "Sounds great, see you at the marina!" {
		t.Fatalf("stand-in message %+v", ann)
	}
	if msgs[2].AuthorID != "tim" {
		t.Fatalf("the bot didn't answer the stand-in: %+v", msgs[2])
	}
}

func TestSpeakUpAfterQuiet(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		if !strings.Contains(req.Messages[0].Content, "quiet for a while") {
			t.Error("quiet instruction missing")
		}
		return llm.ChatResponse{Content: "So, anyone seen a good film lately?"}
	}}
	svc, ctx := newService(t, model)
	svc.QuietUnit = 60 * time.Millisecond // a "minute"
	if _, err := svc.SaveBot(ctx, Bot{Name: "ada", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"ada"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi", Reply: new(bool)}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindBot, ID: "ada", Enabled: true, Often: AutoAddressed, QuietMinutes: 2}); err != nil {
		t.Fatal(err)
	}
	msgs := waitMessages(t, svc, conv.ID, func(m []Message) bool { return len(m) >= 2 })
	if msgs[1].AuthorID != "ada" || msgs[1].Data["auto_quiet"] != true {
		t.Fatalf("%+v", msgs[1])
	}
	// It doesn't keep talking to itself.
	time.Sleep(400 * time.Millisecond)
	msgs, _ = svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 50})
	if len(msgs) != 2 {
		t.Fatalf("%d messages", len(msgs))
	}
	// Turning it off stops the timer.
	if _, err := svc.SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindBot, ID: "ada", Enabled: false}); err != nil {
		t.Fatalf("svc.SetAutoReply: %v", err)
	}
}
