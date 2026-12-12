package chat

import (
	"context"
	"sync"
)

// Event is a live update for one conversation.
type Event struct {
	Type           string   `json:"type"` // message, typing, removed (messages), deleted (the conversation)
	ConversationID string   `json:"conversation_id"`
	Message        *Message `json:"message,omitempty"`
	// typing: who is busy (a bot, or a person creating a picture), what
	// they're doing ("thinking" or "painting"), and whether it started.
	Bot      string `json:"bot,omitempty"`
	User     string `json:"user,omitempty"`
	Name     string `json:"name,omitempty"`
	Activity string `json:"activity,omitempty"`
	Active   bool   `json:"active,omitempty"`
	// removed: the messages that were deleted.
	MessageIDs []string `json:"message_ids,omitempty"`
	// draft: a bot's reply as it's being written (Active), or the draft
	// being taken away (not Active). Long drafts carry only their end (Cut).
	Text string `json:"text,omitempty"`
	Cut  bool   `json:"cut,omitempty"`
	// read: how far User has read.
	Seq int64 `json:"seq,omitempty"`
	// draft: the thread the reply is being written in.
	Thread string `json:"thread,omitempty"`
}

// Hub fans out events to subscribers in this process. A subscriber that
// falls behind (its buffer full: a slow connection while a bot streams its
// draft) isn't left to miss events quietly: it's cut off, its channel
// closes, and the page reconnects and catches up from the store. Dropping
// events instead lost edits, reactions and "done typing" for good, so the
// page showed them only after switching conversations or reloading.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[*hubSub]struct{}
}

type hubSub struct {
	ch   chan Event
	once sync.Once
}

func (x *hubSub) end() { x.once.Do(func() { close(x.ch) }) }

func NewHub() *Hub { return &Hub{subs: map[string]map[*hubSub]struct{}{}} }

// hubBuffer is how many events a subscriber may be behind before it's cut off.
var hubBuffer = 256

// Subscribe returns a channel of events for a conversation and a cancel
// func. The channel closes when cancelled, or when the subscriber fell
// behind and should catch up from the store and subscribe again.
func (h *Hub) Subscribe(convID string) (<-chan Event, func()) {
	x := &hubSub{ch: make(chan Event, hubBuffer)}
	h.mu.Lock()
	if h.subs[convID] == nil {
		h.subs[convID] = map[*hubSub]struct{}{}
	}
	h.subs[convID][x] = struct{}{}
	h.mu.Unlock()
	return x.ch, func() {
		h.mu.Lock()
		h.drop(convID, x)
		h.mu.Unlock()
		x.end()
	}
}

func (h *Hub) drop(convID string, x *hubSub) {
	delete(h.subs[convID], x)
	if len(h.subs[convID]) == 0 {
		delete(h.subs, convID)
	}
}

func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for x := range h.subs[e.ConversationID] {
		select {
		case x.ch <- e:
		default: // behind: cut off, so it catches up rather than miss this
			h.drop(e.ConversationID, x)
			x.end()
		}
	}
}

// Subscribe exposes the service's hub.
func (s *Service) Subscribe(convID string) (<-chan Event, func()) { return s.hub.Subscribe(convID) }

// append stores a message and publishes it.
func (s *Service) append(ctx context.Context, m Message) (Message, error) {
	// Nothing readable goes into an encrypted chat: not pictures, stand-in
	// replies or anything else the server would write in the clear.
	if m.Kind != MsgEvent && !IsEncrypted(m) && s.EncryptedConversation(m.ConversationID) {
		return Message{}, inputErr("this chat is end-to-end encrypted, so that can't be posted in it")
	}
	thread := ""
	if t := threadFrom(ctx); t != "" && m.Kind != MsgEvent {
		thread = t
		data := map[string]any{"thread": t}
		for k, v := range m.Data {
			data[k] = v
		}
		m.Data = data
	}
	out, err := s.store.AppendMessage(ctx, m)
	if err == nil {
		s.hub.Publish(Event{Type: "message", ConversationID: out.ConversationID, Message: &out})
		if thread != "" && out.Kind == MsgMessage {
			s.recountThread(ctx, out.ConversationID, thread)
		}
		s.autoOnMessage(out)
		s.embedMessage(out)
		s.activityOnMessage(ctx, out)
		s.alertOnMessage(ctx, out) // keyword alerts (alerts.go)
		s.countMessage(out)
		s.listenersMu.RLock()
		for _, fn := range s.listeners {
			fn(out)
		}
		s.listenersMu.RUnlock()
	}
	return out, err
}

// OnMessage calls fn with every message stored (it must return quickly), for
// things like email notifications.
func (s *Service) OnMessage(fn func(Message)) {
	s.listenersMu.Lock()
	s.listeners = append(s.listeners, fn)
	s.listenersMu.Unlock()
}

// event stores a system notice such as "Ann joined".
func (s *Service) event(ctx context.Context, convID, text string, data map[string]any) {
	if _, err := s.append(ctx, Message{
		ConversationID: convID, AuthorKind: KindSystem, AuthorID: "system",
		Kind: MsgEvent, Content: text, Data: data,
	}); err != nil {
		s.log.Printf("chat: event in %s: %v", convID, err)
	}
}

func (s *Service) typing(convID string, b Bot, active bool) {
	s.activity(convID, KindBot, b.Name, b.Label(), activityThinking, active)
}

func (s *Service) activity(convID, kind, id, name, what string, active bool) {
	e := Event{Type: "typing", ConversationID: convID, Name: name, Activity: what, Active: active}
	if kind == KindBot {
		e.Bot = id
	} else {
		e.User = id
	}
	s.hub.Publish(e)
}
