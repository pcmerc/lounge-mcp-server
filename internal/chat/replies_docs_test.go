package chat

import (
	"os"
	"strings"
	"testing"
)

func TestReplies(t *testing.T) {
	model := counting(false)
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "lee", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann"}}, Bots: []string{"kai", "lee"}})
	r, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@lee tell me a fact about owls"})
	if err != nil || len(r.Replies) != 1 || r.Replies[0].AuthorID != "lee" {
		t.Fatalf("%+v %v", r, err)
	}
	fact := r.Replies[0]
	// Answering lee's message, with no @mention: lee replies (two bots are here).
	r, err = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "say more", ReplyTo: fact.ID})
	if err != nil || len(r.Replies) != 1 || r.Replies[0].AuthorID != "lee" {
		t.Fatalf("reply went to %+v (%v, note %q)", r.Replies, err, r.Note)
	}
	ref, ok := ReplyOf(r.Message)
	if !ok || ref.ID != fact.ID || ref.AuthorID != "lee" || ref.Excerpt != fact.Content {
		t.Fatalf("%+v", ref)
	}
	if got := lastUser(model.last()); !strings.Contains(got, `(replying to you: "`+fact.Content+`")`) {
		t.Fatalf("the bot read %q", got)
	}
	// An @mention still wins.
	r, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@kai what do you think?", ReplyTo: fact.ID})
	if len(r.Replies) != 1 || r.Replies[0].AuthorID != "kai" {
		t.Fatalf("%+v", r.Replies)
	}
	// Only messages in this conversation.
	other, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "o", Users: []Participant{{ID: "ann"}}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: other.ID, User: Participant{ID: "ann"}, Content: "x", ReplyTo: fact.ID}); err == nil {
		t.Fatal("replied across conversations")
	}
}

func TestDocuments(t *testing.T) {
	model := counting(false)
	svc, m := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}})

	pdf, _ := os.ReadFile("../docs/testdata/simple.pdf")
	d, err := svc.SaveDocument(ctx, conv.ID, "policy.pdf", pdf, true)
	if err != nil || d.Kind != "pdf" || d.Pages != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := svc.SaveDocument(ctx, conv.ID, "x.exe", []byte("MZ\x00\x00"), true); err == nil {
		t.Fatal("binary saved")
	}
	r, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "How long do I have to return things?", Docs: []DocRef{d}})
	if err != nil || len(DocsOf(r.Message)) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	req := model.last()
	if sys := req.Messages[0].Content; !strings.Contains(sys, "=== policy.pdf (shared by ann) ===") || !strings.Contains(sys, "within 30 days") {
		t.Fatalf("system: %s", sys)
	}
	if !strings.Contains(lastUser(req), "[shared a document: policy.pdf]") {
		t.Fatalf("user: %s", lastUser(req))
	}
	if p, kind, err := svc.DocumentFile(conv.ID, d.ID); err != nil || kind != "pdf" || !strings.HasSuffix(p, ".pdf") {
		t.Fatalf("%s %s %v", p, kind, err)
	}
	if _, _, err := svc.DocumentFile(conv.ID, "../../etc/passwd"); err == nil {
		t.Fatal("path escaped")
	}

	// A library: only the matching passage, with its document and page.
	long := strings.Repeat("General remarks about the company picnic and parking. ", 80) +
		"Warranty claims must be filed within ninety days of purchase. " + strings.Repeat("More about the office plants. ", 60)
	ref, err := svc.AddLibraryDocument(ctx, "kai", "handbook.txt", "ann", []byte(long))
	if err != nil || len(svc.Library("kai")) != 1 {
		t.Fatalf("%+v %v", ref, err)
	}
	if _, err := svc.AddLibraryDocument(ctx, "nobody", "x.txt", "ann", []byte("x")); err == nil {
		t.Fatal("library for a missing bot")
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "When do warranty claims have to be filed?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	sys := model.last().Messages[0].Content
	if !strings.Contains(sys, "From your reference library (handbook.txt)") || !strings.Contains(sys, "within ninety days of purchase") ||
		strings.Count(sys, "office plants") > 25 {
		t.Fatalf("library context: %s", sys)
	}
	if err := svc.RemoveLibraryDocument(ctx, "kai", ref.ID); err != nil || len(svc.Library("kai")) != 0 {
		t.Fatal(err)
	}
	if _, err := m.DocText("library/kai", ref.ID); err == nil {
		t.Fatal("library file left behind")
	}
}
