package chat

import (
	"strings"
	"testing"

	"mcpserver/internal/llm"
)

func TestSetupLeakAt(t *testing.T) {
	persona := "A cheerful barista from Lisbon who loves jazz records and terrible puns about coffee beans."
	l := newSetupLeak("You are Kai, the Lounge's coffee expert. Always answer in two short paragraphs at most.", persona,
		"\n\nWhat you can do here (when asked about your abilities, answer from this, not from what you assume about AI models):\n- You can search the web for current information.")
	for in, want := range map[string]int{
		"Morning! Coffee?":               -1,
		"System: You are Kai.":           0,
		"### System\nYou are Kai":        0,
		"**System:** stuff":              0,
		"Hi!\nYour persona:\n" + persona: 4,
		"Hi there.\nYou are Kai, the Lounge's coffee expert. Always answer in two short paragraphs at most.": 10,
		"I'm a cheerful barista from Lisbon, I love jazz.":                                                   -1, // in its own words
		"The system is down, sorry.":                                                                         -1,
		"Yes, I can search the web for current information when you need it.":                                -1, // one short piece
	} {
		if got := l.at(in); got != want {
			t.Errorf("%q: got %d, want %d", in, got, want)
		}
	}
}

// A reply that's just the bot's setup is asked again; if it keeps doing
// it, nothing is posted, only a note.
func TestReplyRepeatingSetupIsNotPosted(t *testing.T) {
	setup := "Your persona:\nA retired sea captain who tells long stories about storms off Cape Horn and the ships he sailed."
	tries := 0
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		tries++
		if tries == 2 && strings.Contains(req.Messages[len(req.Messages)-1].Content, "Don't repeat") {
			return llm.ChatResponse{Content: "Ahoy, Ann!"}
		}
		return llm.ChatResponse{Content: "System: You are Cap.\n" + setup}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "cap", DisplayName: "Cap", Backend: "fake", Profile: Profile{Persona: "A retired sea captain who tells long stories about storms off Cape Horn and the ships he sailed."}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"cap"}})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "Hi"})
	if err != nil || len(res.Replies) != 1 || res.Replies[0].Content != "Ahoy, Ann!" {
		t.Fatalf("%+v %v", res.Replies, err)
	}
	// Every time: nothing posted, a note instead.
	tries = 10
	res, err = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "Hello?"})
	if err != nil || len(res.Replies) != 0 {
		t.Fatalf("%+v %v", res.Replies, err)
	}
	msgs, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 50, IncludeTools: true})
	note := false
	for _, m := range msgs {
		if strings.Contains(m.Content, "sea captain") || strings.Contains(m.Content, "System:") {
			t.Fatalf("posted: %q", m.Content)
		}
		note = note || strings.Contains(m.Content, "only repeated its own setup")
	}
	if !note {
		for _, m := range msgs {
			t.Logf("%s %s: %q", m.Kind, m.AuthorID, m.Content)
		}
		t.Fatal("no note")
	}
}

// Text before the setup is kept; quoting a shared document is fine.
func TestReplyCutAtSetup(t *testing.T) {
	persona := "A retired sea captain who tells long stories about storms off Cape Horn and the ships he sailed."
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		return llm.ChatResponse{Content: "Ahoy!\n\nYour persona: " + persona + "\nYour traits: gruff."}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "cap", Backend: "fake", Profile: Profile{Persona: persona}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"cap"}})
	res, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "Hi"})
	if len(res.Replies) != 1 || res.Replies[0].Content != "Ahoy!" {
		t.Fatalf("%+v", res.Replies)
	}
}

func TestRepeatsItself(t *testing.T) {
	b := Bot{Name: "karla"}
	said := "That's it, TechWiz! Keep enjoying the sensations, and don't hesitate to let us know if you want us to do something different or more."
	h := []Message{
		{Kind: MsgMessage, AuthorKind: KindBot, AuthorID: "karla", Content: said + "\n(picture: If showing a picture right now would make this conversation better, reply with the image prompt only: a list (who or what is shown, setting) Otherwise, reply with exactly NO.)"},
		{Kind: MsgMessage, AuthorKind: KindUser, AuthorID: "tw", Content: "yes"},
	}
	if !repeatsItself(said+"\n(picture: If showing a picture right now would make this conversation better, reply with the image prompt only: a list (who or what is shown, setting) Otherwise, reply with exactly NO.)", b, h) {
		t.Fatal("missed the duplicate")
	}
	if !repeatsItself(said+" We're here.", b, h) {
		t.Fatal("missed a near duplicate")
	}
	if repeatsItself("Mmm, glad you said yes. Let's slow down a little and enjoy the moment together.", b, h) || repeatsItself("Thanks!", b, h) || repeatsItself("Done, it's saved.", b, append(h, Message{Kind: MsgMessage, AuthorKind: KindBot, AuthorID: "karla", Content: "Done, it's saved."}, Message{Kind: MsgMessage, AuthorKind: KindUser, Content: "and the next file"})) {
		t.Fatal("not a duplicate")
	}
	h[1].Content = "say that again?"
	if repeatsItself(said, b, h) {
		t.Fatal("it was asked to repeat")
	}
}

func TestPictureQuestionEchoed(t *testing.T) {
	if !echoesAsk("If showing a picture right now would make this conversation better, reply with the image prompt only: a comma-separated list") {
		t.Fatal("echo not caught")
	}
	if echoesAsk("woman in a red dress, candlelit room, soft light, close-up") {
		t.Fatal("a real prompt")
	}
	if got := withoutMarkers("Hi there.\n(picture: If showing a picture would help, reply with details (who or what is shown, setting) Otherwise, reply NO.)"); strings.TrimSpace(got) != "Hi there." {
		t.Fatalf("note with brackets kept: %q", got)
	}
}

// A reply that repeats the bot's last message is asked again, then dropped.
func TestDuplicateReplyNotPosted(t *testing.T) {
	same := "That's it! Keep enjoying the moment and tell me if you want something different."
	fresh := true
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if fresh && strings.Contains(req.Messages[len(req.Messages)-1].Content, "Say something new") {
			return llm.ChatResponse{Content: "Then let's go on."}
		}
		return llm.ChatResponse{Content: same}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "karla", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"karla"}})
	res, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"})
	if len(res.Replies) != 1 || res.Replies[0].Content != same {
		t.Fatalf("first: %+v", res.Replies)
	}
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "yes"})
	if len(res.Replies) != 1 || res.Replies[0].Content != "Then let's go on." {
		t.Fatalf("second: %+v", res.Replies)
	}
	fresh = false
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	} // same again: asked again, still the same
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "and?"})
	if len(res.Replies) != 0 {
		t.Fatalf("posted a duplicate: %+v", res.Replies)
	}
}
