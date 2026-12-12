package chat

import (
	"strings"
	"testing"
	"time"
)

func TestThreads(t *testing.T) {
	model := counting(false)
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}, {ID: "bo"}}, Bots: []string{"kai"}})
	no := false
	root, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "plans for friday?", Reply: &no})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "main timeline chatter", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}

	// A reply in the thread, and the bot's answer goes there too.
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "@kai pizza or tacos?", Thread: root.Message.ID})
	if err != nil || len(res.Replies) != 1 {
		t.Fatal(err, res.Replies)
	}
	if ThreadOf(res.Message) != root.Message.ID || ThreadOf(res.Replies[0]) != root.Message.ID {
		t.Fatalf("not in the thread: %v %v", res.Message.Data, res.Replies[0].Data)
	}
	// The bot read the thread, not the main timeline after the root.
	all := ""
	for _, m := range model.last().Messages {
		all += m.Content + "\n"
	}
	if !strings.Contains(all, "plans for friday?") || strings.Contains(all, "main timeline chatter") {
		t.Fatalf("bot read: %s", all)
	}
	// Replying to a reply in the thread lands in the same thread.
	r2, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "tacos", Thread: res.Message.ID, Reply: &no})
	if ThreadOf(r2.Message) != root.Message.ID {
		t.Fatal("a reply to a thread reply started another thread")
	}
	got, _ := svc.Store().GetMessage(ctx, conv.ID, root.Message.ID)
	info, ok := ThreadInfoOf(got)
	if !ok || info.Count != 3 || len(info.People) != 3 {
		t.Fatalf("summary %+v", info)
	}
	r, replies, err := svc.Thread(ctx, conv.ID, res.Message.ID)
	if err != nil || r.ID != root.Message.ID || len(replies) != 3 {
		t.Fatal(err, len(replies))
	}
	// A bot answering in the main timeline doesn't read the thread.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@kai hello"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	all = ""
	for _, m := range model.last().Messages {
		all += m.Content + "\n"
	}
	if strings.Contains(all, "pizza or tacos") {
		t.Fatalf("main reply read the thread: %s", all)
	}
	// Trying again in a thread stays in it.
	events, cancel := svc.Subscribe(conv.ID)
	defer cancel()
	if _, err := svc.Regenerate(ctx, conv.ID, res.Replies[0].ID); err == nil {
		t.Fatal("regenerated a reply that isn't the thread's latest")
	}
	if _, err := svc.DeleteMessage(ctx, conv.ID, r2.Message.ID); err != nil {
		t.Fatalf("svc.DeleteMessage: %v", err)
	}
	if _, err := svc.Regenerate(ctx, conv.ID, res.Replies[0].ID); err != nil {
		t.Fatal(err)
	}
	e := waitReply(t, events, "message")
	if ThreadOf(*e.Message) != root.Message.ID {
		t.Fatal("the new answer left the thread")
	}
	// Deleting the root takes the thread with it.
	ids, err := svc.DeleteMessage(ctx, conv.ID, root.Message.ID)
	if err != nil || len(ids) < 3 {
		t.Fatal(err, ids)
	}
	if _, _, err := svc.Thread(ctx, conv.ID, root.Message.ID); err == nil {
		t.Fatal("thread of a deleted message")
	}
}

func TestMutesAndReads(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	if err := svc.SetMute(ctx, "ann", "c1", true, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMute(ctx, "ann", "c2", true, 0); err != nil {
		t.Fatalf("svc.SetMute: %v", err)
	}
	if err := svc.SetMute(ctx, "ann", "c3", true, time.Nanosecond); err != nil {
		t.Fatalf("svc.SetMute: %v", err)
	}
	time.Sleep(time.Millisecond)
	if !svc.Muted("ann", "c1") || !svc.Muted("ann", "c2") || svc.Muted("ann", "c3") || svc.Muted("bo", "c1") {
		t.Fatal("muted wrong")
	}
	if m := svc.Mutes("ann"); len(m) != 2 || m["c2"] != "" {
		t.Fatalf("%v", m)
	}
	if err := svc.SetMute(ctx, "ann", "c2", false, 0); err != nil {
		t.Fatalf("svc.SetMute: %v", err)
	}
	if svc.Muted("ann", "c2") {
		t.Fatal("still muted")
	}
	if svc.SetMute(ctx, "ann", "c2", true, 400*24*time.Hour) == nil {
		t.Fatal("muted for over a year")
	}

	events, cancel := svc.Subscribe("c1")
	defer cancel()
	if err := svc.MarkRead(ctx, "c1", "ann", 5); err != nil {
		t.Fatalf("svc.MarkRead: %v", err)
	}
	if err := svc.MarkRead(ctx, "c1", "ann", 3); err != nil {
		t.Fatalf("svc.MarkRead: %v", err)
	} // never backwards
	if err := svc.MarkRead(ctx, "c1", "bo", 4); err != nil {
		t.Fatalf("svc.MarkRead: %v", err)
	}
	if r := svc.Reads("c1"); r["ann"].Seq != 5 || r["bo"].Seq != 4 {
		t.Fatalf("%v", r)
	}
	if e := <-events; e.Type != ReadMoved || e.User != "ann" || e.Seq != 5 {
		t.Fatalf("%+v", e)
	}
	if err := svc.SetPrivate(ctx, "bo", true); err != nil {
		t.Fatalf("svc.SetPrivate: %v", err)
	}
	if err := svc.MarkRead(ctx, "c1", "bo", 9); err != nil {
		t.Fatalf("svc.MarkRead: %v", err)
	}
	if r := svc.Reads("c1"); len(r) != 1 || !svc.Private("bo") {
		t.Fatalf("private reads shown: %v", r)
	}
	if err := svc.SetPrivate(ctx, "bo", false); err != nil {
		t.Fatalf("svc.SetPrivate: %v", err)
	}
	if r := svc.Reads("c1"); len(r) != 1 {
		t.Fatalf("forgotten reads came back: %v", r)
	}
}
