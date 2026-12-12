package chat

import (
	"strings"
	"testing"
)

func TestDropUnverified(t *testing.T) {
	text := "See [the guide](https://real.example/guide) and [made up](https://made-up.example/x), or https://nowhere.example/y. Also https://search.example/z"
	status := map[string]string{
		"https://real.example/guide": LinkChecked,
		"https://made-up.example/x":  LinkBroken,
		"https://nowhere.example/y":  LinkUnchecked,
		"https://search.example/z":   LinkFromSearch,
	}
	out, kept := dropUnverified(text, status)
	if strings.Contains(out, "made-up.example") || strings.Contains(out, "nowhere.example") {
		t.Fatalf("kept a bad link: %s", out)
	}
	if !strings.Contains(out, "[the guide](https://real.example/guide)") || !strings.Contains(out, "https://search.example/z") || !strings.Contains(out, "made up") {
		t.Fatalf("lost a good link or a label: %s", out)
	}
	if !strings.Contains(out, "2 links left out") || len(kept) != 2 {
		t.Fatalf("%s %v", out, kept)
	}
	if same, _ := dropUnverified("no links here", nil); same != "no links here" {
		t.Fatal(same)
	}
}

func TestLibraryOnly(t *testing.T) {
	model := counting(false)
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.SaveBot(ctx, Bot{Name: "saul", Backend: "fake", LibraryOnly: true, Sources: SourcesStrict}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "x", Backend: "fake", Sources: "loose"}); err == nil {
		t.Fatal("odd sources setting accepted")
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"saul"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "What notice does a landlord need to give?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	sys := model.last().Messages[0].Content
	if !strings.Contains(sys, libraryOnlyEmpty) || !strings.Contains(sys, strictLinkInstructions) {
		t.Fatalf("instructions missing: %s", sys)
	}
	if _, err := svc.AddLibraryDocument(ctx, "saul", "Lease Guide.txt", "ann", []byte("A landlord must give thirty days notice before ending a month-to-month commercial tenancy.")); err != nil {
		t.Fatalf("svc.AddLibraryDocument: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "How much notice does a landlord give for a month-to-month tenancy?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	sys = model.last().Messages[0].Content
	if !strings.Contains(sys, "thirty days notice") || !strings.Contains(sys, libraryOnlyRule) {
		t.Fatalf("library rule missing: %s", sys)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "zebra quantum xylophone"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if sys = model.last().Messages[0].Content; !strings.Contains(sys, libraryOnlyNothing) {
		t.Fatalf("no-match rule missing: %s", sys)
	}
}
