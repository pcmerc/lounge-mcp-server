package chat

// Data controls for admins: how long things are kept (retention), keeping
// everything for a matter (legal holds), and exporting what a hold covers.
//
// Retention: a server-wide limit on how old messages may get. A
// conversation's own auto-delete can be shorter, never longer. It's applied
// by the hourly sweep (moderation.go), which leaves held conversations
// alone.
//
// Legal holds: a hold on a conversation, or on a person (every conversation
// they're in, and every message they wrote). While one applies:
//   - retention and auto-delete skip it;
//   - a message deleted by someone is removed from the conversation as
//     usual, but kept, with its files, in the hold archive;
//   - an edit keeps the earlier version in the archive;
//   - the conversation, and a held person's account, can't be deleted
//     (people are told to ask an admin; the hold itself isn't mentioned).
// Only admins see holds, and the archive leaves the server only in a hold's
// export. Releasing a hold deletes its archive (anything still covered by
// another hold stays).

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	retentionKey   = "data.retention"
	recHold        = "hold"        // hold id → Hold
	recHoldArchive = "holdarchive" // conversation/message/version → ArchivedMessage
	maxHolds       = 200
)

// RetentionChoices for messages (days; 0 = for good).
var RetentionChoices = []int{0, 30, 90, 180, 365, 730, 1095, 1825, 2555}

// ActivityChoices for the activity log (days; 0 = until it's rotated out).
var ActivityChoices = []int{0, 30, 90, 180, 365, 730}

// Retention is the admins' limits.
type Retention struct {
	MessageDays  int `json:"message_days"`
	ActivityDays int `json:"activity_days"`
	MemoryDays   int `json:"memory_days"` // people's memory notes unchanged this long are deleted (usermemory.go)
}

// ErrHeld: something a hold keeps can't be deleted. The wording doesn't
// mention the hold (people under one aren't told).
var ErrHeld error = &InputError{Msg: "this can't be deleted right now; ask an admin"}

