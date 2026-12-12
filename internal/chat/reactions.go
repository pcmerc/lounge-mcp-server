package chat

// Reactions: people put emoji on messages (👍 ❤️ 😂 …). They live in the
// message's Data under "reactions" as {emoji: [user ids]}, in the order
// they were first used. Changes go out live as a "reactions" event.
//
// Bots see the reactions on their own recent replies, and 👍/👎 on a reply
// of a bot that learns from the conversation counts as a rating (once per
// person and reply).

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	ReactionsChanged = "reactions" // live event type
	maxReactionKinds = 20          // different emoji on one message
	maxReactionBytes = 32
)

// Reaction is one emoji on a message and who used it.
type Reaction struct {
	Emoji string   `json:"emoji"`
	Users []string `json:"users"`
}

// ValidEmoji accepts one emoji (with skin tones, joiners, flags or
// keycaps), nothing else: no letters, digits, spaces or markup.
func ValidEmoji(e string) bool {
	if e == "" || len(e) > maxReactionBytes || !utf8.ValidString(e) {
		return false
	}
	pictographic, n := false, 0
	for _, r := range e {
		n++
		switch {
		case r == 0x200D || r == 0xFE0F || r == 0xFE0E || r == 0x20E3: // joiner, variation selectors, keycap
		case r >= 0x1F3FB && r <= 0x1F3FF: // skin tones
		case r >= 0x1F1E6 && r <= 0x1F1FF: // flag letters
			pictographic = true
		case r >= 0xE0020 && r <= 0xE007F: // tag sequences (subdivision flags)
		case r == '#' || r == '*' || (r >= '0' && r <= '9'):
			// keycaps (#️⃣ 1️⃣): only with U+20E3, checked below
		case isPictographic(r):
			pictographic = true
		default:
			return false
		}
	}
	if !pictographic {
		return strings.ContainsRune(e, 0x20E3) && n <= 3
	}
	return n <= 12
}

func isPictographic(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF: // emoticons, symbols and pictographs, transport, supplemental
		return true
	case r >= 0x2600 && r <= 0x27BF: // miscellaneous symbols, dingbats
		return true
	case r >= 0x2190 && r <= 0x21FF, r >= 0x2300 && r <= 0x23FF, r >= 0x2B00 && r <= 0x2BFF, r >= 0x2900 && r <= 0x297F:
		return true // arrows, technical (⌚ ⏰), stars (⭐)
	case r == 0x00A9 || r == 0x00AE || r == 0x203C || r == 0x2049 || r == 0x2122 || r == 0x2139 || r == 0x24C2 || r == 0x3030 || r == 0x303D || r == 0x3297 || r == 0x3299:
		return true
	case r >= 0x25A0 && r <= 0x25FF: // ▶ ◀ ◻
		return true
	}
	return unicode.Is(unicode.So, r) && r > 0x2000
}

// ReactionsOf reads a message's reactions.
func ReactionsOf(m Message) []Reaction {
	raw, ok := m.Data["reactions"]
	if !ok {
		return nil
	}
	var out []Reaction
	switch v := raw.(type) {
	case []Reaction:
		return append([]Reaction(nil), v...)
	case []any: // after a JSON round trip
		for _, item := range v {
			mm, _ := item.(map[string]any)
			e, _ := mm["emoji"].(string)
			var users []string
			if us, ok := mm["users"].([]any); ok {
				for _, u := range us {
					if s, ok := u.(string); ok {
						users = append(users, s)
					}
				}
			}
			if e != "" && len(users) > 0 {
				out = append(out, Reaction{Emoji: e, Users: users})
			}
		}
	}
	return out
}

// reactLocks: one change at a time per conversation (a short lock of its
// own; the conversation's lock can be held while a bot replies).
type reactLocks struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

func (l *reactLocks) lock(id string) func() {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[string]*sync.Mutex{}
	}
	mu := l.m[id]
	if mu == nil {
		mu = &sync.Mutex{}
		l.m[id] = mu
	}
	l.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

var reactionLocks reactLocks

