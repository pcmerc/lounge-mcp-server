package chat

// Keyword alerts: someone chooses words or phrases, and a message with one
// of them, in a conversation they're in, shows up in their Mentions &
// replies (as "mentioned …"). Only conversations they can read, never
// encrypted ones (the server can't read those), never their own messages.

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	recAlerts      = "alerts" // user → words (JSON)
	ActKeyword     = "keyword"
	maxAlertWords  = 20
	maxAlertLength = 60
)

type alertIndex struct {
	mu    sync.Mutex
	built bool
	re    map[string]*regexp.Regexp // user → their words
}

var alerts alertIndex

// Alerts returns a person's words.
func (s *Service) Alerts(user string) []string {
	var out []string
	if v, ok := s.recGet(recAlerts, user); ok {
		_ = jsonUnmarshal(v, &out)
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// SaveAlerts sets a person's words.
func (s *Service) SaveAlerts(ctx context.Context, user string, words []string) ([]string, error) {
	var keep []string
	seen := map[string]bool{}
	for _, w := range words {
		w = strings.Join(strings.Fields(w), " ")
		if w == "" || seen[strings.ToLower(w)] {
			continue
		}
		if utf8.RuneCountInString(w) < 2 || utf8.RuneCountInString(w) > maxAlertLength {
			return nil, inputErr("each word or phrase is 2 to %d characters", maxAlertLength)
		}
		seen[strings.ToLower(w)] = true
		keep = append(keep, w)
	}
	if len(keep) > maxAlertWords {
		return nil, inputErr("up to %d words or phrases", maxAlertWords)
	}
	var err error
	if len(keep) == 0 {
		err = s.recDel(ctx, recAlerts, user)
		keep = []string{}
	} else {
		err = s.recPut(ctx, recAlerts, user, jsonString(keep))
	}
	alerts.mu.Lock()
	alerts.built = false
	alerts.mu.Unlock()
	return keep, err
}

// alertRegexps: everyone's words, compiled (rebuilt after a change).
func (s *Service) alertRegexps() map[string]*regexp.Regexp {
	alerts.mu.Lock()
	defer alerts.mu.Unlock()
	if alerts.built {
		return alerts.re
	}
	alerts.re = map[string]*regexp.Regexp{}
	for user := range s.recEntries(recAlerts, "") {
		words := s.Alerts(user)
		if len(words) == 0 {
			continue
		}
		parts := make([]string, len(words))
		for i, w := range words {
			parts[i] = regexp.QuoteMeta(w) // literal text only: nobody's pattern runs here
		}
		if re, err := regexp.Compile(`(?i)(?:^|[^\pL\pN])(?:` + strings.Join(parts, "|") + `)(?:$|[^\pL\pN])`); err == nil {
			alerts.re[user] = re
		}
	}
	alerts.built = true
	return alerts.re
}

// alertOnMessage tells the people whose words a new message has.
func (s *Service) alertOnMessage(ctx context.Context, m Message) {
	if m.Kind != MsgMessage || IsEncrypted(m) || m.Content == "" {
		return
	}
	res := s.alertRegexps()
	if len(res) == 0 {
		return
	}
	conv, err := s.store.GetConversation(ctx, m.ConversationID)
	if err != nil || s.EncryptedConversation(conv.ID) {
		return
	}
	text := SafeContent(m)
	for _, p := range conv.Participants {
		if p.Kind != KindUser || (m.AuthorKind == KindUser && p.ID == m.AuthorID) {
			continue
		}
		re := res[p.ID]
		if re == nil {
			continue
		}
		hit := re.FindString(text)
		if hit == "" || mentioned(m.Content, p.ID) { // (a mention already told them)
			continue
		}
		s.addActivity(ctx, p.ID, "kw-"+m.ID, Activity{Kind: ActKeyword, ConversationID: m.ConversationID, MessageID: m.ID, Thread: ThreadOf(m),
			ByKind: m.AuthorKind, ByID: m.AuthorID, ByName: labelOf(m), Excerpt: truncate(text, 200), Emoji: strings.TrimFunc(hit, func(r rune) bool { return !isWordRune(r) })})
	}
}

func isWordRune(r rune) bool {
	return r == ' ' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r > 127
}
