package activity

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPrune(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "a.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Add(Entry{At: time.Now().Add(-48 * time.Hour), Action: "old"}); err != nil {
		t.Fatalf("l.Add: %v", err)
	}
	if err := l.Add(Entry{Action: "new"}); err != nil {
		t.Fatalf("l.Add: %v", err)
	}
	if n, err := l.Prune(time.Now().Add(-24 * time.Hour)); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if err := l.Add(Entry{Action: "after"}); err != nil {
		t.Fatalf("l.Add: %v", err)
	}
	got, _ := l.Read(Filter{})
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	for _, e := range got {
		if e.Action == "old" {
			t.Fatal("old entry kept")
		}
	}
}
