package chat

import (
	"context"
	"testing"
	"time"
)

// Read positions show at once, reach the store in one batch, and a deletion
// (of a conversation, or someone going private) can't be undone by a batch
// saved after it.
func TestReadMarksBatched(t *testing.T) {
	old := lazyFlushEvery
	lazyFlushEvery = time.Hour // only explicit saves in this test
	defer func() { lazyFlushEvery = old }()
	dir := t.TempDir()
	svc, fs := fileService(t, dir)
	ctx := context.Background()
	a, _ := fs.CreateConversation(ctx, Conversation{Title: "a"})
	b, _ := fs.CreateConversation(ctx, Conversation{Title: "b"})

	fs.mu.Lock()
	before := fs.written
	fs.mu.Unlock()
	for i := int64(1); i <= 20; i++ {
		_ = svc.MarkRead(ctx, a.ID, "ann", i)
	}
	_ = svc.MarkRead(ctx, a.ID, "ann", 3) // never backwards
	_ = svc.MarkRead(ctx, b.ID, "ann", 7)
	_ = svc.MarkRead(ctx, b.ID, "bo", 2)
	if r := svc.Reads(a.ID); r["ann"].Seq != 20 {
		t.Fatalf("read position not shown at once: %+v", r)
	}
	fs.mu.Lock()
	after := fs.written
	fs.mu.Unlock()
	if after != before {
		t.Fatalf("%d changes written before the batch was due", after-before)
	}

	// Deleting b, and bo going private, drop what was waiting for them.
	if err := svc.recDelPrefix(ctx, recRead, b.ID+"/"); err != nil {
		t.Fatal(err)
	}
	if err := svc.FlushRecords(ctx); err != nil {
		t.Fatal(err)
	}
	recs, _ := fs.Records(ctx, recRead, "")
	if len(recs) != 1 || recs[a.ID+"/ann"] == "" {
		t.Fatalf("saved %v, want only ann's place in a", recs)
	}
	fs.mu.Lock()
	if n := fs.written - after; n != 2 { // the deletion, and ann's newest place
		t.Errorf("%d changes, want 2 (the deletion, and only the newest place)", n)
	}
	fs.mu.Unlock()

	_ = svc.MarkRead(ctx, a.ID, "bo", 4)
	if err := svc.SetPrivate(ctx, "bo", true); err != nil {
		t.Fatal(err)
	}
	_ = svc.FlushRecords(ctx)
	recs, _ = fs.Records(ctx, recRead, "")
	if _, ok := recs[a.ID+"/bo"]; ok {
		t.Fatal("a private person's read position was saved")
	}

	// What was saved is there after a restart; what's waiting is saved on
	// the way out.
	_ = svc.MarkRead(ctx, a.ID, "ann", 25)
	if err := svc.FlushRecords(ctx); err != nil {
		t.Fatal(err)
	}
	fs.Close()
	svc2, fs2 := fileService(t, dir)
	defer fs2.Close()
	if r := svc2.Reads(a.ID); r["ann"].Seq != 25 {
		t.Fatalf("after a restart: %+v", r)
	}
}

// The batch is saved by itself when it's due.
func TestReadMarksSavedWhenDue(t *testing.T) {
	old := lazyFlushEvery
	lazyFlushEvery = 20 * time.Millisecond
	defer func() { lazyFlushEvery = old }()
	svc, fs := fileService(t, t.TempDir())
	defer fs.Close()
	ctx := context.Background()
	c, _ := fs.CreateConversation(ctx, Conversation{Title: "a"})
	_ = svc.MarkRead(ctx, c.ID, "ann", 3)
	for i := 0; i < 200; i++ {
		if recs, _ := fs.Records(ctx, recRead, ""); len(recs) == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the batch was never saved")
}
