package chat

// How many message searches run at once: a few per person (or, for a bot's
// recall, per conversation), and a limit for the whole server, so one
// person searching over and over can't tie up the server for everyone.
// Searches beyond that wait their turn, or give up when the request does.

import (
	"context"
	"runtime"
	"sync"
)

const searchesPerPerson = 2

var searchSlots = max(4, runtime.NumCPU())

type searchGate struct {
	once sync.Once
	all  chan struct{}
	mu   sync.Mutex
	who  map[string]*whoSlots
}

type whoSlots struct {
	ch    chan struct{}
	users int // waiting or searching (the entry goes when it's 0)
}

func (g *searchGate) init() {
	g.once.Do(func() {
		g.all = make(chan struct{}, searchSlots)
		g.who = map[string]*whoSlots{}
	})
}

// enter waits for a turn; the returned function ends it.
func (g *searchGate) enter(ctx context.Context, who string) (func(), error) {
	g.init()
	g.mu.Lock()
	w := g.who[who]
	if w == nil {
		w = &whoSlots{ch: make(chan struct{}, searchesPerPerson)}
		g.who[who] = w
	}
	w.users++
	g.mu.Unlock()
	leave := func() {
		g.mu.Lock()
		if w.users--; w.users == 0 {
			delete(g.who, who)
		}
		g.mu.Unlock()
	}
	select {
	case w.ch <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
	select {
	case g.all <- struct{}{}:
	case <-ctx.Done():
		<-w.ch
		leave()
		return nil, ctx.Err()
	}
	return func() {
		<-g.all
		<-w.ch
		leave()
	}, nil
}

// searcher is who a search counts against.
func searcher(q SearchQuery) string {
	if q.By != "" {
		return q.By
	}
	if q.ParticipantID != "" {
		return q.ParticipantKind + ":" + q.ParticipantID
	}
	return "conv:" + q.ConversationID
}
