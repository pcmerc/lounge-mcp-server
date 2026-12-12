package chat

import (
	"context"
	"time"
)

// Archiving, two ways:
//
//   - For everyone (rooms): the room becomes read-only. Nobody can post,
//     create pictures or join, and bots stop replying, until it's reopened.
//     The history stays readable, and it's left out of the public room list.
//   - For me (any conversation): it moves to the person's Archived list.
//     Nothing changes for anyone else, and it can be brought back any time.

// writable refuses changes to a room archived for everyone.
func writable(c *Conversation) error {
	if c.Archived() {
		return inputErr("this room is archived and read-only; reopen it to post again")
	}
	return nil
}

// SetArchived archives a room for everyone, or reopens it. by is the
// person doing it (shown in the room).
func (s *Service) SetArchived(ctx context.Context, convID string, by Participant, archived bool) (Conversation, error) {
	unlock := s.locks.lock(convID)
	defer unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return Conversation{}, err
	}
	if conv.Kind == ConvDirect {
		return Conversation{}, inputErr("direct conversations can't be archived for everyone; archive it for yourself instead")
	}
	if conv.Archived() == archived {
		return conv, nil
	}
	name := by.Name
	if name == "" {
		name = by.ID
	}
	if archived {
		s.event(ctx, convID, name+" archived this room. It's read-only now.", map[string]any{"event": "archived", "id": by.ID})
		t := time.Now().UTC()
		if err := s.store.SetConversationArchived(ctx, convID, &t, by.ID); err != nil {
			return Conversation{}, err
		}
	} else {
		if err := s.store.SetConversationArchived(ctx, convID, nil, ""); err != nil {
			return Conversation{}, err
		}
		s.event(ctx, convID, name+" reopened this room.", map[string]any{"event": "reopened", "id": by.ID})
	}
	return s.store.GetConversation(ctx, convID)
}

// SetArchivedForMe puts a conversation in (or takes it out of) a person's
// own Archived list.
func (s *Service) SetArchivedForMe(ctx context.Context, userID, convID string, archived bool) error {
	return s.store.SetUserArchived(ctx, userID, convID, archived)
}
