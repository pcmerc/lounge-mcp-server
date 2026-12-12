package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

// counting answers "answer N"; the first answer is cut short when cut is set.
func counting(cut bool) *scripted {
	return &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if cut && n == 0 {
			return llm.ChatResponse{Content: "The story begins with a dra", StopReason: "length"}
		}
		if last := req.Messages[len(req.Messages)-1]; last.Content == continueInstruction {
			return llm.ChatResponse{Content: "gon who lived in a cave."}
		}
		return llm.ChatResponse{Content: fmt.Sprintf("answer %d", n+1)}
	}}
}

func waitReply(t *testing.T, events <-chan Event, kind string) Event {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type == kind && e.Message != nil && e.Message.AuthorKind == KindBot && e.Message.Kind == MsgMessage {
				return e
			}
		case <-timeout:
			t.Fatalf("no %s event", kind)
		}
	}
}

// settled waits until no reply is running in the conversation. A reply's
// event goes out before the batch around it has finished (replyInBackground
// marks it done after runBot returns), and Regenerate, ContinueReply and
// asking again refuse while one runs.
func settled(t *testing.T, svc *Service, convID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for svc.replying(convID) {
		if time.Now().After(deadline) {
			t.Fatal("a reply is still running")
		}
		time.Sleep(time.Millisecond)
	}
}

func redoSetup(t *testing.T, model *scripted) (*Service, context.Context, Conversation, <-chan Event) {
	t.Helper()
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}, {ID: "bo"}}, Bots: []string{"kai"}})
	events, stop := svc.Subscribe(conv.ID)
	t.Cleanup(stop)
	return svc, ctx, conv, events
}

func TestRegenerate(t *testing.T) {
	svc, ctx, conv, events := redoSetup(t, counting(false))
	r, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"})
	first := r.Replies[0]
	waitReply(t, events, "message") // that one
	settled(t, svc, conv.ID)
	if _, err := svc.Regenerate(ctx, conv.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	second := waitReply(t, events, "message").Message
	if second.Content != "answer 2" {
		t.Fatalf("new answer: %q", second.Content)
	}
	vs, _ := second.Data["versions"].([]any)
	if len(vs) != 1 || vs[0].(map[string]any)["content"] != "answer 1" {
		t.Fatalf("versions: %v", second.Data["versions"])
	}
	if _, err := svc.Store().GetMessage(ctx, conv.ID, first.ID); err == nil {
		t.Error("the old reply is still there")
	}
	// Again: both earlier answers are kept, oldest first.
	settled(t, svc, conv.ID)
	if _, err := svc.Regenerate(ctx, conv.ID, second.ID); err != nil {
		t.Fatalf("svc.Regenerate: %v", err)
	}
	third := waitReply(t, events, "message").Message
	settled(t, svc, conv.ID)
	if vs, _ := third.Data["versions"].([]any); len(vs) != 2 || vs[1].(map[string]any)["content"] != "answer 2" {
		t.Fatalf("versions after two: %v", third.Data["versions"])
	}
	// Not once the conversation has moved on.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "thanks", Reply: new(bool)}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.Regenerate(ctx, conv.ID, third.ID); err == nil || !strings.Contains(err.Error(), "latest") {
		t.Errorf("regenerated an answer the conversation moved on from: %v", err)
	}
}

func TestContinueReply(t *testing.T) {
	svc, ctx, conv, events := redoSetup(t, counting(true))
	r, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "tell me a story"})
	cut := r.Replies[0]
	if cut.Data["cut_short"] != true {
		t.Fatalf("not marked cut short: %v", cut.Data)
	}
	settled(t, svc, conv.ID)
	if _, err := svc.ContinueReply(ctx, conv.ID, cut.ID); err != nil {
		t.Fatal(err)
	}
	e := waitReply(t, events, MessageEdited)
	if e.Message.ID != cut.ID || e.Message.Content != "The story begins with a dragon who lived in a cave." || e.Message.Data["cut_short"] != nil {
		t.Fatalf("continued: %+v", e.Message)
	}
	stored, _ := svc.Store().GetMessage(ctx, conv.ID, cut.ID)
	if stored.Content != e.Message.Content {
		t.Errorf("stored: %q", stored.Content)
	}
}

func TestEditAndAskAgain(t *testing.T) {
	model := counting(false)
	svc, ctx, conv, events := redoSetup(t, model)
	r, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "whats 2+2"})
	mine, reply := r.Message, r.Replies[0]
	waitReply(t, events, "message") // that one
	settled(t, svc, conv.ID)
	// Someone else can't edit it.
	if _, _, err := svc.EditMessage(ctx, conv.ID, mine.ID, "bo", "hacked", false); err == nil {
		t.Fatal("edited someone else's message")
	}
	updated, bots, err := svc.EditMessage(ctx, conv.ID, mine.ID, "ann", "what's 2+3?", true)
	if err != nil || len(bots) != 1 || updated.Content != "what's 2+3?" || updated.Data["original"] != "whats 2+2" {
		t.Fatalf("edit: %+v %v %v", updated, bots, err)
	}
	again := waitReply(t, events, "message").Message
	if again.Content != "answer 2" {
		t.Fatalf("asked again: %q", again.Content)
	}
	if !strings.HasSuffix(lastUser(model.last()), "what's 2+3?") {
		t.Errorf("the bot saw %q", lastUser(model.last()))
	}
	if _, err := svc.Store().GetMessage(ctx, conv.ID, reply.ID); err == nil {
		t.Error("the old reply is still there")
	}
	// Once someone else has written, editing works but asking again doesn't.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "nice", Reply: new(bool)}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, _, err := svc.EditMessage(ctx, conv.ID, mine.ID, "ann", "what's 2+4?", true); err == nil {
		t.Error("asked again after others wrote")
	}
	if m, _, err := svc.EditMessage(ctx, conv.ID, mine.ID, "ann", "what's 2+4?", false); err != nil || m.Data["original"] != "whats 2+2" {
		t.Errorf("plain edit: %+v %v", m.Data, err)
	}
}

func TestContinued(t *testing.T) {
	for _, c := range [][3]string{
		{"with a dra", "gon.", "with a dragon."},
		{"The end.", "Then more.", "The end. Then more."},
		{"line one\n", "line two", "line one\nline two"},
		{"a list:", " one", "a list: one"},
		{"value 4", "2", "value 4 2"},
	} {
		if got := continued(c[0], c[1]); got != c[2] {
			t.Errorf("continued(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
