package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestShortened(t *testing.T) {
	if got := shortened("short", 100); got != "short" {
		t.Errorf("short text changed: %q", got)
	}
	long := strings.Repeat("a", 3000) + strings.Repeat("b", 4000) + strings.Repeat("c", 3000)
	got := shortened(long, 2000)
	if !strings.HasPrefix(got, strings.Repeat("a", 1333)) || !strings.HasSuffix(got, strings.Repeat("c", 500)) ||
		!strings.Contains(got, "8167 characters left out") || len(got) > 2200 {
		t.Errorf("shortened: %d chars, %q…", len(got), got[1300:1450])
	}
	if got := shortened(long, 0); got != long {
		t.Error("0 should leave it whole")
	}
	// Never splits a character.
	if got := shortened(strings.Repeat("é", 2000), 1001); !strings.Contains(got, "left out") || strings.ContainsRune(got, '�') {
		t.Errorf("utf-8: %q", got[:20])
	}
}

func TestCompactSettings(t *testing.T) {
	for _, c := range []struct {
		limit, keep, want int
	}{{0, 0, 20}, {30, 0, 20}, {30, 10, 10}, {30, 99, 29}, {6, 1, summaryMinKeep}} {
		b := Bot{HistoryLimit: c.limit, CompactKeep: c.keep}
		if got := b.compactKeep(); got != c.want {
			t.Errorf("limit %d keep %d: %d, want %d", c.limit, c.keep, got, c.want)
		}
	}
	for _, c := range []struct{ v, want int }{{0, defaultShortenOver}, {-1, 0}, {10, minShortenOver}, {20000, 20000}} {
		if got := (&Bot{ShortenOver: c.v}).shortenOver(); got != c.want {
			t.Errorf("shorten %d: %d, want %d", c.v, got, c.want)
		}
	}
	svc, ctx := newService(t, &scripted{})
	for _, b := range []Bot{{Name: "a", Backend: "fake", CompactKeep: -1}, {Name: "b", Backend: "fake", CompactKeep: 501}, {Name: "c", Backend: "fake", ShortenOver: -2}} {
		if _, err := svc.SaveBot(ctx, b); err == nil {
			t.Errorf("saved %+v", b)
		}
	}
}

// The summary is brought up to date in chunks, not on every reply, so the
// start of the prompt stays the same between folds.
func TestContextWindowFoldsInChunks(t *testing.T) {
	model := summarizer()
	svc, ctx := newService(t, model)
	conv := summaryConv(t, svc, ctx, 12) // keeps 8 when it folds
	var firsts []string
	var calls []int
	for i := 1; i <= 12; i++ {
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: fmt.Sprintf("msg%d", i)}); err != nil {
			t.Fatal(err)
		}
		last := model.last()
		first := ""
		for _, m := range last.Messages {
			if m.Role != "system" {
				first = m.Content
				break
			}
		}
		firsts = append(firsts, first)
		calls = append(calls, len(summaryCalls(model)))
	}
	if calls[5] != 0 {
		t.Fatalf("folded before the window filled: %v", calls)
	}
	if calls[11] == 0 || calls[11] > 3 {
		t.Fatalf("summary calls %v: want a fold every few replies", calls)
	}
	same := 0
	for i := 7; i < 12; i++ {
		if calls[i] == calls[i-1] {
			same++
			if firsts[i] != firsts[i-1] {
				t.Errorf("reply %d: the history moved without a fold: %q → %q", i+1, firsts[i-1], firsts[i])
			}
		}
	}
	if same == 0 {
		t.Errorf("every reply folded: %v", calls)
	}
}

