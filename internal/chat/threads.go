package chat

// Threads: a side conversation that hangs off one message (its root). Replies
// in a thread carry the root's id (Data["thread"]) and stay out of the main
// timeline; the root carries a summary (Data["thread_info"]: how many
// replies, the last one's time and who's taken part) that's kept up to date.
// A bot that replies in a thread answers in it and reads the thread (plus the
// conversation before its root) rather than the main timeline. Auto replies
// stay in the main timeline and aren't set off by thread replies.

import (
	"context"
	"sync"
	"time"
)

const maxThreadScan = 5000 // messages after a root looked through for its replies

// ThreadInfo is a root message's summary of its thread.
type ThreadInfo struct {
	Count  int       `json:"count"`
	LastAt time.Time `json:"last_at"`
	People []string  `json:"people,omitempty"` // names of the latest few who replied
}

type threadKey struct{}

// WithThread makes messages posted with ctx (a reply, and what a bot posts
// while answering it) part of the thread under root.
func WithThread(ctx context.Context, root string) context.Context {
	if root == "" {
		return ctx
	}
	return context.WithValue(ctx, threadKey{}, root)
}

func threadFrom(ctx context.Context) string {
	t, _ := ctx.Value(threadKey{}).(string)
	return t
}

// inThread passes the thread on to a background reply.
func inThread(root string) func(context.Context) context.Context {
	return func(c context.Context) context.Context { return WithThread(c, root) }
}

// ThreadOf is the root of the thread a message is in ("" when it's in the
// main timeline).
func ThreadOf(m Message) string {
	t, _ := m.Data["thread"].(string)
	return t
}

// ThreadInfoOf is a root message's thread summary.
func ThreadInfoOf(m Message) (ThreadInfo, bool) {
	raw, ok := m.Data["thread_info"]
	if !ok {
		return ThreadInfo{}, false
	}
	var t ThreadInfo
	return t, decodeData(raw, &t) && t.Count > 0
}

// threadRoot finds the message a thread hangs off: the message itself, or
// its root when it's a reply in a thread.
func (s *Service) threadRoot(ctx context.Context, convID, id string) (Message, error) {
	m, err := s.store.GetMessage(ctx, convID, id)
	if err != nil || m.Kind != MsgMessage {
		return Message{}, inputErr("the message this thread belongs to is gone")
	}
	if t := ThreadOf(m); t != "" {
		return s.threadRoot(ctx, convID, t)
	}
	return m, nil
}

// threadReplies lists a thread's messages after its root, oldest first.
func (s *Service) threadReplies(ctx context.Context, root Message, tools bool) ([]Message, error) {
	var out []Message
	after := root.Seq
	for scanned := 0; scanned < maxThreadScan; {
		page, err := s.store.ListMessages(ctx, root.ConversationID, MessageQuery{AfterSeq: after, Limit: 200, IncludeTools: tools})
		if err != nil {
			return nil, err
		}
		for _, m := range page {
			if ThreadOf(m) == root.ID {
				out = append(out, m)
			}
			after = m.Seq
		}
		scanned += len(page)
		if len(page) < 200 {
			break
		}
	}
	return out, nil
}

// Thread is a thread's root and its replies (with the tool calls bots made).
func (s *Service) Thread(ctx context.Context, convID, id string) (Message, []Message, error) {
	root, err := s.threadRoot(ctx, convID, id)
	if err != nil {
		return Message{}, nil, err
	}
	replies, err := s.threadReplies(ctx, root, true)
	return root, replies, err
}

var threadLock sync.Mutex

// recountThread brings a root's summary up to date.
func (s *Service) recountThread(ctx context.Context, convID, rootID string) {
	threadLock.Lock()
	defer threadLock.Unlock()
	root, err := s.store.GetMessage(ctx, convID, rootID)
	if err != nil {
		return
	}
	replies, err := s.threadReplies(ctx, root, false)
	if err != nil {
		return
	}
	info := ThreadInfo{}
	for i := len(replies) - 1; i >= 0; i-- {
		r := replies[i]
		if r.Kind != MsgMessage {
			continue
		}
		info.Count++
		if info.LastAt.IsZero() {
			info.LastAt = r.CreatedAt
		}
		name := labelOf(r)
		if len(info.People) < 3 && !containsStr(info.People, name) {
			info.People = append(info.People, name)
		}
	}
	if root.Data == nil {
		root.Data = map[string]any{}
	}
	if info.Count == 0 {
		if _, had := root.Data["thread_info"]; !had {
			return
		}
		delete(root.Data, "thread_info")
	} else {
		root.Data["thread_info"] = info
	}
	out, err := s.store.UpdateMessage(ctx, root)
	if err == nil {
		s.hub.Publish(Event{Type: MessageEdited, ConversationID: convID, Message: &out})
	}
}

// threadView narrows a bot's history to what it should read: in a thread,
// the conversation before the root, the root and the thread; otherwise the
// main timeline without thread replies.
func (s *Service) threadView(ctx context.Context, convID, root string, history []Message) []Message {
	out := history[:0:0]
	if root == "" {
		for _, m := range history {
			if ThreadOf(m) == "" {
				out = append(out, m)
			}
		}
		return out
	}
	r, err := s.store.GetMessage(ctx, convID, root)
	if err != nil {
		return history
	}
	haveRoot := false
	for _, m := range history {
		switch t := ThreadOf(m); {
		case m.ID == root:
			haveRoot = true
			out = append(out, m)
		case t == root:
			out = append(out, m)
		case t == "" && m.Seq < r.Seq:
			out = append(out, m)
		}
	}
	if !haveRoot { // the thread is longer than the history: start it at its root
		out = append([]Message{r}, out...)
	}
	return out
}
