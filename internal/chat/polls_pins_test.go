package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/websearch"
)

func TestPolls(t *testing.T) {
	model := counting(false)
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake", Tools: []string{pollToolName}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}, {ID: "bo"}}, Bots: []string{"kai"}})
	if _, err := svc.CreatePoll(ctx, conv.ID, Participant{Kind: KindUser, ID: "ann"}, "Lunch?", []string{"Pizza"}, false); err == nil {
		t.Fatal("one answer accepted")
	}
	if _, err := svc.CreatePoll(ctx, conv.ID, Participant{Kind: KindUser, ID: "cy"}, "Lunch?", []string{"a", "b"}, false); err == nil {
		t.Fatal("outsider made a poll")
	}
	m, err := svc.CreatePoll(ctx, conv.ID, Participant{Kind: KindUser, ID: "ann"}, "Lunch?", []string{"Pizza", "Tacos", "pizza"}, false)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := PollOf(m)
	if len(p.Options) != 2 {
		t.Fatalf("%+v", p)
	}
	if _, err := svc.Vote(ctx, conv.ID, m.ID, "ann", []string{"o1", "o2"}); err == nil {
		t.Fatal("two answers on a one-answer poll")
	}
	if _, err := svc.Vote(ctx, conv.ID, m.ID, "ann", []string{"o1"}); err != nil {
		t.Fatalf("svc.Vote: %v", err)
	}
	if _, err := svc.Vote(ctx, conv.ID, m.ID, "bo", []string{"o1"}); err != nil {
		t.Fatalf("svc.Vote: %v", err)
	}
	p, _ = svc.Vote(ctx, conv.ID, m.ID, "bo", []string{"o2"}) // changes his mind
	if len(p.Options[0].Votes) != 1 || len(p.Options[1].Votes) != 1 {
		t.Fatalf("%+v", p)
	}
	if _, err := svc.Vote(ctx, conv.ID, m.ID, "cy", []string{"o1"}); err == nil {
		t.Fatal("outsider voted")
	}
	if _, err := svc.ClosePoll(ctx, conv.ID, m.ID, true); err != nil {
		t.Fatalf("svc.ClosePoll: %v", err)
	}
	if _, err := svc.Vote(ctx, conv.ID, m.ID, "ann", []string{"o2"}); err == nil {
		t.Fatal("voted on a closed poll")
	}
	// The bot sees the results, and has the poll tool.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@kai who won?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	req := model.last()
	all := ""
	for _, msg := range req.Messages {
		all += msg.Content + "\n"
	}
	if !strings.Contains(all, `[poll, closed: Lunch? — "Pizza": 1 (ann); "Tacos": 1 (bo)]`) {
		t.Fatalf("bot read: %s", all)
	}
	found := false
	for _, d := range req.Tools {
		found = found || d.Name == pollToolName
	}
	if !found {
		t.Fatal("no poll tool")
	}
	tool := &pollTool{svc: svc, bot: Bot{Name: "kai"}, conv: conv.ID}
	if _, err := tool.RunJSON(ctx, []byte(`{"question":"Friday or Monday?","options":["Friday","Monday"]}`)); err != nil {
		t.Fatal(err)
	}
}

func TestPinsAndSaved(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}}})
	r, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "the wifi password is on the fridge"})
	pins, err := svc.SetPinned(ctx, conv.ID, r.Message.ID, "ann", true)
	if err != nil || len(pins) != 1 || pins[0].Excerpt != "the wifi password is on the fridge" || pins[0].By != "ann" {
		t.Fatalf("%+v %v", pins, err)
	}
	if _, err := svc.SetPinned(ctx, conv.ID, r.Message.ID, "ann", true); err != nil {
		t.Fatalf("svc.SetPinned: %v", err)
	} // twice is once
	if len(svc.Pins(conv.ID)) != 1 {
		t.Fatal("pinned twice")
	}
	saved, _ := svc.SetSaved(ctx, "ann", conv.ID, r.Message.ID, true)
	if len(saved) != 1 || saved[0].ConversationID != conv.ID {
		t.Fatalf("%+v", saved)
	}
	// Deleting the message unpins it.
	if _, err := svc.DeleteMessage(ctx, conv.ID, r.Message.ID); err != nil {
		t.Fatal(err)
	}
	if len(svc.Pins(conv.ID)) != 0 {
		t.Fatal("still pinned")
	}
}

func TestLinkPreview(t *testing.T) {
	old, oldImg := fetchPreview, fetchPreviewImage
	defer func() { fetchPreview, fetchPreviewImage = old, oldImg }()
	fetched := ""
	fetchPreview = func(_ context.Context, u string) (websearch.Preview, error) {
		fetched = u
		return websearch.Preview{URL: u, Title: "Tide tables", Description: "Today's tides", Site: "tides.example"}, nil
	}
	svc, ctx := newService(t, counting(false))
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()
	r, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "look (https://tides.example/today)."})
	timeout := time.After(3 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type == PreviewAdded {
				p, ok := PreviewOf(*e.Message)
				if !ok || p.Title != "Tide tables" || e.Message.ID != r.Message.ID || fetched != "https://tides.example/today" {
					t.Fatalf("%+v %q", p, fetched)
				}
				return
			}
		case <-timeout:
			t.Fatal("no preview")
		}
	}
}