// Hold keeps a conversation's, or a person's, messages.
type Hold struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`            // the matter, e.g. "Smith v. Example"
	Kind    string    `json:"kind"`            // conversation or user
	Target  string    `json:"target"`          // its id
	Label   string    `json:"label,omitempty"` // the conversation's title or person's name, when placed
	Note    string    `json:"note,omitempty"`  // why (admins only)
	By      string    `json:"by"`
	Created time.Time `json:"created"`
}

// ArchivedMessage is a message (or an earlier version of one) a hold kept.
type ArchivedMessage struct {
	Message Message   `json:"message"`
	Why     string    `json:"why"` // deleted, edited
	At      time.Time `json:"at"`
}

// SetActivityPruner sets what trims the activity log (web: its file), run
// by each sweep with the cutoff.
func (s *Service) SetActivityPruner(f func(cutoff time.Time)) { s.activityPruner = f }

func (s *Service) pruneActivity() {
	if d := s.GetRetention().ActivityDays; d > 0 && s.activityPruner != nil {
		s.activityPruner(time.Now().Add(-time.Duration(d) * 24 * time.Hour))
	}
}

// GetRetention returns the limits.
func (s *Service) GetRetention() Retention {
	var r Retention
	_ = json.Unmarshal([]byte(s.settingValues()[retentionKey]), &r)
	return r
}

// SaveRetention checks and stores the limits.
func (s *Service) SaveRetention(ctx context.Context, r Retention) error {
	if !slices.Contains(RetentionChoices, r.MessageDays) {
		return inputErr("choose one of the offered lengths of time for messages")
	}
	if !slices.Contains(RetentionChoices, r.MemoryDays) {
		return inputErr("choose one of the offered lengths of time for memory")
	}
	if !slices.Contains(ActivityChoices, r.ActivityDays) {
		return inputErr("choose one of the offered lengths of time for the activity log")
	}
	b, _ := json.Marshal(r)
	if err := s.store.SetSetting(ctx, retentionKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	go s.SweepOld(context.WithoutCancel(ctx))
	return nil
}

// keepFor is how long a conversation keeps messages: the shorter of its
// own auto-delete and the server's limit (0 = for good).
func (s *Service) keepFor(convID string) int {
	own, server := s.KeepDays(convID), s.GetRetention().MessageDays
	switch {
	case own == 0:
		return server
	case server == 0:
		return own
	}
	return min(own, server)
}

// Holds lists the holds, newest first.
func (s *Service) Holds() []Hold {
	var out []Hold
	for _, v := range s.recEntries(recHold, "") {
		var h Hold
		if json.Unmarshal([]byte(v), &h) == nil {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// PlaceHold puts a conversation or a person on hold.
func (s *Service) PlaceHold(ctx context.Context, h Hold, by string) (Hold, error) {
	h.Name = strings.Join(strings.Fields(h.Name), " ")
	h.Note = strings.TrimSpace(h.Note)
	switch {
	case h.Name == "" || utf8.RuneCountInString(h.Name) > 120:
		return Hold{}, inputErr("name the matter the hold is for (up to 120 characters)")
	case utf8.RuneCountInString(h.Note) > 2000:
		return Hold{}, inputErr("the note is up to 2000 characters")
	case len(s.Holds()) >= maxHolds:
		return Hold{}, inputErr("that's the most holds there can be: release one first")
	}
	switch h.Kind {
	case "conversation":
		c, err := s.store.GetConversation(ctx, h.Target)
		if err != nil {
			return Hold{}, inputErr("there's no such conversation")
		}
		h.Label = orStr(c.Title, "direct chat")
	case "user":
		u, err := s.store.GetUser(ctx, h.Target)
		if err != nil {
			return Hold{}, inputErr("there's no such person")
		}
		h.Label = u.Label()
	default:
		return Hold{}, inputErr("a hold is on a conversation or a person")
	}
	for _, o := range s.Holds() {
		if o.Kind == h.Kind && o.Target == h.Target && o.Name == h.Name {
			return Hold{}, inputErr("that's already on hold for this matter")
		}
	}
	h.ID, h.By, h.Created = evalID(), by, time.Now().UTC()
	b, _ := json.Marshal(h)
	return h, s.recPut(ctx, recHold, h.ID, string(b))
}

// ReleaseHold ends a hold and deletes what only it kept.
func (s *Service) ReleaseHold(ctx context.Context, id string) (Hold, error) {
	v, ok := s.recGet(recHold, id)
	var h Hold
	if !ok || json.Unmarshal([]byte(v), &h) != nil {
		return Hold{}, ErrNotFound
	}
	if err := s.recDel(ctx, recHold, id); err != nil {
		return Hold{}, err
	}
	// The archive's messages that no other hold covers go now (with their
	// files, which the deletion left in place).
	for k, v := range s.recEntries(recHoldArchive, "") {
		var a ArchivedMessage
		if json.Unmarshal([]byte(v), &a) != nil {
			_ = s.recDel(ctx, recHoldArchive, k)
			continue
		}
		if s.messageHeld(ctx, a.Message.ConversationID, a.Message) {
			continue
		}
		_ = s.recDel(ctx, recHoldArchive, k)
		if a.Why == "deleted" {
			s.deleteMessageFiles(a.Message.ConversationID, a.Message)
		}
	}
	return h, nil
}

// holdsOn: the holds covering a conversation (itself, or a person in it).
func (s *Service) holdsOn(ctx context.Context, convID string) []Hold {
	holds := s.Holds()
	if len(holds) == 0 {
		return nil
	}
	var out []Hold
	var conv *Conversation
	for _, h := range holds {
		switch h.Kind {
		case "conversation":
			if h.Target == convID {
				out = append(out, h)
			}
		case "user":
			if conv == nil {
				c, err := s.store.GetConversation(ctx, convID)
				if err != nil {
					c = Conversation{}
				}
				conv = &c
			}
			if conv.IsMember(KindUser, h.Target) {
				out = append(out, h)
			}
		}
	}
	return out
}

// convHeld: a hold covers the conversation.
func (s *Service) convHeld(ctx context.Context, convID string) bool {
	return len(s.holdsOn(ctx, convID)) > 0
}

// messageHeld: a hold covers this message (its conversation, a person in
// it, or the person who wrote it, even after they left).
func (s *Service) messageHeld(ctx context.Context, convID string, m Message) bool {
	if s.convHeld(ctx, convID) {
		return true
	}
	if m.AuthorKind != KindUser {
		return false
	}
	for _, h := range s.Holds() {
		if h.Kind == "user" && h.Target == m.AuthorID {
			return true
		}
	}
	return false
}

// UserHeld: a hold is on the person.
func (s *Service) UserHeld(userID string) bool {
	for _, h := range s.Holds() {
		if h.Kind == "user" && h.Target == userID {
			return true
		}
	}
	return false
}

func (s *Service) archiveMessage(ctx context.Context, m Message, why string) {
	m.Vector = nil
	a := ArchivedMessage{Message: m, Why: why, At: time.Now().UTC()}
	b, _ := json.Marshal(a)
	key := m.ConversationID + "/" + m.ID + "/" + fmt.Sprint(a.At.UnixNano())
	if err := s.recPut(context.WithoutCancel(ctx), recHoldArchive, key, string(b)); err != nil {
		s.log.Printf("holds: archiving %s: %v", m.ID, err)
	}
}

// deleteMessageFiles removes a deleted message's files (pictures, videos,
// documents, shared files, voice). deleting.go calls it unless a hold keeps
// them.
func (s *Service) deleteMessageFiles(convID string, g Message) {
	if s.media == nil {
		return
	}
	s.media.DeleteAudio(convID, g.ID)
	for _, d := range DocsOf(g) {
		s.media.DeleteDoc(convID, d.ID)
	}
	for _, f := range FilesOf(g) {
		s.media.DeleteFile(convID, f.ID)
	}
	for _, id := range SealedFilesOf(g) {
		s.media.DeleteSealed(convID, id)
	}
	for _, r := range ImagesOf(g) {
		s.media.DeleteMedia(convID, r.ID)
		if r.IsVideo() && r.From != "" && r.Source != SourceAnimate {
			s.media.DeleteMedia(convID, r.From) // the still painted for this clip
		}
	}
}

// HoldArchiveCount: how many kept messages a hold's export would hold.
func (s *Service) HoldArchiveCount() map[string]int {
	out := map[string]int{}
	for k := range s.recEntries(recHoldArchive, "") {
		conv, _, _ := strings.Cut(k, "/")
		out[conv]++
	}
	return out
}

// ExportHold writes, as a zip, everything a hold covers: each conversation
// (its messages now, transcript and files) and the messages the hold kept
// after they were deleted or edited.
func (s *Service) ExportHold(ctx context.Context, id string, w io.Writer) error {
	v, ok := s.recGet(recHold, id)
	var h Hold
	if !ok || json.Unmarshal([]byte(v), &h) != nil {
		return ErrNotFound
	}
	var convs []Conversation
	switch h.Kind {
	case "conversation":
		if c, err := s.store.GetConversation(ctx, h.Target); err == nil {
			convs = append(convs, c)
		}
	case "user":
		before := time.Time{}
		for {
			page, err := s.store.ListConversations(ctx, ConversationFilter{ParticipantKind: KindUser, ParticipantID: h.Target, Before: before, Limit: 200})
			if err != nil {
				return err
			}
			convs = append(convs, page...)
			if len(page) < 200 {
				break
			}
			before = page[len(page)-1].UpdatedAt
		}
	}
	zw := zip.NewWriter(w)
	defer zw.Close()
	put := func(name string, v any) error {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	if err := put("hold.json", h); err != nil {
		return err
	}
	readme := fmt.Sprintf("Legal hold export: %s\nOn: %s %s (%s)\nPlaced %s by %s; exported %s.\n\n"+
		"conversations/<name>/messages.json   the conversation as it is now (with transcript.md and files/)\n"+
		"archive.json                          messages kept by holds after they were deleted or edited\n\n"+
		"Messages in end-to-end encrypted chats are only ciphertext: the server can't read them either.\n",
		h.Name, h.Kind, h.Label, h.Target, h.Created.Format(time.RFC1123), h.By, time.Now().UTC().Format(time.RFC1123))
	if f, err := zw.Create("README.txt"); err == nil {
		_, _ = io.WriteString(f, readme)
	}
	used := map[string]bool{}
	inScope := map[string]bool{}
	for _, c := range convs {
		if err := ctx.Err(); err != nil {
			return err
		}
		inScope[c.ID] = true
		name := orStr(c.Title, "direct chat")
		dir := "conversations/" + slug(name) + "-" + c.ID[:min(8, len(c.ID))]
		for used[dir] {
			dir += "x"
		}
		used[dir] = true
		msgs, err := s.allMessages(ctx, c.ID)
		if err != nil {
			return err
		}
		if err := put(dir+"/messages.json", map[string]any{"conversation": c, "encrypted": s.EncryptedConversation(c.ID), "messages": msgs}); err != nil {
			return err
		}
		if f, err := zw.Create(dir + "/transcript.md"); err == nil {
			_, _ = io.WriteString(f, transcript(c, name, msgs))
		}
		if err := s.exportFiles(zw, dir, c.ID, msgs); err != nil {
			return err
		}
	}
	var kept []ArchivedMessage
	for k, v := range s.recEntries(recHoldArchive, "") {
		var a ArchivedMessage
		if json.Unmarshal([]byte(v), &a) != nil {
			continue
		}
		conv, _, _ := strings.Cut(k, "/")
		if inScope[conv] || (h.Kind == "user" && a.Message.AuthorKind == KindUser && a.Message.AuthorID == h.Target) {
			kept = append(kept, a)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].At.Before(kept[j].At) })
	if kept == nil {
		kept = []ArchivedMessage{}
	}
	if err := put("archive.json", kept); err != nil {
		return err
	}
	// Files of kept (deleted) messages.
	byConv := map[string][]Message{}
	for _, a := range kept {
		if a.Why == "deleted" {
			byConv[a.Message.ConversationID] = append(byConv[a.Message.ConversationID], a.Message)
		}
	}
	for convID, msgs := range byConv {
		if err := s.exportFiles(zw, "archive/"+convID[:min(8, len(convID))], convID, msgs); err != nil {
			return err
		}
	}
	return nil
}
