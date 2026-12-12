package chat

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

// Changes arriving together share flushes, and every change reported done
// is there after a restart, compactions included.
func TestFileStoreGroupCommit(t *testing.T) {
	old := compactAtBytes
	compactAtBytes = 64 << 10 // a few compactions along the way
	defer func() { compactAtBytes = old }()
	dir := t.TempDir()
	fs, err := OpenFileStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c, err := fs.CreateConversation(ctx, Conversation{Title: "busy"})
	if err != nil {
		t.Fatal(err)
	}
	const writers, each = 20, 45 // within one page of messages
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := map[string]bool{}
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				m, err := fs.AppendMessage(ctx, Message{ConversationID: c.ID, AuthorKind: "user", AuthorID: "u", Kind: MsgMessage, Content: fmt.Sprintf("w%d m%d", w, i)})
				if err != nil {
					t.Error(err)
					return
				}
				if err := fs.PutRecord(ctx, "t", m.ID, "x"); err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				done[m.ID] = true
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()
	fs.mu.Lock()
	flushes, written := fs.flushes, fs.written
	fs.mu.Unlock()
	t.Logf("%d lines, %d flushes", written, flushes)
	if flushes >= uint64(writers*each*2) {
		t.Errorf("%d flushes for %d changes: none were shared", flushes, writers*each*2)
	}
	if err := fs.Close(); err != nil {
		t.Fatal(err)
	}
	fs2, err := OpenFileStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fs2.Close()
	msgs, err := fs2.ListMessages(ctx, c.ID, MessageQuery{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	recs, _ := fs2.Records(ctx, "t", "")
	if len(msgs) != len(done) || len(recs) != len(done) {
		t.Fatalf("after a restart: %d messages and %d records, want %d", len(msgs), len(recs), len(done))
	}
	for _, m := range msgs {
		if !done[m.ID] {
			t.Fatalf("unexpected message %s", m.ID)
		}
	}
}

// A closed store refuses changes.
func TestFileStoreClosedRefuses(t *testing.T) {
	fs, err := OpenFileStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs.Close()
	if err := fs.SetSetting(context.Background(), "a", "b"); err == nil {
		t.Fatal("a closed store took a change")
	}
}
