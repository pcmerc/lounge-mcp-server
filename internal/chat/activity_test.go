package chat

import (
	"testing"
)

func TestActivity(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	for _, u := range []User{{ID: "ann", DisplayName: "Ann Lee"}, {ID: "bo"}, {ID: "cy"}} {
		svc.Store().CreateUser(ctx, u)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}, {ID: "bo"}, {ID: "cy"}}})
	no := false
	root, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "plans?", Reply: &no})
	svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "hey @Ann Lee look", Reply: &no})
	svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "cy"}, Content: "sure", Thread: root.Message.ID, Reply: &no})
	svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "my own @ann thread reply", Thread: root.Message.ID, Reply: &no})
	svc.React(ctx, conv.ID, root.Message.ID, "bo", "🎉", true)
	svc.React(ctx, conv.ID, root.Message.ID, "ann", "🎉", true) // her own: nothing
	list, unread := svc.Activities("ann")
	if len(list) != 3 || unread != 3 {
		t.Fatalf("%d %d %+v", len(list), unread, list)
	}
	if list[0].Kind != ActReaction || list[1].Kind != ActThread || list[2].Kind != ActMention || list[1].Thread != root.Message.ID {
		t.Fatalf("%+v", list)
	}
	svc.React(ctx, conv.ID, root.Message.ID, "bo", "🎉", false)
	if list, _ := svc.Activities("ann"); len(list) != 2 {
		t.Fatalf("a taken-back reaction stayed: %+v", list)
	}
	svc.MarkActivitySeen(ctx, "ann")
	if svc.UnreadActivity("ann") != 0 {
		t.Fatal("still unread")
	}
	if l, _ := svc.Activities("bo"); len(l) != 0 {
		t.Fatalf("bo: %+v", l)
	}
	for i := 0; i < maxActivity+30; i++ {
		svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "@cy ping", Reply: &no})
	}
	if l, n := svc.Activities("cy"); len(l) > maxActivity || n > maxActivity+20 {
		t.Fatalf("kept %d", len(l))
	}
	svc.DeleteConversation(ctx, conv.ID)
	if l, _ := svc.Activities("ann"); len(l) != 0 {
		t.Fatal("activity outlived its conversation")
	}
}