// React adds the user's emoji to a message, or takes it away (on=false).
// It returns the message's reactions afterwards.
func (s *Service) React(ctx context.Context, convID, msgID, userID, emoji string, on bool) ([]Reaction, error) {
	emoji = strings.TrimSpace(emoji)
	if !ValidEmoji(emoji) {
		return nil, inputErr("that isn't an emoji")
	}
	unlock := reactionLocks.lock(convID)
	defer unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	if err := writable(&conv); err != nil {
		return nil, err
	}
	m, err := s.store.GetMessage(ctx, convID, msgID)
	if err != nil {
		return nil, err
	}
	if m.Kind != MsgMessage {
		return nil, inputErr("you can only react to messages")
	}
	list := ReactionsOf(m)
	idx := -1
	for i, r := range list {
		if r.Emoji == emoji {
			idx = i
			break
		}
	}
	has := idx >= 0 && containsStr(list[idx].Users, userID)
	if has == on {
		return list, nil // nothing to change
	}
	if on {
		if idx < 0 {
			if len(list) >= maxReactionKinds {
				return nil, inputErr("this message has as many different reactions as it can take")
			}
			list = append(list, Reaction{Emoji: emoji})
			idx = len(list) - 1
		}
		list[idx].Users = append(list[idx].Users, userID)
	} else {
		users := list[idx].Users[:0:0]
		for _, u := range list[idx].Users {
			if u != userID {
				users = append(users, u)
			}
		}
		if len(users) == 0 {
			list = append(list[:idx], list[idx+1:]...)
		} else {
			list[idx].Users = users
		}
	}
	data := cloneData(m.Data)
	if data == nil {
		data = map[string]any{}
	}
	if len(list) == 0 {
		delete(data, "reactions")
	} else {
		data["reactions"] = list
	}
	rate := ""
	if on && m.AuthorKind == KindBot {
		switch emoji {
		case "👍", "👍🏻", "👍🏼", "👍🏽", "👍🏾", "👍🏿":
			rate = "up"
		case "👎", "👎🏻", "👎🏼", "👎🏽", "👎🏾", "👎🏿":
			rate = "down"
		}
		if rate != "" {
			mark := userID + ":" + rate
			rated, _ := data["rated_by"].([]any)
			for _, r := range rated {
				if r == mark {
					rate = "" // counted already
				}
			}
			if rate != "" {
				data["rated_by"] = append(rated, mark)
			}
		}
	}
	m.Data = data
	out, err := s.store.UpdateMessage(ctx, m)
	if err != nil {
		return nil, err
	}
	list = ReactionsOf(out)
	s.hub.Publish(Event{Type: ReactionsChanged, ConversationID: convID, Message: &out})
	s.activityOnReaction(ctx, out, userID, emoji, on)
	if rate != "" {
		go func() { // only if the bot learns here; otherwise it's just a reaction
			_ = s.RateReply(context.WithoutCancel(ctx), RateParams{ConversationID: convID, MessageID: msgID, UserID: userID, Rating: rate})
		}()
	}
	return list, nil
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// reactionsContext tells a bot how people reacted to its recent replies.
func (s *Service) reactionsContext(ctx context.Context, b Bot, history []Message) string {
	names := map[string]string{}
	nameOf := func(id string) string {
		if n, ok := names[id]; ok {
			return n
		}
		n := id
		if u, err := s.store.GetUser(ctx, id); err == nil && u.DisplayName != "" {
			n = u.DisplayName
		}
		names[id] = n
		return n
	}
	var lines []string
	for i := len(history) - 1; i >= 0 && len(lines) < 5; i-- {
		m := history[i]
		if m.AuthorKind != KindBot || m.AuthorID != b.Name {
			continue
		}
		rs := ReactionsOf(m)
		if len(rs) == 0 {
			continue
		}
		var parts []string
		for _, r := range rs {
			who := []string{}
			for j, u := range r.Users {
				if j == 3 {
					who = append(who, fmt.Sprintf("%d more", len(r.Users)-3))
					break
				}
				who = append(who, nameOf(u))
			}
			parts = append(parts, r.Emoji+" from "+strings.Join(who, ", "))
		}
		lines = append(lines, fmt.Sprintf("- your reply \"%s\": %s", truncate(strings.Join(strings.Fields(m.Content), " "), 80), strings.Join(parts, "; ")))
	}
	if len(lines) == 0 {
		return ""
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return "People reacted to some of your recent replies with emoji (take it into account; don't mention this note):\n" + strings.Join(lines, "\n")
}
