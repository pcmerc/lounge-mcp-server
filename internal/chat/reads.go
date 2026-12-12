package chat

// Read receipts and being online. Each person's place in a conversation (the
// newest message they've seen) is kept, so others can see who has read what.
// Anyone can stop sharing it (and that they're online): then nothing of
// theirs is kept or shown, and they don't see other people's either.

import (
	"context"
	"strings"
	"time"
)

// ReadMoved is the live event for someone reading further (Event.User, Seq).
const ReadMoved = "read"

// ReadMark is how far someone has read.
type ReadMark struct {
	Seq int64     `json:"seq"`
	At  time.Time `json:"at"`
}

// Private reports whether a person keeps their reading and presence to
// themselves.
func (s *Service) Private(userID string) bool {
	_, ok := s.recGet(recPrivate, userID)
	return ok
}

// SetPrivate turns sharing read receipts and presence off (or back on).
// Turning it off forgets where they've read up to.
func (s *Service) SetPrivate(ctx context.Context, userID string, private bool) error {
	if !private {
		if !s.Private(userID) {
			return nil
		}
		return s.recDel(ctx, recPrivate, userID)
	}
	if err := s.recPut(ctx, recPrivate, userID, "1"); err != nil {
		return err
	}
	for k := range s.recEntries(recRead, "") {
		if strings.HasSuffix(k, "/"+userID) {
			_ = s.recDel(ctx, recRead, k)
		}
	}
	return nil
}

// MarkRead notes that someone has seen a conversation up to seq. It only
// moves forward, and does nothing for people who don't share it.
func (s *Service) MarkRead(_ context.Context, convID, userID string, seq int64) error {
	if seq <= 0 || s.Private(userID) {
		return nil
	}
	key := convID + "/" + userID
	var cur ReadMark
	if v, ok := s.recGet(recRead, key); ok {
		_ = jsonUnmarshal(v, &cur)
	}
	if seq <= cur.Seq {
		return nil
	}
	// Saved with others in a few seconds (recPutLater): a crash can lose
	// only the last few seconds of reading.
	s.recPutLater(recRead, key, jsonString(ReadMark{Seq: seq, At: time.Now().UTC()}))
	s.hub.Publish(Event{Type: ReadMoved, ConversationID: convID, User: userID, Seq: seq})
	return nil
}

// Reads is where each person (who shares it) has read up to in a
// conversation.
func (s *Service) Reads(convID string) map[string]ReadMark {
	out := map[string]ReadMark{}
	for k, v := range s.recEntries(recRead, convID+"/") {
		user := k[len(convID)+1:]
		var r ReadMark
		if jsonUnmarshal(v, &r) == nil && !s.Private(user) {
			out[user] = r
		}
	}
	return out
}
