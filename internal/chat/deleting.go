package chat

import (
	"context"
)

// Deleting messages. A message goes away with everything that belongs to
// it: its pictures and clips (and a still painted only for a clip), the copies
// and descriptions made for vision models, and audio made for reading it
// aloud. Deleting a bot's reply also removes the tool calls it made for that
// reply. Bots no longer see a deleted message, and recall can't find it.
// Who may delete what is decided by the caller (the Lounge: your own
// messages, replies from bots you made or talk to directly, and anything
// for admins).

// MessagesRemoved is the live event sent when messages are deleted.
const MessagesRemoved = "removed"

// DeleteMessage deletes a message and returns the ids of every message
// removed with it.
func (s *Service) DeleteMessage(ctx context.Context, convID, msgID string) ([]string, error) {
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	if conv.Archived() {
		return nil, inputErr("this conversation is archived; reopen it to delete messages")
	}
	m, err := s.store.GetMessage(ctx, convID, msgID)
	if err != nil {
		return nil, err
	}
	gone := []Message{m}
	if m.AuthorKind == KindBot && m.Kind == MsgMessage {
		// The tool calls and results just before a reply belong to it.
		before, err := s.store.ListMessages(ctx, convID, MessageQuery{BeforeSeq: m.Seq, Limit: 60, IncludeTools: true})
		if err != nil {
			return nil, err
		}
		for i := len(before) - 1; i >= 0; i-- {
			p := before[i]
			if p.AuthorKind != KindBot || p.AuthorID != m.AuthorID || (p.Kind != MsgToolCall && p.Kind != MsgToolResult) {
				break
			}
			gone = append(gone, p)
		}
	}
	if _, ok := ThreadInfoOf(m); ok && m.Kind == MsgMessage { // its thread goes with it
		replies, err := s.threadReplies(ctx, m, true)
		if err != nil {
			return nil, err
		}
		gone = append(gone, replies...)
	}
	ids := make([]string, len(gone))
	for i, g := range gone {
		ids[i] = g.ID
	}
	// A legal hold keeps what's deleted (and its files) in its archive
	// (datacontrols.go).
	held := make([]bool, len(gone))
	for i, g := range gone {
		if held[i] = s.messageHeld(ctx, convID, g); held[i] {
			s.archiveMessage(ctx, g, "deleted")
		}
	}
	defer s.forgetProjects(convID) // a deleted version makes the one before it current
	if _, err := s.store.DeleteMessages(ctx, convID, ids); err != nil {
		return nil, err
	}
	for i, g := range gone {
		if !held[i] {
			s.deleteMessageFiles(convID, g)
		}
		s.forgetTranslations(ctx, convID, g.ID)
	}
	for _, g := range gone { // its vector, and its documents' (search by meaning)
		if g.Kind == MsgMessage && g.Content != "" {
			_ = s.recDel(ctx, recEmbed, textKey(messageEmbedScope(convID), g.Content))
		}
		for _, d := range DocsOf(g) {
			_ = s.recDelPrefix(ctx, recEmbed, sharedEmbedScope(convID, d.ID)+"/")
		}
	}
	seqs := make([]int64, len(gone))
	for i, g := range gone {
		seqs[i] = g.Seq
	}
	s.summariesTouched(ctx, convID, seqs...) // a summary never keeps what's deleted (summaries.go)
	s.hub.Publish(Event{Type: MessagesRemoved, ConversationID: convID, MessageIDs: ids})
	s.unpinDeleted(ctx, convID, ids)
	if t := ThreadOf(m); t != "" && m.Kind == MsgMessage {
		s.recountThread(ctx, convID, t)
	}
	return ids, nil
}
