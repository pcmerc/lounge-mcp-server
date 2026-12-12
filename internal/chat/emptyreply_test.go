package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

// A model that answers nothing once is asked again.
func TestEmptyReplyIsRetriedOnce(t *testing.T) {
	model := &scripted{reply: func(_ llm.ChatRequest, n int) llm.ChatResponse {
		if n == 0 {
			return llm.ChatResponse{StopReason: "stop"}
		}
		return llm.ChatResponse{Content: "here you go"}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "moe", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"moe"}})
	r, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"})
	if err != nil || len(r.Replies) != 1 || r.Replies[0].Content != "here you go" {
		t.Fatalf("reply after retry: %+v %v", r, err)
	}
	if len(model.reqs) != 2 {
		t.Errorf("asked %d times, want 2", len(model.reqs))
	}
}

// When it stays empty, the notice says why.
func TestEmptyReplyExplained(t *testing.T) {
	cases := []struct {
		resp  llm.ChatResponse
		calls int
		want  string
	}{
		{llm.ChatResponse{StopReason: "length", Thinking: "hmm…", OutputTokens: 8192}, 1, "whole token allowance thinking"},
		{llm.ChatResponse{StopReason: "length", OutputTokens: 100}, 1, "ran out of tokens"},
		{llm.ChatResponse{StopReason: "stop"}, 2, "prompt template"},
	}
	for _, c := range cases {
		model := &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return c.resp }}
		svc, ctx := newService(t, model)
		if _, err := svc.SaveBot(ctx, Bot{Name: "moe", Backend: "fake"}); err != nil {
			t.Fatalf("svc.SaveBot: %v", err)
		}
		conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"moe"}})
		events, cancel := svc.Subscribe(conv.ID)
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi", Async: true}); err != nil {
			t.Fatalf("svc.Send: %v", err)
		}
		timeout := time.After(3 * time.Second)
	wait:
		for {
			select {
			case e := <-events:
				if e.Type == "message" && e.Message.Kind == MsgEvent && strings.Contains(e.Message.Content, "couldn't reply") {
					if !strings.Contains(e.Message.Content, c.want) {
						t.Errorf("%+v: notice %q lacks %q", c.resp, e.Message.Content, c.want)
					}
					break wait
				}
			case <-timeout:
				t.Fatalf("%+v: no failure notice", c.resp)
			}
		}
		cancel()
		model.mu.Lock()
		if len(model.reqs) != c.calls {
			t.Errorf("%+v: asked %d times, want %d", c.resp, len(model.reqs), c.calls)
		}
		model.mu.Unlock()
	}
}

// unloadable is a fake model server that can drop a model, like Ollama.
type unloadable struct {
	*scripted
	unloads []string
}

func (u *unloadable) Unload(_ context.Context, model string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.unloads = append(u.unloads, model)
	return nil
}

// A model that keeps answering nothing is unloaded and asked once more.
func TestEmptyRepliesReloadTheModel(t *testing.T) {
	model := &unloadable{scripted: &scripted{reply: func(_ llm.ChatRequest, n int) llm.ChatResponse {
		if n < 2 {
			return llm.ChatResponse{StopReason: "stop"}
		}
		return llm.ChatResponse{Content: "back again"}
	}}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "moe", Backend: "fake", Model: "moe-coder-reload"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"moe"}})
	r, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"})
	if err != nil || len(r.Replies) != 1 || r.Replies[0].Content != "back again" {
		t.Fatalf("reply after reload: %+v %v", r, err)
	}
	if len(model.reqs) != 3 || len(model.unloads) != 1 || model.unloads[0] != "moe-coder-reload" {
		t.Errorf("asked %d times, unloaded %v", len(model.reqs), model.unloads)
	}
}

// A model that's truly broken isn't reloaded over and over.
func TestEmptyReplyReloadCoolsDown(t *testing.T) {
	model := &unloadable{scripted: &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{StopReason: "stop"} }}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "moe", Backend: "fake", Model: "moe-coder-broken"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"moe"}})
	for i, want := range []string{"even after it was reloaded", "twice"} {
		model.mu.Lock()
		model.reqs = nil
		model.mu.Unlock()
		_, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("try %d: %v; want %q", i, err, want)
		}
	}
	if len(model.unloads) != 1 {
		t.Errorf("unloaded %d times, want 1", len(model.unloads))
	}
}

// A prompt too long for the model's context window: once more without the
// skill and with only the latest messages, and a notice says why.
func TestEmptyReplyShorterPrompt(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if strings.Contains(req.Messages[0].Content, "PICTURE RULES") || len(req.Messages) > 8 {
			return llm.ChatResponse{StopReason: "stop", InputTokens: 4096}
		}
		return llm.ChatResponse{Content: "Here I am!"}
	}}
	svc, ctx := newService(t, model)
	sk, err := svc.SaveSkill(ctx, "ann", true, Skill{Name: "pictures", Description: "Showing pictures", Instructions: "PICTURE RULES: " + strings.Repeat("describe well. ", 50)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", Owner: "ann", Skills: []string{sk.ID}}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"danae"}})
	for i := 0; i < 6; i++ {
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hello", Reply: new(bool)}); err != nil {
			t.Fatalf("svc.Send: %v", err)
		}
	}
	events, cancel := svc.Subscribe(conv.ID)
	defer cancel()
	r, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "/pictures send me images"})
	if err != nil || len(r.Replies) != 1 || r.Replies[0].Content != "Here I am!" {
		t.Fatalf("reply: %+v %v", r, err)
	}
	last := model.last()
	if strings.Contains(last.Messages[0].Content, "PICTURE RULES") || len(last.Messages) > 8 {
		t.Fatalf("the prompt wasn't shortened: %d messages", len(last.Messages))
	}
	for {
		select {
		case e := <-events:
			if e.Type == "message" && e.Message.Kind == MsgEvent && strings.Contains(e.Message.Content, "Context length") {
				if !strings.Contains(e.Message.Content, "4096 tokens") || !strings.Contains(e.Message.Content, "without its skill") {
					t.Fatalf("notice %q", e.Message.Content)
				}
				return
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no notice")
		}
	}
}