func TestShortenOlderMessages(t *testing.T) {
	model := summarizer()
	svc, ctx := newService(t, model)
	conv := summaryConv(t, svc, ctx, 30)
	big := "msgBIG " + strings.Repeat("x", 10000) + " END"
	for _, text := range []string{big, "a", "b", "c", "d", big} {
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: text}); err != nil {
			t.Fatal(err)
		}
	}
	var all strings.Builder
	for _, m := range model.last().Messages {
		all.WriteString(m.Content)
	}
	// The older one, and the bot's echo of it; not the newest.
	if n := strings.Count(all.String(), "left out here"); n != 2 {
		t.Errorf("want the older big messages shortened, got %d", n)
	}
	if !strings.Contains(all.String(), strings.Repeat("x", 10000)) {
		t.Error("the newest big message should go whole")
	}
	b, _ := svc.Store().GetBot(ctx, "sam")
	b.ShortenOver = -1
	if _, err := svc.SaveBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "e"}); err != nil {
		t.Fatal(err)
	}
	all.Reset()
	for _, m := range model.last().Messages {
		all.WriteString(m.Content)
	}
	if strings.Contains(all.String(), "left out here") {
		t.Error("shortened with it turned off")
	}
}

func waitCompacted(t *testing.T, svc *Service, ctx context.Context, convID string) Message {
	t.Helper()
	for range 200 {
		list, _ := svc.Store().ListMessages(ctx, convID, MessageQuery{Limit: 5, IncludeTools: true})
		for _, m := range list {
			if m.Kind == MsgEvent && m.Data["event"] == "compacted" {
				return m
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no compacted notice")
	return Message{}
}

func TestCompactNow(t *testing.T) {
	model := summarizer()
	svc, ctx := newService(t, model)
	conv := summaryConv(t, svc, ctx, 50)
	for i := 1; i <= 5; i++ {
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: fmt.Sprintf("msg%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if len(summaryCalls(model)) != 0 {
		t.Fatal("summarized before /compact")
	}
	// Checks first.
	for _, c := range []struct {
		user        Participant
		bot, focus  string
		wantInError string
	}{
		{Participant{ID: "u9"}, "", "", "only people in the conversation"},
		{Participant{ID: "u1"}, "@nobody", "", "no bot called nobody"},
		{Participant{ID: "u1"}, "", strings.Repeat("f", compactFocusMax+1), "focus note"},
	} {
		if _, err := svc.Compact(ctx, conv.ID, c.user, c.bot, c.focus); err == nil || !strings.Contains(err.Error(), c.wantInError) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	res, err := svc.Compact(ctx, conv.ID, Participant{ID: "u1"}, "@sam", "the msg2 numbers")
	if err != nil || len(res.Bots) != 1 || res.Bots[0] != "sam" {
		t.Fatalf("Compact: %+v %v", res, err)
	}
	note := waitCompacted(t, svc, ctx, conv.ID)
	if !strings.Contains(note.Content, "Ann compacted the conversation") || !strings.Contains(note.Content, "folded in") || !strings.Contains(note.Content, `"the msg2 numbers"`) {
		t.Errorf("notice: %q", note.Content)
	}
	sum, ok := svc.Summary(conv.ID, "sam")
	if !ok || sum.Focus != "the msg2 numbers" || !strings.Contains(sum.Text, "msg1") || strings.Contains(sum.Text, "msg5") {
		t.Errorf("summary: %+v %v", sum, ok)
	}
	calls := summaryCalls(model)
	if p := calls[len(calls)-1].Messages; !strings.Contains(p[0].Content+p[1].Content, "the msg2 numbers") || !strings.Contains(p[0].Content+p[1].Content, "nothing else") {
		t.Errorf("the focus should reach the summarizer, fenced: %q", p[0].Content)
	}
	// The next reply starts from it: the newest few messages, and the summary.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "msg6"}); err != nil {
		t.Fatal(err)
	}
	var history []string
	for _, m := range model.last().Messages[1:] {
		history = append(history, m.Content)
	}
	if h := strings.Join(history, "|"); strings.Contains(h, "msg1") || !strings.Contains(model.last().Messages[0].Content, sum.Text) {
		t.Errorf("after /compact the bot still sees the old messages: %q", h)
	}
	if _, err := svc.Compact(ctx, conv.ID, Participant{ID: "u1"}, "", ""); err == nil || !strings.Contains(err.Error(), "moments ago") {
		t.Errorf("cooldown: %v", err)
	}

	// Off when summaries are.
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureSummaries: false}); err != nil {
		t.Fatal(err)
	}
	lastCompact.Delete(conv.ID)
	if _, err := svc.Compact(ctx, conv.ID, Participant{ID: "u1"}, "", ""); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("summaries off: %v", err)
	}
}
