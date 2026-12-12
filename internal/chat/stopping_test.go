package chat

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

// slowModel answers only when released, or fails when its context ends.
type slowModel struct {
	started chan string
	release chan struct{}
}

func (m *slowModel) Complete(context.Context, string) (string, error) { return "", nil }
func (m *slowModel) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	m.started <- req.Model
	select {
	case <-ctx.Done():
		return llm.ChatResponse{}, ctx.Err()
	case <-m.release:
		return llm.ChatResponse{Content: "done thinking"}, nil
	}
}

func TestStopReplies(t *testing.T) {
	model := &slowModel{started: make(chan string, 4), release: make(chan struct{})}
	svc, ctx := newService(t, model)
	for _, n := range []string{"ada", "bea"} {
		if _, err := svc.SaveBot(ctx, Bot{Name: n, Backend: "fake", Model: n}); err != nil {
			t.Fatal(err)
		}
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}},
		Bots: []string{"ada", "bea"}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()

	// Both bots are asked; stopping while the first thinks stops both.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@ada @bea hi", Async: true}); err != nil {
		t.Fatal(err)
	}
	<-model.started
	if n := svc.StopReplies(conv.ID, "", "Ann"); n != 1 {
		t.Fatalf("stopped %d", n)
	}
	var notes []string
	var typingOff = map[string]bool{}
	deadline := time.After(3 * time.Second)
	for len(notes) < 2 || len(typingOff) < 2 {
		select {
		case e := <-events:
			if e.Type == "message" && e.Message.Kind == MsgEvent {
				notes = append(notes, e.Message.Content)
			}
			if e.Type == "message" && e.Message.Kind == MsgMessage && e.Message.AuthorKind == KindBot {
				t.Fatalf("a stopped bot posted: %+v", e.Message)
			}
			if e.Type == "typing" && !e.Active {
				typingOff[e.Bot] = true
			}
		case <-deadline:
			t.Fatalf("notes %v typing off %v", notes, typingOff)
		}
	}
	if !strings.Contains(notes[0], "Ann stopped") || !strings.Contains(strings.Join(notes, "|"), "bea's reply") {
		t.Fatalf("notes %v", notes)
	}
	select {
	case m := <-model.started:
		t.Fatalf("second bot still ran (%s)", m)
	case <-time.After(100 * time.Millisecond):
	}

	// Stopping one bot leaves the other.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@ada @bea again", Async: true}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	<-model.started
	svc.StopReplies(conv.ID, "ada", "Ann")
	<-model.started // bea starts
	model.release <- struct{}{}
	e := waitFor(t, events, func(e Event) bool {
		return e.Type == "message" && e.Message.Kind == MsgMessage && e.Message.AuthorKind == KindBot
	})
	if e.Message.AuthorID != "bea" {
		t.Fatalf("reply from %s", e.Message.AuthorID)
	}
	waitFor(t, events, func(e Event) bool { return e.Type == "typing" && e.Bot == "bea" && !e.Active }) // its turn has ended
	time.Sleep(20 * time.Millisecond)
	if svc.StopReplies(conv.ID, "", "Ann") != 0 {
		t.Fatal("stopped something with nothing running")
	}
}

func TestStopPicture(t *testing.T) {
	svc, ctx, sd := imageService(t, &scripted{})
	sd.Gate = make(chan struct{})
	defer close(sd.Gate)
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "art", Users: []Participant{{ID: "ann", Name: "Ann"}}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()
	if _, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "slow", Async: true}); err != nil {
		t.Fatalf("svc.Imagine: %v", err)
	}
	waitFor(t, events, func(e Event) bool { return e.Type == "typing" && e.Activity == activityPainting && e.Active })
	if svc.StopPicture(conv.ID, "bob", "Bob") != 0 {
		t.Fatal("stopped someone else's picture")
	}
	if svc.StopPicture(conv.ID, "ann", "Ann") != 1 {
		t.Fatal("didn't stop")
	}
	n := waitFor(t, events, func(e Event) bool { return e.Type == "message" && e.Message.Kind == MsgEvent })
	if n.Message.Content != "Ann stopped Ann's picture." {
		t.Fatalf("note %q", n.Message.Content)
	}
	// One picture at a time is free again.
	if _, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "next", Async: true}); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteMessage(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if n == 0 {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "current_time", Arguments: []byte(`{"args":["UTC"]}`)}}}
		}
		return llm.ChatResponse{Content: "It's late. [image: a clock at midnight]"}
	}}
	svc, ctx, _ := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "tim", Backend: "fake", Tools: []string{"current_time"}, ImageBackend: "studio", ImageMode: ImageInline}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "tim"})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "what time is it?"})
	if err != nil {
		t.Fatal(err)
	}
	reply := res.Replies[0]
	pic := ImagesOf(reply)[0]
	path, err := svc.media.Path(conv.ID, pic.ID)
	if err != nil {
		t.Fatal(err)
	}
	events, stop := svc.Subscribe(conv.ID)
	defer stop()

	ids, err := svc.DeleteMessage(ctx, conv.ID, reply.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 3 { // the reply, its tool call and the tool result
		t.Fatalf("deleted %v", ids)
	}
	e := waitFor(t, events, func(e Event) bool { return e.Type == MessagesRemoved })
	if len(e.MessageIDs) != 3 {
		t.Fatalf("event %+v", e)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("picture file still there")
	}
	left, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{IncludeTools: true})
	if len(left) != 1 || left[0].ID != res.Message.ID {
		t.Fatalf("left %+v", left)
	}
	if _, err := svc.DeleteMessage(ctx, conv.ID, reply.ID); err == nil {
		t.Fatal("deleted twice")
	}
	if _, err := svc.DeleteMessage(ctx, conv.ID, res.Message.ID); err != nil {
		t.Fatal(err)
	}
	// Archived conversations are read-only.
	room, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "old", Users: []Participant{{ID: "ann", Name: "Ann"}}})
	m, _ := svc.Send(ctx, SendParams{ConversationID: room.ID, User: Participant{ID: "ann"}, Content: "hello"})
	if _, err := svc.SetArchived(ctx, room.ID, Participant{ID: "ann"}, true); err != nil {
		t.Fatalf("svc.SetArchived: %v", err)
	}
	if _, err := svc.DeleteMessage(ctx, room.ID, m.Message.ID); err == nil {
		t.Fatal("deleted in an archived room")
	}
}
