package chat

import (
	"testing"
	"time"
)

func TestModeratorsAndAutoDelete(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", CreatedBy: "ann", Users: []Participant{{ID: "ann"}, {ID: "bo"}, {ID: "cy"}}})
	if !svc.IsModerator(&conv, "ann") || svc.IsModerator(&conv, "bo") {
		t.Fatal("creator should moderate, others not")
	}
	if err := svc.SetModerator(ctx, conv.ID, "ann", "bo", true); err != nil {
		t.Fatal(err)
	}
	if !svc.IsModerator(&conv, "bo") || len(svc.Moderators(&conv)) != 1 {
		t.Fatal("bo isn't a moderator")
	}
	if svc.SetModerator(ctx, conv.ID, "ann", "zed", true) == nil {
		t.Fatal("a non-member made moderator")
	}
	if err := svc.Leave(ctx, conv.ID, KindUser, "bo", "bo"); err != nil {
		t.Fatalf("svc.Leave: %v", err)
	}
	conv, _ = svc.Store().GetConversation(ctx, conv.ID)
	if svc.IsModerator(&conv, "bo") || len(svc.Moderators(&conv)) != 0 {
		t.Fatal("still a moderator after leaving")
	}

	// Auto-delete: messages older than the period go, with their threads.
	no := false
	old, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "old news", Reply: &no})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "cy"}, Content: "old reply", Thread: old.Message.ID, Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	backdate(t, svc, conv.ID, 40*24*time.Hour)
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "fresh", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if svc.SetKeepDays(ctx, conv.ID, "ann", 12) == nil {
		t.Fatal("odd period accepted")
	}
	if err := svc.SetKeepDays(ctx, conv.ID, "ann", 30); err != nil || svc.KeepDays(conv.ID) != 30 {
		t.Fatal(err)
	}
	svc.SweepOld(ctx)
	msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{Limit: 100})
	for _, m := range msgs {
		if m.Content == "old news" || m.Content == "old reply" {
			t.Fatalf("%q survived", m.Content)
		}
	}
	found := false
	for _, m := range msgs {
		found = found || m.Content == "fresh"
	}
	if !found {
		t.Fatal("a fresh message was deleted")
	}
	if err := svc.SetKeepDays(ctx, conv.ID, "ann", 0); err != nil {
		t.Fatalf("svc.SetKeepDays: %v", err)
	}
	if svc.KeepDays(conv.ID) != 0 {
		t.Fatal("auto-delete still on")
	}
}

// backdate moves every message in a conversation back in time (MemStore).
func backdate(t *testing.T, svc *Service, convID string, d time.Duration) {
	ms, ok := svc.Store().(*MemStore)
	if !ok {
		t.Skip("needs the memory store")
	}
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for i := range ms.msgs[convID] {
		ms.msgs[convID][i].CreatedAt = ms.msgs[convID][i].CreatedAt.Add(-d)
	}
}
