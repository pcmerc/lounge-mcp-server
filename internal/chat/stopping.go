package chat

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Stopping work in progress: a bot's reply (its model call, tool calls and
// the pictures that come with it) or a picture someone asked for. Stopping
// cancels the work's context; nothing is posted, and the conversation gets a
// short note saying who stopped it. The model server notices the dropped
// request and stops generating (Ollama does).

// ErrStopped is returned when someone stopped a reply or a picture.
var ErrStopped = errors.New("stopped")

type runKind int

const (
	runReply   runKind = iota // a bot's reply
	runBatch                  // a set of replies waiting their turn
	runPicture                // a person's picture
)

type running struct {
	conv      string
	kind      runKind
	who       string // bot name, or user id for pictures
	cancel    context.CancelFunc
	stoppedBy string
}

type runSet struct {
	mu sync.Mutex
	m  map[*running]struct{}
}

func (s *Service) runs() *runSet {
	s.runOnce.Do(func() { s.running = &runSet{m: map[*running]struct{}{}} })
	return s.running
}

// track registers work that can be stopped. The returned context is
// cancelled by a stop; done must be called when the work ends.
func (s *Service) track(ctx context.Context, conv string, kind runKind, who string) (context.Context, *running, func()) {
	ctx, cancel := context.WithCancel(ctx)
	r := &running{conv: conv, kind: kind, who: who, cancel: cancel}
	set := s.runs()
	set.mu.Lock()
	set.m[r] = struct{}{}
	set.mu.Unlock()
	return ctx, r, func() {
		set.mu.Lock()
		delete(set.m, r)
		set.mu.Unlock()
		cancel()
	}
}

// stoppedBy reports who stopped r, or "" if nobody did.
func (s *Service) stoppedBy(r *running) string {
	set := s.runs()
	set.mu.Lock()
	defer set.mu.Unlock()
	return r.stoppedBy
}

// StopReplies stops bot replies in a conversation: one bot's, or (bot "")
// every bot's, including replies still waiting their turn. by names who
// stopped them, for the note. It returns how many were stopped.
func (s *Service) StopReplies(convID, bot, by string) int {
	return s.stop(func(r *running) bool {
		return r.conv == convID && ((r.kind == runReply && (bot == "" || r.who == bot)) || (r.kind == runBatch && bot == ""))
	}, by)
}

// StopPicture stops a person's picture in a conversation.
func (s *Service) StopPicture(convID, userID, by string) int {
	return s.stop(func(r *running) bool { return r.conv == convID && r.kind == runPicture && r.who == userID }, by)
}

func (s *Service) stop(match func(*running) bool, by string) int {
	if by == "" {
		by = "Someone"
	}
	set := s.runs()
	set.mu.Lock()
	defer set.mu.Unlock()
	n := 0
	for r := range set.m {
		if match(r) && r.stoppedBy == "" {
			r.stoppedBy = by
			r.cancel()
			if r.kind != runBatch {
				n++
			}
		}
	}
	return n
}

// runBot runs one bot's turn so that it can be stopped.
func (s *Service) runBot(ctx context.Context, conv *Conversation, b Bot) (Message, error) {
	ctx, r, done := s.track(ctx, conv.ID, runReply, b.Name)
	defer done()
	msg, err := s.runTurn(ctx, conv, b)
	if who := s.stoppedBy(r); who != "" {
		if err == nil && msg.ID != "" { // the reply was posted; what got stopped was a picture after it
			s.stopNote(conv.ID, who+" stopped "+b.Label()+"'s picture.")
			return msg, nil
		}
		s.stopNote(conv.ID, who+" stopped "+b.Label()+"'s reply.")
		return Message{}, ErrStopped
	}
	if err == nil && msg.ID != "" {
		s.noteReply(conv, b) // learning: reflect every so many replies
	}
	return msg, err
}

// stopNote posts a plain (not error) note that something was stopped.
func (s *Service) stopNote(convID, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.event(ctx, convID, text, map[string]any{"event": "stopped"})
}
