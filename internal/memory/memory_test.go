package memory

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mcpserver/internal/ids"
)

// storeContract checks behaviour every Store must share. Session IDs are
// random so it can run against a shared, non-empty database.
func storeContract(t *testing.T, s Store) {
	ctx := context.Background()
	sid := "test-" + ids.New()
	other := "test-" + ids.New()

	add := func(session, content string, tags ...string) Item {
		t.Helper()
		it, err := s.AddMemory(ctx, session, Item{Content: content, Tags: tags, Metadata: map[string]string{"k": "v"}})
		if err != nil {
			t.Fatalf("AddMemory: %v", err)
		}
		return it
	}

	first := add(sid, "postgres connection pool settings", "db", "ops")
	add(sid, "lunch order for friday", "food")
	add(sid, "postgres vacuum schedule", "db", "DB") // duplicate tag, different case
	add(other, "postgres in another session")

	t.Run("validation", func(t *testing.T) {
		if _, err := s.AddMemory(ctx, "", Item{Content: "x"}); err == nil {
			t.Error("empty session accepted")
		}
		if _, err := s.AddMemory(ctx, sid, Item{Content: "  "}); err == nil {
			t.Error("blank content accepted")
		}
	})

	t.Run("returned item", func(t *testing.T) {
		if first.ID == "" || first.SessionID != sid || first.Timestamp.IsZero() || first.Vector != nil {
			t.Errorf("bad item: %+v", first)
		}
	})

	t.Run("recent is newest first", func(t *testing.T) {
		got, err := s.Recent(ctx, sid, 2)
		if err != nil {
			t.Fatal(err)
		}
		if contents(got)[0] != "postgres vacuum schedule" || len(got) != 2 {
			t.Errorf("recent = %v", contents(got))
		}
		if !reflect.DeepEqual(got[0].Tags, []string{"db"}) {
			t.Errorf("tags not deduped case-insensitively: %v", got[0].Tags)
		}
		if got[0].Metadata["k"] != "v" {
			t.Errorf("metadata lost: %v", got[0].Metadata)
		}
	})

	t.Run("ranked search stays in session", func(t *testing.T) {
		got, err := s.Search(ctx, sid, "postgres pool", nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		if c := contents(got); len(c) != 2 || c[0] != "postgres connection pool settings" {
			t.Errorf("search = %v", c)
		}
		if got[0].Score <= got[1].Score {
			t.Errorf("scores not descending: %v, %v", got[0].Score, got[1].Score)
		}
	})

	t.Run("tag filter requires all tags, case-insensitive", func(t *testing.T) {
		got, err := s.Search(ctx, sid, "", []string{"DB", "ops"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if c := contents(got); len(c) != 1 || c[0] != "postgres connection pool settings" {
			t.Errorf("tag filter = %v", c)
		}
		got, _ = s.Search(ctx, sid, "postgres", []string{"food"}, 10)
		if len(got) != 0 {
			t.Errorf("expected no hits, got %v", contents(got))
		}
	})

	t.Run("delete session", func(t *testing.T) {
		gone := "test-" + ids.New()
		add(gone, "first note")
		add(gone, "second note")
		n, err := s.DeleteSession(ctx, gone)
		if err != nil || n != 2 {
			t.Fatalf("DeleteSession = %d, %v", n, err)
		}
		if left, _ := s.Recent(ctx, gone, 10); len(left) != 0 {
			t.Fatalf("items left after delete: %v", contents(left))
		}
		if n, err := s.DeleteSession(ctx, gone); err != nil || n != 0 {
			t.Fatalf("second delete = %d, %v", n, err)
		}
		if other, _ := s.Recent(ctx, sid, 10); len(other) == 0 {
			t.Fatal("deleting one session touched another")
		}
	})

	t.Run("unknown session is empty", func(t *testing.T) {
		got, err := s.Recent(ctx, "test-nobody-"+ids.New(), 5)
		if err != nil || len(got) != 0 {
			t.Errorf("got %v, %v", got, err)
		}
	})
}

func contents(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Content
	}
	return out
}

func TestInMemoryContract(t *testing.T) {
	s, err := NewInMemory(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	storeContract(t, s)
}

func TestFilePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mem.json")
	s, _ := NewInMemory(nil, path)
	if _, err := s.AddMemory(context.Background(), "s", Item{Content: "persist me", Tags: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewInMemory(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := reopened.Search(context.Background(), "s", "persist", nil, 5)
	if len(got) != 1 {
		t.Fatalf("after reopen: %v", got)
	}
}

// Set MCP_TEST_MYSQL_DSN (e.g. "root:test@tcp(127.0.0.1:3306)/mcp_test") to
// run the same contract against a real MySQL or MariaDB.
func TestMySQLContract(t *testing.T) {
	dsn := os.Getenv("MCP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("MCP_TEST_MYSQL_DSN not set")
	}
	s, err := NewMySQL(context.Background(), dsn, MySQLOptions{Migrate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	storeContract(t, s)
}

func TestVectorRoundTrip(t *testing.T) {
	v := HashEmbedder{Dims: 8}.Embed("hello world hello")
	if got := DecodeVector(EncodeVector(v)); !reflect.DeepEqual(got, v) {
		t.Errorf("round trip: %v != %v", got, v)
	}
	if DecodeVector([]byte{1, 2, 3}) != nil {
		t.Error("odd-length blob should decode to nil")
	}
}

func TestNormalizeTags(t *testing.T) {
	got, err := normalizeTags([]string{" a ", "A", "", "b"})
	if err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("got %v, %v", got, err)
	}
}
