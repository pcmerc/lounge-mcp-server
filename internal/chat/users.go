package chat

import (
	"context"
	"time"
)

// Managing accounts (admins, through the Lounge).
//
// Deleting someone removes their account, their place in rooms and groups
// (with a note there), their direct conversations with bots (nobody else can
// see those), and their auto-reply settings. Their messages stay, under their
// name, and direct conversations with other people stay for the other
// person. Bots they made become admin-managed. A deleted username is never
// handed out again, so nobody can sign up as them and inherit those
// conversations.

const retiredPrefix = "retired_user."

// UsernameRetired reports whether an id belonged to a deleted account.
func (s *Service) UsernameRetired(ctx context.Context, id string) bool {
	vals, err := s.store.Settings(ctx)
	return err == nil && vals[retiredPrefix+id] != ""
}

// DeletedUser describes what deleting an account did.
type DeletedUser struct {
	ID            string `json:"id"`
	Picture       string `json:"-"` // profile picture file, for the caller to delete
	LeftRooms     int    `json:"left_rooms"`
	DeletedChats  int    `json:"deleted_bot_chats"`
	BotsHandedOff int    `json:"bots_handed_to_admins"`
}

// DeleteUser deletes an account (see above). by is the admin doing it.
func (s *Service) DeleteUser(ctx context.Context, id, by string) (DeletedUser, error) {
	u, err := s.store.GetUser(ctx, id)
	if err != nil {
		return DeletedUser{}, err
	}
	out := DeletedUser{ID: u.ID, Picture: u.Picture}
	if s.UserHeld(id) { // a legal hold (datacontrols.go)
		return DeletedUser{}, ErrHeld
	}
	// Reserve the name first: if anything below fails, it still can't be reused.
	_ = s.SaveMFA(ctx, id, MFAState{}) // their two-step settings go with the account
	_ = s.RemovePasskey(ctx, id, "")   // and their passkeys
	_ = s.forgetDevices(ctx, id)       // and where they were signed in
	_ = s.RemovePushSub(ctx, id, "")   // and the browsers that got notifications
	s.forgetUserRecords(ctx, id)       // their saved messages and encryption key
	s.forgetUserAccess(ctx, id)
	_ = s.store.DeleteUsage(ctx, "user:"+id) // their token counts go too        // and their place in groups and bots' access lists
	if err := s.store.SetSetting(ctx, retiredPrefix+id, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return DeletedUser{}, err
	}
	var convs []Conversation
	before := time.Time{}
	for {
		page, err := s.store.ListConversations(ctx, ConversationFilter{ParticipantKind: KindUser, ParticipantID: id, Before: before, Limit: 200})
		if err != nil {
			return DeletedUser{}, err
		}
		convs = append(convs, page...)
		if len(page) < 200 {
			break
		}
		before = page[len(page)-1].UpdatedAt
	}
	for _, c := range convs {
		switch {
		case c.Kind == ConvConsole || (c.Kind == ConvDirect && len(c.bots()) > 0):
			if err := s.DeleteConversation(ctx, c.ID); err == nil {
				out.DeletedChats++
			}
		case c.Kind == ConvDirect: // with another person: theirs to keep
		default:
			if err := s.store.RemoveParticipant(ctx, c.ID, KindUser, id); err == nil {
				out.LeftRooms++
				s.event(ctx, c.ID, u.Label()+"'s account was deleted", map[string]any{"event": "leave", "kind": KindUser, "id": id})
			}
		}
	}
	if bots, err := s.store.ListBots(ctx); err == nil {
		for _, b := range bots {
			if b.Owner == id {
				b.Owner = ""
				if _, err := s.store.UpsertBot(ctx, b); err == nil {
					out.BotsHandedOff++
				}
			}
		}
	}
	if err := s.store.DeleteUser(ctx, id); err != nil {
		return DeletedUser{}, err
	}
	s.log.Printf("chat: user %s deleted by %s (%d rooms left, %d bot chats deleted)", id, by, out.LeftRooms, out.DeletedChats)
	return out, nil
}
