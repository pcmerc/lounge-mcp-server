package chat

// Trying again: another answer from a bot (the earlier ones are kept with
// it, to look back at), editing your own message (and asking the bots that
// answered it again), and continuing a reply the model cut short.
//
// All of them work on the end of the conversation only: a reply further
// back has been answered and talked about since, so redoing it there would
// change what everyone after it was answering.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mcpserver/internal/llm"
)

// MessageEdited is the live event for a message whose text changed.
const MessageEdited = "edited"

const (
	maxVersions         = 10 // earlier answers kept with a reply
	continueInstruction = "Your last message was cut off because it got too long. Continue it from exactly where it stopped, without repeating anything or adding a preamble."
)

// turnMode says how the next bot turn is special.
type turnMode struct {
	versions []any    // the replies it replaces, oldest first
	cont     *Message // the reply to continue
}

type turnModeKey struct{}

func withTurnMode(ctx context.Context, m turnMode) context.Context {
	return context.WithValue(ctx, turnModeKey{}, m)
}

func turnModeFrom(ctx context.Context) turnMode {
	m, _ := ctx.Value(turnModeKey{}).(turnMode)
	return m
}

// tail lists the conversation's last messages (tools included), oldest
// first, after skipping notices at the very end.
func (s *Service) tail(ctx context.Context, convID string, n int) ([]Message, error) {
	ms, err := s.store.ListMessages(ctx, convID, MessageQuery{Limit: n, IncludeTools: true})
	if err != nil {
		return nil, err
	}
	for len(ms) > 0 && ms[len(ms)-1].Kind == MsgEvent {
		ms = ms[:len(ms)-1]
	}
	return ms, nil
}

// sameThread keeps the messages in one thread ("" for the main timeline).
func sameThread(ms []Message, thread string) []Message {
	out := ms[:0:0]
	for _, m := range ms {
		if ThreadOf(m) == thread || (thread != "" && m.ID == thread) {
			out = append(out, m)
		}
	}
	return out
}

// latestReply checks that msgID is a bot's reply at the end of the
// conversation.
func (s *Service) latestReply(ctx context.Context, conv *Conversation, msgID string) (Message, Bot, error) {
	if err := writable(conv); err != nil {
		return Message{}, Bot{}, err
	}
	m, err := s.store.GetMessage(ctx, conv.ID, msgID)
	if err != nil {
		return Message{}, Bot{}, err
	}
	if m.AuthorKind != KindBot || m.Kind != MsgMessage {
		return Message{}, Bot{}, inputErr("only a bot's reply can be tried again")
	}
	ms, err := s.tail(ctx, conv.ID, 60)
	if err != nil {
		return Message{}, Bot{}, err
	}
	ms = sameThread(ms, ThreadOf(m)) // in a thread, the latest of the thread
	if len(ms) == 0 || ms[len(ms)-1].ID != m.ID {
		return Message{}, Bot{}, inputErr("only the latest reply can be tried again (the conversation has moved on)")
	}
	if s.replying(conv.ID) {
		return Message{}, Bot{}, inputErr("wait until the replies in progress are done")
	}
	b, err := s.botIn(ctx, conv, m.AuthorID)
	if err != nil {
		var ie *InputError
		if conv.Kind == ConvConsole && errors.As(err, &ie) {
			return Message{}, Bot{}, err
		}
		return Message{}, Bot{}, inputErr("%s isn't available any more", labelOf(m))
	}
	if !botAllowed(ctx, &b) {
		return Message{}, Bot{}, inputErr("%s isn't shared with you", b.Label())
	}
	return m, b, nil
}

// replying reports whether a bot is answering in a conversation now.
func (s *Service) replying(convID string) bool {
	set := s.runs()
	set.mu.Lock()
	defer set.mu.Unlock()
	for r := range set.m {
		if r.conv == convID && (r.kind == runReply || r.kind == runBatch) {
			return true
		}
	}
	return false
}

// versionOf is a reply as kept among a newer one's earlier versions.
func versionOf(m Message) map[string]any {
	v := map[string]any{"content": m.Content, "created_at": m.CreatedAt}
	if model, ok := m.Data["model"].(string); ok && model != "" {
		v["model"] = model
	}
	return v
}

// Regenerate replaces the latest reply with a new answer from the same bot.
// The old one is kept among the new reply's versions (its text only: its
// pictures go). The new answer comes in the background, like a reply.
func (s *Service) Regenerate(ctx context.Context, convID, msgID string) (Bot, error) {
	unlock := s.locks.lock(convID)
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		unlock()
		return Bot{}, err
	}
	m, b, err := s.latestReply(ctx, &conv, msgID)
	if err != nil {
		unlock()
		return Bot{}, err
	}
	var versions []any
	if old, ok := m.Data["versions"].([]any); ok {
		versions = append(versions, old...)
	}
	versions = append(versions, versionOf(m))
	if len(versions) > maxVersions {
		versions = versions[len(versions)-maxVersions:]
	}
	if _, err := s.DeleteMessage(ctx, convID, msgID); err != nil {
		unlock()
		return Bot{}, err
	}
	s.typing(convID, b, true)
	unlock()
	go s.replyInBackground(convID, []Bot{b}, untrusted(ctx), func(c context.Context) context.Context {
		return withTurnMode(c, turnMode{versions: versions})
	}, inThread(ThreadOf(m)))
	return b, nil
}

