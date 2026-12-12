package chat

import (
	"testing"
	"time"
)

func TestSearchFilters(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}, {ID: "bo"}}})
	no := false
	root, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "the lease renewal is due", Reply: &no})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "lease questions for later", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "renewal lease signed", Thread: root.Message.ID, Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo"}, Content: "lunch?", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	q := func(text string, f SearchFilter) []string {
		hits, err := svc.SearchMessages(ctx, SearchQuery{Query: text, ConversationID: conv.ID, Filter: f})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range hits {
			out = append(out, m.Content)
		}
		return out
	}
	if got := q("lease", SearchFilter{FromKind: KindUser, FromID: "bo"}); len(got) != 2 {
		t.Fatalf("from bo: %v", got)
	}
	if got := q("lease", SearchFilter{Threads: "only"}); len(got) != 1 || got[0] != "renewal lease signed" {
		t.Fatalf("threads only: %v", got)
	}
	if got := q("lease", SearchFilter{Threads: "none"}); len(got) != 2 {
		t.Fatalf("not in threads: %v", got)
	}
	if got := q("", SearchFilter{FromKind: KindUser, FromID: "bo"}); len(got) != 3 || got[0] != "lunch?" {
		t.Fatalf("everything bo wrote, newest first: %v", got)
	}
	if got := q("lease", SearchFilter{After: time.Now().Add(time.Hour)}); len(got) != 0 {
		t.Fatalf("future: %v", got)
	}
	if got := q("lease", SearchFilter{Before: time.Now().Add(time.Hour), After: time.Now().Add(-time.Hour)}); len(got) != 3 {
		t.Fatalf("today: %v", got)
	}
	if got := q("lease", SearchFilter{HasFile: true}); len(got) != 0 {
		t.Fatalf("files: %v", got)
	}
}
