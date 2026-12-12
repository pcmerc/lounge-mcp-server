package chat

// Replies that repeat the bot's setup. A bot's instructions, persona,
// traits and the notes the Lounge adds (what it can do, how group chats
// work…) reach its model as the system message. Some models, especially
// with a generic or missing chat template, take that as text to carry on
// and reply with it: "System: You are Kai… Your persona: …". That's never
// meant for the conversation, so a reply is cut where it starts doing that
// (while it's written, too), and if nothing is left it's asked once more,
// then dropped.
//
// What counts is the bot's own setup only: documents, files, notes it
// remembers and web sources are in the system message too, but quoting
// those is fine.

import (
	"context"
	"regexp"
	"strings"
)

// roleHeaderRe: a line that opens the system part of a prompt.
var roleHeaderRe = regexp.MustCompile(`(?i)^\s*(?:#{1,4}\s*|\*\*)?(?:system(?:\s+(?:prompt|message|instructions?))?|<<sys>>|<\|system\|>|\[system\]|your persona|your traits|what you can do here)\s*(?:\*\*)?\s*(?::|$|>|\()`)

// groupRule: how a bot behaves in a group conversation (buildContext).
const groupRule = "Messages from others start with the speaker's name. Reply as yourself, without a name prefix. " +
	"Write only your own single message, then stop: never write lines for anyone else or continue the conversation for them, since they write their own."

const (
	leakPiece = 20 // setup sentences shorter than this are too generic to tell
	leakRun   = 70 // this much copied (in lines next to each other) is a leak; or 3 pieces
)

// setupLeak finds the setup in s.
type setupLeak struct {
	pieces []string // normalized sentences of the setup, leakPiece or longer
}

func newSetupLeak(setup ...string) *setupLeak {
	l := &setupLeak{}
	seen := map[string]bool{}
	for _, part := range setup {
		for _, line := range strings.Split(part, "\n") {
			for _, sent := range splitSentences(line) {
				n := normLeak(sent)
				if len(n) >= leakPiece && !seen[n] {
					seen[n] = true
					l.pieces = append(l.pieces, n)
				}
			}
		}
	}
	return l
}

func splitSentences(line string) []string {
	var out []string
	start := 0
	for i := 0; i+1 < len(line); i++ {
		if (line[i] == '.' || line[i] == '!' || line[i] == '?' || line[i] == ':' || line[i] == ';') && line[i+1] == ' ' {
			out = append(out, line[start:i+1])
			start = i + 2
		}
	}
	return append(out, line[start:])
}

// normLeak: lower case, words only, single spaces.
func normLeak(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127 {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// at returns where in s the setup starts being repeated (byte offset at
// the start of a line), or -1.
func (l *setupLeak) at(s string) int {
	if l == nil {
		return -1
	}
	off := 0
	first := -1
	copied := 0 // characters copied since first
	pieces := 0
	for _, line := range strings.SplitAfter(s, "\n") {
		hit := false
		if roleHeaderRe.MatchString(line) {
			return off
		}
		n := normLeak(line)
		if len(n) >= leakPiece {
			whole := false
			for _, p := range l.pieces {
				if strings.Contains(p, n) { // the line is part of one sentence
					hit, whole, copied, pieces = true, true, copied+len(n), pieces+1
					break
				}
			}
			for _, p := range l.pieces {
				if !whole && strings.Contains(n, p) {
					hit, copied, pieces = true, copied+len(p), pieces+1
				}
			}
		}
		switch {
		case hit && first < 0:
			first = off
		case !hit && strings.TrimSpace(line) != "":
			first, copied, pieces = -1, 0, 0 // only lines next to each other count
		}
		if first >= 0 && (copied >= leakRun || pieces >= 3) {
			return first
		}
		off += len(line)
	}
	return -1
}

// cut returns s without the repeated setup, and whether there was any.
func (l *setupLeak) cut(s string) (string, bool) {
	i := l.at(s)
	if i < 0 {
		return s, false
	}
	return strings.TrimSpace(s[:i]), true
}

// setupParts: the parts of a bot's system message that are its setup
// (buildContext, plus the abilities note), not material it may quote.
func (s *Service) setupParts(ctx context.Context, conv *Conversation, b Bot, abilities string) []string {
	if conv.Kind == ConvConsole {
		return nil // the person wrote (or can read) the instructions: nothing to keep from them
	}
	parts := []string{b.SystemPrompt, b.Persona, b.Bio, strings.Join(b.Traits, ", "), b.Appearance, abilities,
		inlineInstructions, videoInstructions, videoRequestNote, s.lessonsContext(b), s.aboutOthers(ctx, conv, b)}
	if b.SystemPrompt == "" {
		parts = append(parts, "You are "+b.Label()+", a helpful assistant.")
	}
	if conv.Kind == ConvRoom && conv.Description != "" {
		parts = append(parts, conv.Description)
	}
	parts = append(parts, groupRule)
	if t, ok := autoTurnFrom(ctx); ok {
		parts = append(parts, t.instruction())
	}
	return parts
}

var askedAgainRe = regexp.MustCompile(`(?i)\b(?:repeat|again|say that|same thing|copy|once more)\b`)

// repeatsItself: the reply says again, word for word (or nearly), one of
// the bot's own recent messages. Weak models do this when they have
// nothing new to add.
func repeatsItself(text string, b Bot, history []Message) bool {
	n := normLeak(withoutMarkers(text))
	if len(n) < 60 {
		return false // "OK!", "Done, it's saved.": short replies may well repeat
	}
	for i := len(history) - 1; i >= 0; i-- { // unless asked to ("say that again")
		if m := history[i]; m.Kind == MsgMessage && m.AuthorKind == KindUser {
			if askedAgainRe.MatchString(m.Content) {
				return false
			}
			break
		}
	}
	seen := 0
	for i := len(history) - 1; i >= 0 && seen < 10; i-- {
		m := history[i]
		if m.Kind != MsgMessage || m.AuthorKind != KindBot || m.AuthorID != b.Name {
			continue
		}
		seen++
		o := normLeak(withoutMarkers(m.Content))
		if o == "" {
			continue
		}
		if o == n {
			return true
		}
		short, long := n, o
		if len(short) > len(long) {
			short, long = long, short
		}
		if len(short) >= 60 && len(short)*10 >= len(long)*8 && strings.Contains(long, short) {
			return true
		}
	}
	return false
}
