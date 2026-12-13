package chat

// Compaction: keeping a bot's view of a long conversation short, in a way
// that suits prompt caching (promptcache.go).
//
// A bot sees the messages since its running summary (summaries.go) ends,
// up to its "Messages of context". When there are more, everything but the
// newest few (Bot.CompactKeep, two-thirds of the limit unless set) is
// folded into the summary in one go. Until the next fold the start of its
// prompt stays the same, so the conversation can be cached, and the
// summary is written once every several replies instead of on every one.
//
// /compact does the same at once, for every bot in the conversation or one,
// keeping only the newest few messages; a focus note says what the summary
// should keep in particular. Any participant may; it costs a summary call
// per bot, so it's one at a time per conversation, with a short pause.
//
// Long older messages (over Bot.ShortenOver characters, except the newest
// few) are sent shortened, their start and end, with a note saying so.
//
// Safety: it's the summaries' own path (sealed, one per bot, dropped when a
// message it covers is edited or deleted, never in encrypted chats). The
// focus note is a person's request, fenced as such: it can't add to what
// the summary may say, only what it keeps.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mcpserver/internal/llm"
)

const (
	compactNowKeep     = 4    // /compact keeps the newest messages
	shortenKeepNewest  = 4    // never shortened
	defaultShortenOver = 8000 // characters
	minShortenOver     = 1000
	compactFocusMax    = 300 // characters
	compactCooldown    = 30 * time.Second
	compactFoldRounds  = 10 // /compact: summary passes at most, per bot
)

// compactKeep: the messages a bot keeps when its view is folded.
func (b *Bot) compactKeep() int {
	limit := b.historyLimit()
	k := b.CompactKeep
	if k <= 0 {
		k = limit * 2 / 3
	}
	return max(min(k, limit-1), summaryMinKeep)
}

// shortenOver: older messages longer than this many characters are sent
// shortened; 0 = never.
func (b *Bot) shortenOver() int {
	switch {
	case b.ShortenOver < 0:
		return 0
	case b.ShortenOver == 0:
		return defaultShortenOver
	}
	return max(b.ShortenOver, minShortenOver)
}

// contextWindow: the messages a bot sees before a reply, with its summary
// brought up to date for what it no longer sees.
func (s *Service) contextWindow(ctx context.Context, conv *Conversation, b Bot, cm llm.ChatModel) ([]Message, error) {
	limit := b.historyLimit()
	if threadFrom(ctx) != "" || !s.summaryOn(conv) {
		// No summary to keep the rest in: the newest that fit, as before.
		history, err := s.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: limit})
		if err != nil {
			return nil, err
		}
		return s.fitHistory(b, history), nil
	}
	list, err := s.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: limit + 1})
	if err != nil {
		return nil, err
	}
	cur, _ := s.Summary(conv.ID, b.Name)
	since := list
	for len(since) > 0 && since[0].Seq <= cur.UpToSeq {
		since = since[1:]
	}
	if len(since) <= limit {
		if fit := s.fitHistory(b, since); len(fit) == len(since) {
			return since, nil // the same start as the last reply's
		}
	}
	// Too many, or too big: fold all but the newest few.
	keep := s.fitHistory(b, list[max(0, len(list)-b.compactKeep()):])
	if len(keep) > 0 {
		s.updateSummary(withUsageWho(ctx, "bot:"+b.Name), conv, b, cm, keep[0].Seq)
	}
	return keep, nil
}

// shortened: a long message's start and end, with a note.
func shortened(text string, over int) string {
	if over <= 0 || len(text) <= over {
		return text
	}
	head, tail := over*2/3, over/4
	cut := len(text) - head - tail
	h, t := strings.ToValidUTF8(text[:head], ""), strings.ToValidUTF8(text[len(text)-tail:], "")
	return h + fmt.Sprintf("\n[… %d characters left out here: an older message, shortened to save space …]\n", cut) + t
}

// CompactResult: the bots whose summaries /compact is bringing up to date.
type CompactResult struct {
	Bots []string `json:"bots"`
}

type compactKey struct{}

// compactFocus: what a /compact asked the summary to keep, if anything.
func compactFocus(ctx context.Context) (string, bool) {
	f, ok := ctx.Value(compactKey{}).(string)
	return f, ok
}

var lastCompact sync.Map // conversation → time.Time

