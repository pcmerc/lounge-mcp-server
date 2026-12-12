package chat

import (
	"strings"
	"testing"
	"time"
)

func TestValidEmoji(t *testing.T) {
	for _, ok := range []string{"👍", "👍🏽", "❤️", "😂", "🎉", "👨‍👩‍👧", "🇺🇸", "#️⃣", "1️⃣", "⭐", "✅", "☕", "🏴󠁧󠁢󠁳󠁣󠁴󠁿"} {
		if !ValidEmoji(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "a", "1", "hi👍", "👍 ", "<b>", "👍👍👍👍👍👍👍👍👍👍👍👍👍", "\u202e👍", "#"} {
		if ValidEmoji(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestReactions(t *testing.T) {
	svc, ctx, conv, events := redoSetup(t, counting(false))
	r, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"})
	reply := r.Replies[0]
	waitReply(t, events, "message")

	if _, err := svc.React(ctx, conv.ID, reply.ID, "ann", "hello", true); err == nil {
		t.Fatal("text accepted as a reaction")
	}
	list, err := svc.React(ctx, conv.ID, reply.ID, "ann", "😂", true)
	if err != nil || len(list) != 1 || list[0].Users[0] != "ann" {
		t.Fatalf("%+v %v", list, err)
	}
	// A live event with the new list.
	timeout := time.After(3 * time.Second)
	for got := false; !got; {
		select {
		case e := <-events:
			got = e.Type == ReactionsChanged && e.Message.ID == reply.ID
		case <-timeout:
			t.Fatal("no reactions event")
		}
	}
	if _, err := svc.React(ctx, conv.ID, reply.ID, "bo", "😂", true); err != nil {
		t.Fatalf("svc.React: %v", err)
	}
	if _, err := svc.React(ctx, conv.ID, reply.ID, "bo", "😂", true); err != nil {
		t.Fatalf("svc.React: %v", err)
	} // twice is once
	list, _ = svc.React(ctx, conv.ID, reply.ID, "bo", "👍", true)
	if len(list) != 2 || len(list[0].Users) != 2 || list[1].Emoji != "👍" {
		t.Fatalf("%+v", list)
	}
	// The text and its embedding didn't change.
	m, _ := svc.Store().GetMessage(ctx, conv.ID, reply.ID)
	if m.Content != reply.Content || len(ReactionsOf(m)) != 2 {
		t.Fatalf("%+v", m)
	}
	// Taking one off; the last one off removes the emoji.
	if _, err := svc.React(ctx, conv.ID, reply.ID, "ann", "😂", false); err != nil {
		t.Fatalf("svc.React: %v", err)
	}
	list, _ = svc.React(ctx, conv.ID, reply.ID, "bo", "👍", false)
	if len(list) != 1 || list[0].Emoji != "😂" || len(list[0].Users) != 1 || list[0].Users[0] != "bo" {
		t.Fatalf("%+v", list)
	}

	// The bot hears about it on its next turn.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "again"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	model := svc.models["fake"].(*scripted)
	if sys := model.last().Messages[0].Content; !strings.Contains(sys, "😂 from bo") || !strings.Contains(sys, `your reply "answer 1"`) {
		t.Fatalf("system prompt: %s", sys)
	}

	// Archived for everyone: no more reactions.
	if _, err := svc.React(ctx, conv.ID, "nope", "ann", "😂", true); err == nil {
		t.Fatal("reaction to a missing message")
	}
}
