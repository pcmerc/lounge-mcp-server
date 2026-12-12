package chat

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- users

// CreateUser validates and stores a new user. ErrExists if the ID is taken.
func (s *Service) CreateUser(ctx context.Context, u User) (User, error) {
	if err := u.validate(); err != nil {
		return User{}, err
	}
	if s.UsernameRetired(ctx, u.ID) {
		return User{}, ErrExists // a deleted account's name stays retired
	}
	return s.store.CreateUser(ctx, u)
}

// UpdateProfile changes a user's display name and profile.
func (s *Service) UpdateProfile(ctx context.Context, u User) (User, error) {
	if err := u.validate(); err != nil {
		return User{}, err
	}
	if err := s.checkVoice(ctx, u.Profile); err != nil {
		return User{}, err
	}
	return s.store.UpdateUser(ctx, u)
}

// ---------------------------------------------------------------- direct

// DirectKey identifies the one direct conversation between two participants.
func DirectKey(a, b Participant) string {
	keys := []string{a.Kind + ":" + a.ID, b.Kind + ":" + b.ID}
	sort.Strings(keys)
	return "direct:" + strings.Join(keys, "|")
}

// OpenDirect returns the direct conversation between a and b, creating it
// on first use. Either side may be a user or a bot (but not the same one).
func (s *Service) OpenDirect(ctx context.Context, a, b Participant) (Conversation, error) {
	for _, p := range []*Participant{&a, &b} {
		if p.Kind == KindBot {
			bot, err := s.botByName(ctx, p.ID)
			if err != nil {
				return Conversation{}, err
			}
			p.Name = bot.Label()
		} else if err := p.validate(); err != nil {
			return Conversation{}, err
		}
	}
	if a.Kind == b.Kind && a.ID == b.ID {
		return Conversation{}, inputErr("a direct conversation needs two different participants")
	}
	key := DirectKey(a, b)
	if len(key) > maxIDLen {
		return Conversation{}, inputErr("participant ids are too long for a direct conversation")
	}
	if c, err := s.store.GetDirect(ctx, key); err == nil || !errors.Is(err, ErrNotFound) {
		return c, err
	}
	c, err := s.store.CreateConversation(ctx, Conversation{
		Kind: ConvDirect, Visibility: VisPrivate, DirectKey: key,
		Participants: []Participant{a, b},
	})
	if errors.Is(err, ErrExists) { // created concurrently
		return s.store.GetDirect(ctx, key)
	}
	return c, err
}

// ---------------------------------------------------------------- deleting

// MemorySession is the memory session where bots keep notes for a conversation.
func MemorySession(convID string) string { return "chat:" + convID }

// DeleteConversation removes a conversation, its messages, and the notes bots
// saved in it, then tells anyone watching it live. It doesn't wait for a bot
// that is mid-reply: that reply fails to save once the conversation is gone.
func (s *Service) DeleteConversation(ctx context.Context, convID string) error {
	if s.convHeld(ctx, convID) { // a legal hold (datacontrols.go)
		return ErrHeld
	}
	if err := s.store.DeleteConversation(ctx, convID); err != nil {
		return err
	}
	s.forgetConversationRecords(ctx, convID) // pins, encryption, schedules
	if s.memory != nil {
		if _, err := s.memory.DeleteSession(ctx, MemorySession(convID)); err != nil {
			s.log.Printf("chat: deleting notes for %s: %v", convID, err)
		}
	}
	if s.media != nil {
		if err := s.media.DeleteConversation(convID); err != nil {
			s.log.Printf("chat: deleting images for %s: %v", convID, err)
		}
	}
	s.hub.Publish(Event{Type: "deleted", ConversationID: convID})
	return nil
}

// ---------------------------------------------------------------- membership

// Leave removes a participant and posts a notice.
func (s *Service) Leave(ctx context.Context, convID, kind, id, by string) error {
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return err
	}
	if conv.Kind == ConvDirect || conv.Kind == ConvConsole {
		return inputErr("you can't leave a direct conversation or a console chat (delete it instead)")
	}
	p, ok := conv.find(kind, id)
	if !ok {
		return ErrNotFound
	}
	if err := s.store.RemoveParticipant(ctx, convID, kind, id); err != nil {
		return err
	}
	if kind == KindUser {
		s.moderatorLeft(ctx, convID, id)
	}
	text := p.Label() + " left"
	if by != "" && !(kind == KindUser && by == id) {
		text = p.Label() + " was removed by " + s.userLabel(ctx, by)
	}
	s.event(ctx, convID, text, map[string]any{"event": "leave", "kind": kind, "id": id})
	return nil
}

func (s *Service) userLabel(ctx context.Context, id string) string {
	if u, err := s.store.GetUser(ctx, id); err == nil {
		return u.Label()
	}
	return id
}

// participantFor fills a participant's display name from their profile.
func (s *Service) participantFor(ctx context.Context, p Participant) Participant {
	if p.Kind == KindUser && p.Name == "" {
		if u, err := s.store.GetUser(ctx, p.ID); err == nil {
			p.Name = u.Label()
		}
	}
	return p
}
