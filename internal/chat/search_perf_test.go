package chat

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mcpserver/internal/memory"
)

// Compact vectors score exactly as the whole ones did.
func TestCompactVectorsScoreTheSame(t *testing.T) {
	e := memory.HashEmbedder{}
	texts := []string{"", "hello", "the meeting notes are in the shared drive", "budget budget budget for Q3 and Q4 planning", "日本語のテキスト and some English"}
	q := e.Embed("where are the meeting notes for budget planning")
	for _, tx := range texts {
		v := e.Embed(tx)
		if got, want := compactOf(v).dot(q), memory.Cosine(q, v); got != want {
			t.Errorf("%q: %v, want %v", tx, got, want)
		}
	}
	dense := make([]float32, 8)
	for i := range dense {
		dense[i] = float32(i+1) / 10
	}
	c := compactOf(dense)
	if c.dense == nil {
		t.Fatal("a full vector was split up")
	}
	if c.dot(dense) != memory.Cosine(dense, dense) || c.dot(dense[:4]) != 0 {
		t.Fatal("a whole vector scores differently")
	}
	if compactOf(e.Embed("hello world")).idx == nil {
		t.Fatal("a mostly-empty vector was kept whole")
	}
}

// Search finds the same messages it did, newest first among equals, and
// looks only through the newest memScanLimit.
func TestMemSearchRanks(t *testing.T) {
	s := NewMemStore(nil)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, Conversation{Title: "a"})
	add := func(text string) Message {
		m, err := s.AppendMessage(ctx, Message{ConversationID: c.ID, AuthorKind: "user", AuthorID: "u", Kind: MsgMessage, Content: text})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	old := add("the quarterly budget review")
	add("lunch at noon")
	newer := add("the quarterly budget review")
	add("budget")
	hits, err := s.SearchMessages(ctx, SearchQuery{Query: "quarterly budget review", ConversationID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 3 || hits[0].ID != newer.ID || hits[1].ID != old.ID || hits[0].Score <= hits[2].Score {
		t.Fatalf("hits: %+v", hits)
	}
	if hits[0].vec != nil || hits[0].Vector != nil {
		t.Fatal("a vector was handed out")
	}
	// Edited text is found by its new words.
	newer.Content = "rescheduled to friday"
	if _, err := s.UpdateMessage(ctx, newer); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.SearchMessages(ctx, SearchQuery{Query: "rescheduled friday", ConversationID: c.ID}); len(hits) != 1 || hits[0].ID != newer.ID {
		t.Fatalf("after an edit: %+v", hits)
	}
}

// Searches beyond a person's share wait; others still get theirs; a
// search that's given up on leaves its place.
func TestSearchGate(t *testing.T) {
	var g searchGate
	ctx := context.Background()
	var ends []func()
	for i := 0; i < searchesPerPerson; i++ {
		end, err := g.enter(ctx, "user:ann")
		if err != nil {
			t.Fatal(err)
		}
		ends = append(ends, end)
	}
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if _, err := g.enter(short, "user:ann"); err == nil {
		t.Fatal("ann got a third search at once")
	}
	end, err := g.enter(ctx, "user:bo")
	if err != nil {
		t.Fatal("bo had to wait for ann:", err)
	}
	end()
	got := make(chan struct{})
	go func() {
		e, err := g.enter(ctx, "user:ann")
		if err == nil {
			e()
		}
		close(got)
	}()
	ends[0]()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("a waiting search never got its turn")
	}
	ends[1]()
	g.mu.Lock()
	left := len(g.who)
	g.mu.Unlock()
	if left != 0 || len(g.all) != 0 {
		t.Fatalf("%d people and %d searches left over", left, len(g.all))
	}

	// Never more than searchSlots at once, whoever's searching.
	var now, most int32
	var wg sync.WaitGroup
	for i := 0; i < searchSlots*3; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e, err := g.enter(ctx, fmt.Sprint("user:", i))
			if err != nil {
				t.Error(err)
				return
			}
			n := atomic.AddInt32(&now, 1)
			for {
				m := atomic.LoadInt32(&most)
				if n <= m || atomic.CompareAndSwapInt32(&most, m, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			atomic.AddInt32(&now, -1)
			e()
		}(i)
	}
	wg.Wait()
	if int(most) > searchSlots {
		t.Fatalf("%d searches at once, limit %d", most, searchSlots)
	}
}

// How long a search over a large store takes (go test -run X -bench
// MemSearch); not run by default.
func BenchmarkMemSearch(b *testing.B) {
	s := NewMemStore(nil)
	ctx := context.Background()
	words := []string{"budget", "meeting", "notes", "release", "deploy", "server", "lunch", "friday", "review", "design", "customer", "ticket", "invoice", "laptop", "backup"}
	r := rand.New(rand.NewSource(1))
	var convs []string
	for i := 0; i < 50; i++ {
		c, _ := s.CreateConversation(ctx, Conversation{Title: fmt.Sprint(i), Participants: []Participant{{Kind: KindUser, ID: "ann"}}})
		convs = append(convs, c.ID)
	}
	for i := 0; i < 100000; i++ {
		text := ""
		for j := 0; j < 12; j++ {
			text += words[r.Intn(len(words))] + fmt.Sprint(r.Intn(40)) + " "
		}
		_, _ = s.AppendMessage(ctx, Message{ConversationID: convs[i%len(convs)], AuthorKind: "user", AuthorID: "ann", Kind: MsgMessage, Content: text})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = s.SearchMessages(ctx, SearchQuery{Query: "budget3 review7 friday", ParticipantKind: KindUser, ParticipantID: "ann"})
	}
}
