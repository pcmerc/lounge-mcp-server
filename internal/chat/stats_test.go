package chat

import "testing"

func TestStats(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}, {ID: "bo"}}, Bots: []string{"kai"}})
	no := false
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@kai hello"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	svc.NoteActive("cy")
	svc.NoteActive("cy")
	days := svc.Stats(7)
	if len(days) != 7 {
		t.Fatal(len(days))
	}
	today := days[6]
	if today.Messages != 2 || today.BotMessages != 1 || len(today.Users) != 2 || today.Convs[conv.ID] != 3 || today.Bots["kai"] != 1 {
		t.Fatalf("%+v", today)
	}
	// Written out, and read back by a fresh cache.
	if _, ok := svc.recGet(recStats, today.Day); !ok {
		t.Fatal("not saved")
	}
	svc.stats = statsState{}
	if again := svc.Stats(1)[0]; again.Messages != 2 || len(again.Users) != 2 {
		t.Fatalf("%+v", again)
	}
	if top := TopCounts(days, func(d DayStats) map[string]int { return d.Convs }, 5); len(top) != 1 || top[0].N != 3 {
		t.Fatalf("%v", top)
	}
}

// A deleted bot leaves the busiest bots (the day's totals stay).
func TestDeletedBotLeavesStats(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "zed", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}}, Bots: []string{"kai", "zed"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@kai @zed hello"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	svc.flushStats(true)
	if err := svc.Store().DeleteBot(ctx, "kai"); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		days := svc.Stats(7)
		top := TopCounts(days, func(d DayStats) map[string]int { return d.Bots }, 5)
		if len(top) != 1 || top[0].ID != "zed" || days[6].BotMessages != 2 {
			t.Fatalf("%s: top %v, day %+v", when, top, days[6])
		}
	}
	check("right away")
	svc.stats = statsState{} // as after a restart: read back from the records
	check("read back")
}