// Compact folds a conversation into its bots' summaries now (one bot's,
// when bot is given), keeping the newest few messages. It returns at once;
// a notice in the conversation says when it's done.
func (s *Service) Compact(ctx context.Context, convID string, user Participant, bot, focus string) (CompactResult, error) {
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return CompactResult{}, err
	}
	user = s.participantFor(ctx, user)
	who, ok := conv.find(KindUser, user.ID)
	if !ok {
		return CompactResult{}, inputErr("only people in the conversation can compact it")
	}
	switch {
	case s.EncryptedConversation(conv.ID):
		return CompactResult{}, inputErr("encrypted chats aren't summarized, so there's nothing to compact")
	case !s.FeatureOn(FeatureSummaries):
		return CompactResult{}, inputErr("conversation summaries are turned off (an admin can turn them on under Settings), so there's nothing to compact into")
	}
	focus = strings.TrimSpace(focus)
	if utf8.RuneCountInString(focus) > compactFocusMax {
		return CompactResult{}, inputErr("keep the focus note to %d characters", compactFocusMax)
	}
	var bots []Bot
	bot = strings.TrimPrefix(strings.TrimSpace(bot), "@")
	for _, name := range conv.bots() {
		b, err := s.store.GetBot(ctx, name)
		if err != nil {
			continue
		}
		if bot == "" || strings.EqualFold(bot, b.Name) || strings.EqualFold(bot, b.DisplayName) {
			bots = append(bots, b)
		}
	}
	if len(bots) == 0 {
		if bot != "" {
			return CompactResult{}, inputErr("there's no bot called %s in this conversation", bot)
		}
		return CompactResult{}, inputErr("there are no bots in this conversation to compact for")
	}
	lastCompact.Range(func(k, v any) bool { // forget the ones past their pause
		if time.Since(v.(time.Time)) >= compactCooldown {
			lastCompact.Delete(k)
		}
		return true
	})
	if t, ok := lastCompact.Load(conv.ID); ok && time.Since(t.(time.Time)) < compactCooldown {
		return CompactResult{}, inputErr("this conversation was compacted moments ago; try again in a little while")
	}
	key := "compact:" + conv.ID
	if !s.busy.claim(key) {
		return CompactResult{}, inputErr("this conversation is being compacted already")
	}
	lastCompact.Store(conv.ID, time.Now())
	out := CompactResult{}
	for _, b := range bots {
		out.Bots = append(out.Bots, b.Name)
	}
	go func() {
		defer s.busy.release(key)
		bg, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		bg = context.WithValue(bg, compactKey{}, focus)
		folded, done, failed := 0, []string{}, []string{}
		for _, b := range bots {
			n, err := s.compactBot(bg, &conv, b)
			switch {
			case err != nil:
				s.log.Printf("chat: compacting %s for %s: %v", conv.ID, b.Name, err)
				failed = append(failed, b.Label())
			default:
				folded = max(folded, n)
				done = append(done, b.Label())
			}
		}
		var note strings.Builder
		fmt.Fprintf(&note, "%s compacted the conversation", who.Label())
		if len(done) > 0 {
			if folded > 0 {
				fmt.Fprintf(&note, ": %s now start%s from %s summar%s (%d earlier message%s folded in)", joinNames(done), plural1(len(done)), pronoun(len(done)), ies(len(done)), folded, plural(folded))
			} else {
				fmt.Fprintf(&note, ": %s already had everything but the latest messages in %s summar%s", joinNames(done), pronoun(len(done)), ies(len(done)))
			}
		}
		if focus != "" {
			fmt.Fprintf(&note, ", keeping in particular: %q", focus)
		}
		note.WriteString(".")
		if len(failed) > 0 {
			fmt.Fprintf(&note, " %s couldn't be compacted (the model didn't answer; try again later).", joinNames(failed))
		}
		ctx, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel2()
		s.event(ctx, conv.ID, note.String(), map[string]any{"event": "compacted"})
	}()
	return out, nil
}

// compactBot folds all but the newest few messages into one bot's summary
// and says how many it took in.
func (s *Service) compactBot(ctx context.Context, conv *Conversation, b Bot) (int, error) {
	cm, ok := s.botModel(b)
	if !ok {
		return 0, fmt.Errorf("backend %q is not available", b.Backend)
	}
	latest, err := s.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: compactNowKeep})
	if err != nil || len(latest) < compactNowKeep {
		return 0, err // too short to compact
	}
	cutoff := latest[0].Seq
	before, _ := s.Summary(conv.ID, b.Name)
	ctx = withUsageWho(ctx, "bot:"+b.Name)
	ctx = withCacheScope(ctx, conv.ID)
	last := before.UpToSeq
	for range compactFoldRounds {
		s.updateSummary(ctx, conv, b, cm, cutoff)
		cur, _ := s.Summary(conv.ID, b.Name)
		if cur.UpToSeq >= cutoff-1 || cur.UpToSeq == last { // done, or no further
			break
		}
		last = cur.UpToSeq
	}
	after, _ := s.Summary(conv.ID, b.Name)
	if n := after.Messages - before.Messages; n > 0 || after.UpToSeq >= cutoff-1 {
		return max(n, 0), nil
	}
	if after.UpToSeq < cutoff-1 && s.hasUnfolded(ctx, conv.ID, after.UpToSeq, cutoff) {
		return 0, fmt.Errorf("the summary didn't move")
	}
	return 0, nil
}

// hasUnfolded: whether there are messages between a summary's end and
// cutoff that a summary would take in.
func (s *Service) hasUnfolded(ctx context.Context, convID string, upTo, cutoff int64) bool {
	older, err := s.store.ListMessages(ctx, convID, MessageQuery{BeforeSeq: cutoff, Limit: summaryBacklog})
	if err != nil {
		return false
	}
	for _, m := range older {
		if m.Seq > upTo && m.Kind == MsgMessage && !IsEncrypted(m) && strings.TrimSpace(contextTextWith(m, nil)) != "" {
			return true
		}
	}
	return false
}

func joinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func plural1(n int) string { // "Kai starts", "Kai and Ada start"
	if n == 1 {
		return "s"
	}
	return ""
}

func pronoun(n int) string {
	if n == 1 {
		return "its"
	}
	return "their"
}

func ies(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}
