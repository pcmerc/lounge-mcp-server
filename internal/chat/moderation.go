package chat

// Room moderators and auto-delete.
//
// A room's creator can make members moderators. Moderators (with the
// creator and admins) can delete anyone's messages, remove people and bots,
// edit and archive the room, close polls and set auto-delete; only the
// creator (and admins) appoint them. The web layer enforces who may do what;
// this keeps the lists. Leaving the room ends being its moderator.
//
// Auto-delete: a conversation can keep messages for a set number of days.
// Older ones are deleted for everyone (with their files, threads and
// pins), checked every hour.

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// KeepChoices are the auto-delete periods, in days (0: keep everything).
var KeepChoices = []int{0, 1, 7, 30, 90, 180, 365}

// Moderators lists a room's moderators who are still in it (not counting
// its creator).
func (s *Service) Moderators(conv *Conversation) []string {
	var out []string
	for k := range s.recEntries(recMod, conv.ID+"/") {
		u := k[len(conv.ID)+1:]
		if conv.IsMember(KindUser, u) && u != conv.CreatedBy {
			out = append(out, u)
		}
	}
	sort.Strings(out)
	return out
}

// IsModerator: the room's creator or one of its moderators (still in it).
func (s *Service) IsModerator(conv *Conversation, user string) bool {
	if conv.Kind != ConvRoom || !conv.IsMember(KindUser, user) {
		return false
	}
	if conv.CreatedBy == user {
		return true
	}
	_, ok := s.recGet(recMod, conv.ID+"/"+user)
	return ok
}

// SetModerator makes a member a moderator, or not.
func (s *Service) SetModerator(ctx context.Context, convID, by, user string, on bool) error {
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return err
	}
	if conv.Kind != ConvRoom {
		return inputErr("only rooms have moderators")
	}
	if !conv.IsMember(KindUser, user) {
		return inputErr("they're not in this room")
	}
	if user == conv.CreatedBy {
		return inputErr("the room's creator can always moderate it")
	}
	key := convID + "/" + user
	_, was := s.recGet(recMod, key)
	if was == on {
		return nil
	}
	if on {
		err = s.recPut(ctx, recMod, key, "1")
	} else {
		err = s.recDel(ctx, recMod, key)
	}
	if err != nil {
		return err
	}
	what := " made " + s.userLabel(ctx, user) + " a moderator"
	if !on {
		what = " made " + s.userLabel(ctx, user) + " no longer a moderator"
	}
	s.event(ctx, convID, s.userLabel(ctx, by)+what+".", map[string]any{"event": "moderator", "id": user, "on": on})
	return nil
}

// KeepDays is how long a conversation keeps messages (0: for good).
func (s *Service) KeepDays(convID string) int {
	v, _ := s.recGet(recKeep, convID)
	n, _ := strconv.Atoi(v)
	return n
}

// SetKeepDays sets auto-delete; a notice says so in the conversation.
func (s *Service) SetKeepDays(ctx context.Context, convID, by string, days int) error {
	ok := false
	for _, d := range KeepChoices {
		ok = ok || d == days
	}
	if !ok {
		return inputErr("keep messages for 1, 7, 30, 90, 180 or 365 days, or for good")
	}
	if s.KeepDays(convID) == days {
		return nil
	}
	var err error
	if days == 0 {
		err = s.recDel(ctx, recKeep, convID)
	} else {
		err = s.recPut(ctx, recKeep, convID, strconv.Itoa(days))
	}
	if err != nil {
		return err
	}
	text := s.userLabel(ctx, by) + " turned off auto-delete: messages are kept."
	if days > 0 {
		text = s.userLabel(ctx, by) + " turned on auto-delete: messages are deleted for everyone " + KeepLabel(days) + " after they're sent."
	}
	s.event(ctx, convID, text, map[string]any{"event": "keep", "days": days})
	go s.SweepOld(context.WithoutCancel(ctx)) // the backlog goes now, not in an hour
	return nil
}

// KeepLabel: "1 day", "90 days", "1 year".
func KeepLabel(days int) string {
	switch {
	case days == 365:
		return "1 year"
	case days == 1:
		return "1 day"
	}
	return fmt.Sprintf("%d days", days)
}

// SweepOld deletes messages older than their conversation keeps them. It
// returns how many went.
func (s *Service) SweepOld(ctx context.Context) int {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	total := 0
	s.pruneActivity() // the activity log's own limit (datacontrols.go)
	s.sweepUserMemory(ctx)
	s.sweepLab(ctx) // the document lab keeps things 60 days (doclab.go)
	// Each conversation with auto-delete, or every one when the server
	// limits how long messages are kept (datacontrols.go).
	ids := map[string]bool{}
	for convID := range s.recEntries(recKeep, "") {
		ids[convID] = true
	}
	if s.GetRetention().MessageDays > 0 {
		before := time.Time{}
		for {
			page, err := s.store.ListConversations(ctx, ConversationFilter{Before: before, Limit: 200})
			if err != nil {
				break
			}
			for _, c := range page {
				ids[c.ID] = true
			}
			if len(page) < 200 {
				break
			}
			before = page[len(page)-1].UpdatedAt
		}
	}
	for convID := range ids {
		days := s.keepFor(convID)
		if days <= 0 || s.convHeld(ctx, convID) {
			continue
		}
		cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		// Newest first, page by page, to the beginning (a conversation with
		// auto-delete stays small after its first sweep).
		var old []string
		before := int64(0)
		for round := 0; round < 100; round++ {
			page, err := s.store.ListMessages(ctx, convID, MessageQuery{BeforeSeq: before, Limit: 200, IncludeTools: true})
			if err != nil || len(page) == 0 {
				break
			}
			for _, m := range page {
				if m.CreatedAt.Before(cutoff) && ThreadOf(m) == "" { // thread replies go with their root, or below
					old = append(old, m.ID)
				}
			}
			for _, m := range page {
				if m.CreatedAt.Before(cutoff) && ThreadOf(m) != "" {
					old = append(old, m.ID)
				}
			}
			before = page[0].Seq
			if len(page) < 200 {
				break
			}
		}
		gone := map[string]bool{}
		for _, id := range old {
			if gone[id] {
				continue
			}
			if ids, err := s.DeleteMessage(ctx, convID, id); err == nil {
				for _, x := range ids {
					gone[x] = true
				}
			}
		}
		total += len(gone)
	}
	if total > 0 {
		s.log.Printf("chat: auto-delete removed %d old messages", total)
	}
	return total
}

// RunAutoDelete sweeps every hour until ctx ends.
func (s *Service) RunAutoDelete(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	s.SweepOld(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.SweepOld(ctx)
		}
	}
}

// moderatorLeft: someone who leaves a room stops moderating it.
func (s *Service) moderatorLeft(ctx context.Context, convID, user string) {
	_ = s.recDel(ctx, recMod, convID+"/"+strings.TrimSpace(user))
}

// Removed reports whether someone was removed from a room (and not invited
// back): they can't join it again by themselves, even when it's public.
func (s *Service) Removed(convID, user string) bool {
	_, ok := s.recGet(recRemoved, convID+"/"+user)
	return ok
}

// RemoveMember takes someone out of a room for good: unlike leaving, they
// can't come back until someone invites them.
func (s *Service) RemoveMember(ctx context.Context, convID, user, by string) error {
	if err := s.Leave(ctx, convID, KindUser, user, by); err != nil {
		return err
	}
	return s.recPut(ctx, recRemoved, convID+"/"+user, by)
}
