package chat

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestRetentionAndHolds(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	for _, u := range []string{"ann", "bo"} {
		if _, err := svc.CreateUser(ctx, User{ID: u, DisplayName: u}); err != nil {
			t.Fatalf("svc.CreateUser: %v", err)
		}
	}
	no := false
	held, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "Deal", CreatedBy: "ann", Users: []Participant{{ID: "ann"}, {ID: "bo"}}})
	free, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "Chit-chat", CreatedBy: "ann", Users: []Participant{{ID: "ann"}}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: held.ID, User: Participant{ID: "ann"}, Content: "old terms", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: free.ID, User: Participant{ID: "ann"}, Content: "old gossip", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	backdate(t, svc, held.ID, 100*24*time.Hour)
	backdate(t, svc, free.ID, 100*24*time.Hour)

	if svc.SaveRetention(ctx, Retention{MessageDays: 12}) == nil {
		t.Fatal("an odd period was accepted")
	}
	if _, err := svc.PlaceHold(ctx, Hold{Name: "Smith v. Example", Kind: "conversation", Target: held.ID}, "ann"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveRetention(ctx, Retention{MessageDays: 30}); err != nil {
		t.Fatal(err)
	}
	svc.SweepOld(ctx)
	has := func(convID, text string) bool {
		msgs, _ := svc.Store().ListMessages(ctx, convID, MessageQuery{Limit: 100})
		for _, m := range msgs {
			if m.Content == text {
				return true
			}
		}
		return false
	}
	if has(free.ID, "old gossip") {
		t.Fatal("retention didn't apply")
	}
	if !has(held.ID, "old terms") {
		t.Fatal("retention deleted a held conversation's message")
	}

	// Deleting and editing under the hold: gone from view, kept in the archive.
	sent, _ := svc.Send(ctx, SendParams{ConversationID: held.ID, User: Participant{ID: "bo"}, Content: "first draft", Reply: &no})
	if _, _, err := svc.EditMessage(ctx, held.ID, sent.Message.ID, "bo", "second draft", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeleteMessage(ctx, held.ID, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	if has(held.ID, "second draft") {
		t.Fatal("the deleted message is still shown")
	}
	if svc.HoldArchiveCount()[held.ID] != 2 {
		t.Fatalf("archive: %v", svc.HoldArchiveCount())
	}
	if err := svc.DeleteConversation(ctx, held.ID); err != ErrHeld {
		t.Fatalf("deleting a held conversation: %v", err)
	}
	// A hold on a person keeps their account.
	ph, _ := svc.PlaceHold(ctx, Hold{Name: "Smith v. Example", Kind: "user", Target: "bo"}, "ann")
	if _, err := svc.DeleteUser(ctx, "bo", "ann"); err != ErrHeld {
		t.Fatalf("deleting a held person: %v", err)
	}
	// The export has the conversation and both kept versions.
	var buf bytes.Buffer
	holds := svc.Holds()
	var convHold Hold
	for _, h := range holds {
		if h.Kind == "conversation" {
			convHold = h
		}
	}
	if err := svc.ExportHold(ctx, convHold.ID, &buf); err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	var archive string
	names := []string{}
	for _, f := range zr.File {
		names = append(names, f.Name)
		if f.Name == "archive.json" {
			r, _ := f.Open()
			b, _ := io.ReadAll(r)
			archive = string(b)
		}
	}
	if !strings.Contains(archive, "first draft") || !strings.Contains(archive, "second draft") || !strings.Contains(strings.Join(names, " "), "transcript.md") {
		t.Fatalf("export: %v %s", names, archive)
	}
	// Released (both): the archive goes, and deleting works again.
	if _, err := svc.ReleaseHold(ctx, ph.ID); err != nil {
		t.Fatalf("svc.ReleaseHold: %v", err)
	}
	if svc.HoldArchiveCount()[held.ID] != 2 {
		t.Fatal("releasing one hold dropped what the other keeps")
	}
	if _, err := svc.ReleaseHold(ctx, convHold.ID); err != nil {
		t.Fatalf("svc.ReleaseHold: %v", err)
	}
	if n := svc.HoldArchiveCount()[held.ID]; n != 0 {
		t.Fatalf("archive left after release: %d", n)
	}
	if err := svc.DeleteConversation(ctx, held.ID); err != nil {
		t.Fatal(err)
	}
}
