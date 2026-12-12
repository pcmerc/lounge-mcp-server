package chat

import (
	"errors"
	"testing"

	"mcpserver/internal/llm"
)

func TestDeleteUser(t *testing.T) {
	svc, ctx := newService(t, &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{Content: "hi"} }})
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.CreateUser(ctx, User{ID: "bob", DisplayName: "Bob"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "annbot", Backend: "fake", Owner: "ann"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	room, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann"}, {ID: "bob"}}})
	botChat, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "annbot"})
	people, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindUser, ID: "bob"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: room.ID, User: Participant{ID: "ann"}, Content: "bye all"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}

	res, err := svc.DeleteUser(ctx, "ann", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if res.LeftRooms != 1 || res.DeletedChats != 1 || res.BotsHandedOff != 1 {
		t.Fatalf("result %+v", res)
	}
	if _, err := svc.store.GetUser(ctx, "ann"); !errors.Is(err, ErrNotFound) {
		t.Fatal("account still there")
	}
	if _, err := svc.store.GetConversation(ctx, botChat.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("bot chat kept")
	}
	if _, err := svc.store.GetConversation(ctx, people.ID); err != nil {
		t.Fatal("bob lost his conversation with ann")
	}
	c, _ := svc.store.GetConversation(ctx, room.ID)
	if c.IsMember(KindUser, "ann") {
		t.Fatal("still in the room")
	}
	msgs, _ := svc.store.ListMessages(ctx, room.ID, MessageQuery{Limit: 10})
	if len(msgs) != 1 || msgs[0].AuthorName != "Ann" {
		t.Fatalf("her messages should stay: %+v", msgs)
	}
	if b, _ := svc.store.GetBot(ctx, "annbot"); b.Owner != "" {
		t.Fatal("bot still owned by a deleted account")
	}
	// The name stays retired.
	if _, err := svc.CreateUser(ctx, User{ID: "ann"}); !errors.Is(err, ErrExists) {
		t.Fatalf("re-created a deleted name: %v", err)
	}
	if _, err := svc.DeleteUser(ctx, "ann", "admin"); err == nil {
		t.Fatal("deleted twice")
	}
}

func TestFeatureSwitches(t *testing.T) {
	svc, ctx, _ := imageService(t, &scripted{})
	if !svc.FeatureOn(FeaturePictures) || !svc.FeatureOn(FeatureSignup) {
		t.Fatal("defaults should be on")
	}
	svc.SetFeatureDefault(FeatureSignup, false)
	if svc.FeatureOn(FeatureSignup) {
		t.Fatal("default not applied")
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{"teleport": true}); err == nil {
		t.Fatal("accepted an unknown setting")
	}
	states, err := svc.SetFeatures(ctx, map[string]bool{FeatureSignup: true, FeaturePictures: false, FeatureSuggestions: false})
	if err != nil {
		t.Fatal(err)
	}
	if !states[FeatureSignup] || states[FeaturePictures] {
		t.Fatalf("states %v", states)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}}})
	var ie *InputError
	if _, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "a fox"}); !errors.As(err, &ie) {
		t.Fatalf("picture made while switched off: %v", err)
	}
	if _, err := svc.DraftReply(ctx, DraftParams{ConversationID: conv.ID, UserID: "ann"}); !errors.As(err, &ie) {
		t.Fatalf("draft while switched off: %v", err)
	}
	// Bots stop drawing too: their markers are dropped quietly.
	if _, err := svc.SaveBot(ctx, Bot{Name: "pix", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	text, refs := svc.botImages(ctx, &conv, Bot{Name: "pix", ImageBackend: "studio", ImageMode: ImageInline}, "Look!\n[image: a red fox]")
	if text != "Look!" || len(refs) != 0 {
		t.Fatalf("got %q %v", text, refs)
	}
}
