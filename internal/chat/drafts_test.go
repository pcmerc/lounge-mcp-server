package chat

import (
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

// writer is a model that writes its answer in pieces, telling OnText.
func writer(pieces ...string) *scripted {
	return &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		so := ""
		for _, p := range pieces {
			so += p
			if req.OnText != nil {
				req.OnText(so)
				time.Sleep(draftEvery + 10*time.Millisecond)
			}
		}
		return llm.ChatResponse{Content: so}
	}}
}

func draftsOf(t *testing.T, events <-chan Event, until func(Event) bool) []Event {
	t.Helper()
	var out []Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type == DraftEventType {
				out = append(out, e)
			}
			if until(e) {
				return out
			}
		case <-timeout:
			t.Fatalf("timed out; drafts so far %+v", out)
		}
	}
}

func TestDraftsWhileWriting(t *testing.T) {
	svc, ctx := newService(t, writer("Hello", " there,", " friend.\n[image: a fo", "x in snow]"))
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi", Async: true}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	got := draftsOf(t, events, func(e Event) bool { return e.Type == DraftEventType && !e.Active })
	var texts []string
	for _, e := range got {
		if e.Active {
			texts = append(texts, e.Text)
		}
	}
	want := []string{"Hello", "Hello there,", "Hello there, friend.", "Hello there, friend."}
	if strings.Join(texts, "|") != strings.Join(want, "|") {
		t.Fatalf("drafts %q, want %q (picture lines never show, even half-written)", texts, want)
	}
	if last := got[len(got)-1]; last.Active || last.Bot != "kai" {
		t.Errorf("the draft wasn't taken away at the end: %+v", last)
	}
}

func TestDraftsOff(t *testing.T) {
	svc, ctx := newService(t, writer("Hello", " there"))
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureStreaming: false}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi", Async: true}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	got := draftsOf(t, events, func(e Event) bool { return e.Type == "message" && e.Message.AuthorKind == KindBot })
	if len(got) != 0 {
		t.Fatalf("drafts while off: %+v", got)
	}
}

func TestDraftShown(t *testing.T) {
	svc, _ := newService(t, &scripted{})
	d := &draft{s: svc, bot: Bot{Name: "kai"}, auto: true}
	for in, want := range map[string]string{
		"PAS":                          "", // could still be "pass"
		"kai: Sure, here's one":        "Sure, here's one",
		"Look!\n**[ima":                "Look!",
		"Look!\n[video: a dog run":     "Look!",
		"Arrays start at [0":           "Arrays start at [0",
		"Done [image: a cat] and more": "Done  and more",
	} {
		if got := d.shown(in); got != want {
			t.Errorf("shown(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("é", draftMax)
	events, stop := svc.Subscribe("c")
	defer stop()
	d.convID = "c"
	d.update(long)
	e := <-events
	if !e.Cut || len(e.Text) > draftMax || !strings.HasPrefix(e.Text, "é") {
		t.Errorf("long draft: cut=%v len=%d starts %q", e.Cut, len(e.Text), e.Text[:2])
	}
}