// ContinueReply asks the bot to carry on with its latest reply, which was
// cut short; what it writes is added to the same message.
func (s *Service) ContinueReply(ctx context.Context, convID, msgID string) (Bot, error) {
	unlock := s.locks.lock(convID)
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		unlock()
		return Bot{}, err
	}
	m, b, err := s.latestReply(ctx, &conv, msgID)
	unlock()
	if err != nil {
		return Bot{}, err
	}
	s.typing(convID, b, true)
	go s.replyInBackground(convID, []Bot{b}, untrusted(ctx), func(c context.Context) context.Context {
		return withTurnMode(c, turnMode{cont: &m})
	}, inThread(ThreadOf(m)))
	return b, nil
}

// EditMessage changes the text of someone's own message. With reask, the
// bots' replies after it are taken away and the same bots answer again
// (only for the latest message, when nothing but those replies came after).
func (s *Service) EditMessage(ctx context.Context, convID, msgID, userID, content string, reask bool) (Message, []Bot, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return Message{}, nil, inputErr("the message can't be empty (delete it instead)")
	}
	if len(content) > maxContentLen {
		return Message{}, nil, inputErr("content longer than %d bytes", maxContentLen)
	}
	unlock := s.locks.lock(convID)
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		unlock()
		return Message{}, nil, err
	}
	if err := writable(&conv); err != nil {
		unlock()
		return Message{}, nil, err
	}
	m, err := s.store.GetMessage(ctx, convID, msgID)
	if err != nil {
		unlock()
		return Message{}, nil, err
	}
	if IsEncrypted(m) {
		unlock()
		return Message{}, nil, inputErr("encrypted messages can't be edited")
	}
	if _, ok := PollOf(m); ok {
		unlock()
		return Message{}, nil, inputErr("polls can't be edited")
	}
	if m.AuthorKind != KindUser || m.AuthorID != userID || m.Kind != MsgMessage {
		unlock()
		return Message{}, nil, inputErr("you can only edit your own messages")
	}
	if autoReplied(m) {
		unlock()
		return Message{}, nil, inputErr("this was written for you automatically; delete it instead")
	}
	// What came after: for asking again, only bots' replies to it.
	var redo []Bot
	var gone []Message
	if reask {
		if s.replying(convID) {
			unlock()
			return Message{}, nil, inputErr("wait until the replies in progress are done")
		}
		after, err := s.store.ListMessages(ctx, convID, MessageQuery{AfterSeq: m.Seq, Limit: 200, IncludeTools: true})
		if err != nil {
			unlock()
			return Message{}, nil, err
		}
		after = sameThread(after, ThreadOf(m))
		seen := map[string]bool{}
		for _, a := range after {
			switch {
			case a.Kind == MsgEvent:
			case a.AuthorKind == KindBot:
				if a.Kind == MsgMessage {
					gone = append(gone, a)
					if !seen[a.AuthorID] {
						seen[a.AuthorID] = true
						if b, err := s.botIn(ctx, &conv, a.AuthorID); err == nil && botAllowed(ctx, &b) {
							redo = append(redo, b)
						}
					}
				}
			default:
				unlock()
				return Message{}, nil, inputErr("others have written since; save the edit without asking again")
			}
		}
	}
	if m.Data == nil {
		m.Data = map[string]any{}
	}
	if _, ok := m.Data["original"]; !ok {
		m.Data["original"] = m.Content
	}
	if s.messageHeld(ctx, convID, m) { // a legal hold keeps every version (datacontrols.go)
		s.archiveMessage(ctx, m, "edited")
	}
	m.Data["edited_at"] = time.Now().UTC()
	m.Content = content
	updated, err := s.updateMessage(ctx, m)
	if err != nil {
		unlock()
		return Message{}, nil, err
	}
	s.summariesTouched(ctx, convID, m.Seq) // nor the words before an edit
	for _, g := range gone {
		_, _ = s.DeleteMessage(ctx, convID, g.ID) // with its tool calls and pictures
	}
	if len(redo) == 0 {
		unlock()
		return updated, nil, nil
	}
	for _, b := range redo {
		s.typing(convID, b, true)
	}
	unlock()
	go s.replyInBackground(convID, redo, untrusted(ctx), inThread(ThreadOf(m)))
	return updated, redo, nil
}

// updateMessage stores a changed message and tells the people watching.
func (s *Service) updateMessage(ctx context.Context, m Message) (Message, error) {
	out, err := s.store.UpdateMessage(ctx, m)
	if err == nil {
		s.hub.Publish(Event{Type: MessageEdited, ConversationID: out.ConversationID, Message: &out})
	}
	return out, err
}

// continued adds a continuation to a reply's text: straight on when it was
// cut mid-word, with a space between words otherwise.
func continued(prev, more string) string {
	if more == "" {
		return prev
	}
	if prev == "" {
		return more
	}
	last, _ := utf8.DecodeLastRuneInString(prev)
	first, _ := utf8.DecodeRuneInString(more)
	switch {
	case unicode.IsSpace(last) || unicode.IsSpace(first) || unicode.IsPunct(first):
		return prev + more
	case unicode.IsLetter(last) && unicode.IsLower(first):
		return prev + more // the middle of a word
	}
	return prev + " " + more
}

// continueWith adds a continuation to the reply it continues.
func (s *Service) continueWith(ctx context.Context, m Message, text string, pictures []ImageRef, resp llm.ChatResponse) (Message, error) {
	if m.Data == nil {
		m.Data = map[string]any{}
	}
	m.Content = continued(m.Content, text)
	delete(m.Data, "cut_short")
	if resp.CutShort() {
		m.Data["cut_short"] = true
	}
	if len(pictures) > 0 {
		m.Data["images"] = append(imagesData(ImagesOf(m)), imagesData(pictures)...)
	}
	return s.updateMessage(ctx, m)
}
