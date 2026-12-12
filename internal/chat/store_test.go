package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/ids"
	"mcpserver/internal/imagegen"
	"mcpserver/internal/memory"
	"mcpserver/internal/tts"
)

// storeContract is run against every Store implementation. IDs are random so
// it can run against a shared, non-empty database.
func storeContract(t *testing.T, s Store) {
	ctx := context.Background()
	alice := "alice-" + ids.New()
	bob := "bob-" + ids.New()
	botName := "bot_" + ids.New()[:8]
	temp := 0.3

	t.Run("bots", func(t *testing.T) {
		b, err := s.UpsertBot(ctx, Bot{Name: botName, Backend: "echo", Tools: []string{"uuid"}, Temperature: &temp})
		if err != nil {
			t.Fatal(err)
		}
		if b.CreatedAt.IsZero() || b.Temperature == nil || *b.Temperature != 0.3 {
			t.Fatalf("bad bot: %+v", b)
		}
		time.Sleep(2 * time.Millisecond)
		b2, err := s.UpsertBot(ctx, Bot{Name: botName, Backend: "echo", SystemPrompt: "v2"})
		if err != nil {
			t.Fatal(err)
		}
		if !b2.CreatedAt.Equal(b.CreatedAt) || !b2.UpdatedAt.After(b.UpdatedAt) || b2.SystemPrompt != "v2" {
			t.Fatalf("upsert didn't update in place: %+v vs %+v", b2, b)
		}
		got, err := s.GetBot(ctx, botName)
		if err != nil || got.SystemPrompt != "v2" {
			t.Fatalf("get: %+v %v", got, err)
		}
		if _, err := s.GetBot(ctx, "nope_"+ids.New()[:8]); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing bot: %v", err)
		}
	})

	var conv1, conv2 Conversation
	t.Run("conversations", func(t *testing.T) {
		var err error
		conv1, err = s.CreateConversation(ctx, Conversation{
			Title:    "first",
			Metadata: map[string]string{"channel": "web"},
			Participants: []Participant{
				{Kind: KindUser, ID: alice, Name: "Alice"},
				{Kind: KindBot, ID: botName},
				{Kind: KindUser, ID: alice, Name: "dup"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(conv1.Participants) != 2 {
			t.Fatalf("duplicate participant kept: %+v", conv1.Participants)
		}
		time.Sleep(2 * time.Millisecond)
		conv2, _ = s.CreateConversation(ctx, Conversation{Title: "second",
			Participants: []Participant{{Kind: KindUser, ID: bob, Name: "Bob"}}})

		if err := s.AddParticipant(ctx, conv2.ID, Participant{Kind: KindUser, ID: alice, Name: "Alice"}); err != nil {
			t.Fatal(err)
		}
		if err := s.AddParticipant(ctx, conv2.ID, Participant{Kind: KindUser, ID: alice}); err != nil {
			t.Fatal(err) // re-adding is a no-op and keeps the name
		}
		if err := s.AddParticipant(ctx, "missing-"+ids.New(), Participant{Kind: KindUser, ID: alice}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("add to missing conversation: %v", err)
		}
		got, err := s.GetConversation(ctx, conv2.ID)
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := got.find(KindUser, alice); !ok || p.Name != "Alice" || len(got.Participants) != 2 {
			t.Fatalf("participants: %+v", got.Participants)
		}
		c1, _ := s.GetConversation(ctx, conv1.ID)
		if c1.Metadata["channel"] != "web" {
			t.Fatalf("metadata: %+v", c1.Metadata)
		}

		list, err := s.ListConversations(ctx, ConversationFilter{ParticipantKind: KindUser, ParticipantID: alice})
		if err != nil || len(list) != 2 || list[0].ID != conv2.ID {
			t.Fatalf("alice's conversations (newest first): %+v %v", titles(list), err)
		}
		list, _ = s.ListConversations(ctx, ConversationFilter{ParticipantKind: KindUser, ParticipantID: bob})
		if len(list) != 1 || list[0].ID != conv2.ID {
			t.Fatalf("bob's conversations: %v", titles(list))
		}
		page, _ := s.ListConversations(ctx, ConversationFilter{ParticipantKind: KindUser, ParticipantID: alice, Before: list[0].UpdatedAt})
		if len(page) != 1 || page[0].ID != conv1.ID {
			t.Fatalf("cursor page: %v", titles(page))
		}
	})

	t.Run("messages", func(t *testing.T) {
		post := func(c Conversation, kind, id, name, msgKind, content string) Message {
			t.Helper()
			m, err := s.AppendMessage(ctx, Message{ConversationID: c.ID, AuthorKind: kind, AuthorID: id,
				AuthorName: name, Kind: msgKind, Content: content, Data: map[string]any{"n": 1}})
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		m1 := post(conv1, KindUser, alice, "Alice", MsgMessage, "my postgres pool keeps timing out")
		post(conv1, KindBot, botName, "", MsgToolCall, "uuid {}")
		post(conv1, KindBot, botName, "", MsgMessage, "try raising max connections")
		post(conv1, KindUser, alice, "Alice", MsgMessage, "thanks, what about lunch")
		post(conv2, KindUser, bob, "Bob", MsgMessage, "postgres vacuum question")

		if m1.Seq == 0 || m1.ID == "" || m1.CreatedAt.IsZero() || m1.Data["n"] != float64(1) {
			t.Fatalf("bad message: %+v", m1)
		}

		all, err := s.ListMessages(ctx, conv1.ID, MessageQuery{})
		if err != nil || len(all) != 3 || all[0].ID != m1.ID {
			t.Fatalf("list (no tools, oldest first): %v %v", contents(all), err)
		}
		withTools, _ := s.ListMessages(ctx, conv1.ID, MessageQuery{IncludeTools: true})
		if len(withTools) != 4 {
			t.Fatalf("with tools: %v", contents(withTools))
		}
		last2, _ := s.ListMessages(ctx, conv1.ID, MessageQuery{Limit: 2})
		if len(last2) != 2 || last2[1].Content != "thanks, what about lunch" {
			t.Fatalf("last 2: %v", contents(last2))
		}
		before, _ := s.ListMessages(ctx, conv1.ID, MessageQuery{BeforeSeq: last2[0].Seq})
		if len(before) != 1 || before[0].ID != m1.ID {
			t.Fatalf("before cursor: %v", contents(before))
		}
		if _, err := s.ListMessages(ctx, "missing-"+ids.New(), MessageQuery{}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing conversation: %v", err)
		}
		if _, err := s.AppendMessage(ctx, Message{ConversationID: "missing-" + ids.New(), AuthorKind: KindUser,
			AuthorID: alice, Kind: MsgMessage, Content: "x"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("append to missing conversation: %v", err)
		}

		hits, err := s.SearchMessages(ctx, SearchQuery{Query: "postgres pool", ConversationID: conv1.ID})
		if err != nil || len(hits) == 0 || hits[0].ID != m1.ID {
			t.Fatalf("conversation search: %v %v", contents(hits), err)
		}
		hits, _ = s.SearchMessages(ctx, SearchQuery{Query: "postgres", ParticipantKind: KindUser, ParticipantID: bob})
		if len(hits) != 1 || hits[0].Content != "postgres vacuum question" {
			t.Fatalf("bob can only see his conversations: %v", contents(hits))
		}
		hits, _ = s.SearchMessages(ctx, SearchQuery{Query: "postgres", ParticipantKind: KindUser, ParticipantID: alice})
		if len(hits) != 2 {
			t.Fatalf("alice is in both conversations: %v", contents(hits))
		}
		if _, err := s.SearchMessages(ctx, SearchQuery{Query: "x"}); err == nil {
			t.Fatal("unscoped search should fail")
		}
	})

	t.Run("deletes", func(t *testing.T) {
		if err := s.DeleteConversation(ctx, conv2.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetConversation(ctx, conv2.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted conversation still there: %v", err)
		}
		if err := s.DeleteBot(ctx, botName); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteBot(ctx, botName); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second delete: %v", err)
		}
		_ = s.DeleteConversation(ctx, conv1.ID)
	})
}

func titles(cs []Conversation) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Title
	}
	return out
}

func contents(ms []Message) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.Content
	}
	return out
}

func TestMemStoreContract(t *testing.T) {
	storeContract(t, NewMemStore(nil))
}

// Set MCP_TEST_MYSQL_DSN to run the same contract against MySQL/MariaDB.
func TestMySQLStoreContract(t *testing.T) {
	dsn := os.Getenv("MCP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("MCP_TEST_MYSQL_DSN not set")
	}
	mem, err := memory.NewMySQL(context.Background(), dsn, memory.MySQLOptions{Migrate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	s, err := NewMySQLStore(context.Background(), mem.DB(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	storeContract(t, s)
}

// loungeContract covers users, rooms, direct conversations and paging forward.
func loungeContract(t *testing.T, s Store) {
	ctx := context.Background()
	uid := "u-" + ids.New()[:8]

	t.Run("records", func(t *testing.T) {
		kind := "test-" + uid
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		big := strings.Repeat("x", 100_000) // more than a setting holds in MySQL
		must(s.PutRecord(ctx, kind, "a/1", "one"))
		must(s.PutRecord(ctx, kind, "a/2", big))
		must(s.PutRecord(ctx, kind, "a_b/1", "under")) // _ and % aren't wildcards
		must(s.PutRecord(ctx, kind, "b/1", "other"))
		must(s.PutRecord(ctx, kind, "a/1", "uno")) // replaces
		got, err := s.Records(ctx, kind, "a/")
		if err != nil || len(got) != 2 || got["a/1"] != "uno" || got["a/2"] != big {
			t.Fatalf("%d records, %v", len(got), err)
		}
		must(s.DeleteRecord(ctx, kind, "a/1"))
		must(s.DeleteRecords(ctx, kind, "a_"))
		got, _ = s.Records(ctx, kind, "")
		if len(got) != 2 || got["a/2"] == "" || got["b/1"] != "other" {
			t.Fatalf("after deletes: %v keys", len(got))
		}
		must(s.DeleteRecords(ctx, kind, ""))
		if got, _ := s.Records(ctx, kind, ""); len(got) != 0 {
			t.Fatal("not all deleted")
		}
	})

	t.Run("users", func(t *testing.T) {
		u, err := s.CreateUser(ctx, User{ID: uid, DisplayName: "Ann", PasswordHash: "h1",
			Profile: Profile{Avatar: "🦊", Color: "#aa3300", Persona: "curious", Traits: []string{"kind"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateUser(ctx, User{ID: uid}); !errors.Is(err, ErrExists) {
			t.Fatalf("duplicate user: %v", err)
		}
		u.DisplayName, u.Persona, u.PasswordHash = "Ann B", "very curious", "SHOULD-NOT-CHANGE"
		if _, err := s.UpdateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetUser(ctx, uid)
		if err != nil || got.DisplayName != "Ann B" || got.Persona != "very curious" || got.Traits[0] != "kind" || got.PasswordHash != "h1" {
			t.Fatalf("user after update: %+v %v", got, err)
		}
		if _, err := s.UpdateUser(ctx, User{ID: "nobody-" + ids.New()}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("update missing user: %v", err)
		}
		list, _ := s.ListUsers(ctx, 1000)
		found := false
		for _, x := range list {
			found = found || x.ID == uid
		}
		if !found {
			t.Fatal("ListUsers missing new user")
		}
	})

	t.Run("image generators", func(t *testing.T) {
		name := "gen_" + ids.New()[:8]
		c, err := s.UpsertImageBackend(ctx, imagegen.Config{Name: name, Kind: "a1111", URL: "http://h:7860", Password: "pw", Width: 1024})
		if err != nil || c.CreatedAt.IsZero() {
			t.Fatalf("upsert: %+v %v", c, err)
		}
		time.Sleep(2 * time.Millisecond)
		c.Width = 768
		c2, _ := s.UpsertImageBackend(ctx, c)
		if !c2.CreatedAt.Equal(c.CreatedAt) || c2.Width != 768 || c2.Password != "pw" {
			t.Fatalf("update: %+v", c2)
		}
		list, _ := s.ListImageBackends(ctx)
		found := false
		for _, x := range list {
			found = found || x.Name == name
		}
		if !found {
			t.Fatal("not listed")
		}
		if err := s.DeleteImageBackend(ctx, name); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetImageBackend(ctx, name); !errors.Is(err, ErrNotFound) {
			t.Fatalf("after delete: %v", err)
		}
	})

	t.Run("voice servers", func(t *testing.T) {
		name := "tts_" + ids.New()[:8]
		if _, err := s.UpsertTTSBackend(ctx, tts.Config{Name: name, Kind: "silero_api", URL: "http://h:8001"}); err != nil {
			t.Fatal(err)
		}
		c, err := s.GetTTSBackend(ctx, name)
		if err != nil || c.URL != "http://h:8001" || c.CreatedAt.IsZero() {
			t.Fatalf("get: %+v %v", c, err)
		}
		if list, _ := s.ListTTSBackends(ctx); len(list) == 0 {
			t.Fatal("not listed")
		}
		if err := s.DeleteTTSBackend(ctx, name); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetTTSBackend(ctx, name); !errors.Is(err, ErrNotFound) {
			t.Fatalf("after delete: %v", err)
		}
	})

	t.Run("rooms and filters", func(t *testing.T) {
		pub, err := s.CreateConversation(ctx, Conversation{Kind: ConvRoom, Visibility: VisPublic, Title: "Jazz",
			Description: "late night", CreatedBy: uid, Participants: []Participant{{Kind: KindUser, ID: uid}}})
		if err != nil {
			t.Fatal(err)
		}
		priv, _ := s.CreateConversation(ctx, Conversation{Kind: ConvRoom, Visibility: VisPrivate, Title: "Secret",
			Participants: []Participant{{Kind: KindUser, ID: uid}}})
		got, _ := s.GetConversation(ctx, pub.ID)
		if got.Kind != ConvRoom || got.Visibility != VisPublic || got.Description != "late night" || got.CreatedBy != uid {
			t.Fatalf("room fields: %+v", got)
		}
		rooms, _ := s.ListConversations(ctx, ConversationFilter{Kind: ConvRoom, Visibility: VisPublic, Limit: 200})
		var sawPub, sawPriv bool
		for _, r := range rooms {
			sawPub = sawPub || r.ID == pub.ID
			sawPriv = sawPriv || r.ID == priv.ID
		}
		if !sawPub || sawPriv {
			t.Fatalf("public room filter: pub=%v priv=%v", sawPub, sawPriv)
		}
		if err := s.RemoveParticipant(ctx, priv.ID, KindUser, uid); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveParticipant(ctx, priv.ID, KindUser, uid); !errors.Is(err, ErrNotFound) {
			t.Fatalf("remove twice: %v", err)
		}
		_ = s.DeleteConversation(ctx, pub.ID)
		_ = s.DeleteConversation(ctx, priv.ID)
	})

	t.Run("direct", func(t *testing.T) {
		key := "direct:test|" + ids.New()
		d, err := s.CreateConversation(ctx, Conversation{Kind: ConvDirect, Visibility: VisPrivate, DirectKey: key,
			Participants: []Participant{{Kind: KindUser, ID: uid}, {Kind: KindBot, ID: "b"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateConversation(ctx, Conversation{Kind: ConvDirect, DirectKey: key}); !errors.Is(err, ErrExists) {
			t.Fatalf("duplicate direct: %v", err)
		}
		got, err := s.GetDirect(ctx, key)
		if err != nil || got.ID != d.ID || len(got.Participants) != 2 {
			t.Fatalf("GetDirect: %+v %v", got, err)
		}
		if _, err := s.GetDirect(ctx, key+"x"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing direct: %v", err)
		}

		var seqs []int64
		for i := 0; i < 5; i++ {
			m, _ := s.AppendMessage(ctx, Message{ConversationID: d.ID, AuthorKind: KindUser, AuthorID: uid, Kind: MsgMessage, Content: "m"})
			seqs = append(seqs, m.Seq)
		}
		if _, err := s.AppendMessage(ctx, Message{ConversationID: d.ID, AuthorKind: KindSystem, AuthorID: "system", Kind: MsgEvent, Content: "joined"}); err != nil {
			t.Fatalf("s.AppendMessage: %v", err)
		}
		all, _ := s.ListMessages(ctx, d.ID, MessageQuery{})
		if got, err := s.GetMessage(ctx, d.ID, all[2].ID); err != nil || got.Seq != seqs[2] {
			t.Fatalf("GetMessage: %+v %v", got, err)
		}
		if _, err := s.GetMessage(ctx, d.ID, ids.New()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("GetMessage missing: %v", err)
		}
		after, _ := s.ListMessages(ctx, d.ID, MessageQuery{AfterSeq: seqs[1], Limit: 2})
		if len(after) != 2 || after[0].Seq != seqs[2] || after[1].Seq != seqs[3] {
			t.Fatalf("after cursor: %+v", after)
		}
		withEvents, _ := s.ListMessages(ctx, d.ID, MessageQuery{AfterSeq: seqs[4], IncludeTools: true})
		if len(withEvents) != 1 || withEvents[0].Kind != MsgEvent {
			t.Fatalf("event after last message: %+v", withEvents)
		}
		_ = s.DeleteConversation(ctx, d.ID)
		if _, err := s.GetDirect(ctx, key); !errors.Is(err, ErrNotFound) {
			t.Fatalf("direct key should be freed by delete: %v", err)
		}
	})
	t.Run("usage counts", func(t *testing.T) {
		sc := "bot:usage-test-" + fmt.Sprint(time.Now().UnixNano())
		other := sc + "-other"
		for _, x := range []string{sc, other} {
			if err := s.AddUsage(ctx, x, "2026-11-06", TokenCount{In: 10, Out: 5}); err != nil {
				t.Fatal(err)
			}
			if err := s.AddUsage(ctx, x, "2026-11", TokenCount{In: 10, Out: 5}); err != nil {
				t.Fatalf("s.AddUsage: %v", err)
			}
		}
		list, err := s.UsageScopes(ctx)
		if err != nil || !slices.Contains(list, sc) || !slices.Contains(list, other) {
			t.Fatalf("scopes: %v %v", list, err)
		}
		if err := s.DeleteUsage(ctx, sc); err != nil {
			t.Fatal(err)
		}
		if u, _ := s.GetUsage(ctx, sc, "2026-11"); u.InputTokens != 0 {
			t.Fatal("not deleted")
		}
		if u, _ := s.GetUsage(ctx, other, "2026-11"); u.InputTokens != 10 {
			t.Fatal("deleted the wrong scope")
		}
		if err := s.AddUsage(ctx, other, "2026-11", TokenCount{In: 100, Out: 1, CacheRead: 60, CacheWrite: 30}); err != nil {
			t.Fatal(err)
		}
		if err := s.AddUsage(ctx, other, "2026-11", TokenCount{In: 100, CacheRead: 60}); err != nil {
			t.Fatal(err)
		}
		u, _ := s.GetUsage(ctx, other, "2026-11")
		rows, _ := s.ListUsage(ctx, "2026-11")
		listed := UsageRow{}
		for _, r := range rows {
			if r.Scope == other {
				listed = r
			}
		}
		if u.InputTokens != 210 || u.CacheReadTokens != 120 || u.CacheWriteTokens != 30 || u.Calls != 3 || listed != u {
			t.Fatalf("cache counts: %+v listed %+v", u, listed)
		}
		if err := s.DeleteUsage(ctx, other); err != nil {
			t.Fatalf("s.DeleteUsage: %v", err)
		}
	})
}

func TestMemStoreLoungeContract(t *testing.T) { loungeContract(t, NewMemStore(nil)) }

func TestMySQLStoreLoungeContract(t *testing.T) {
	dsn := os.Getenv("MCP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("MCP_TEST_MYSQL_DSN not set")
	}
	mem, err := memory.NewMySQL(context.Background(), dsn, memory.MySQLOptions{Migrate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	s, err := NewMySQLStore(context.Background(), mem.DB(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	loungeContract(t, s)
}

// Set MCP_TEST_MYSQL_DSN to check that MySQL dumps and loads (backups and
// moving between stores) give back the same data, and that edits work.
func TestMySQLDumpLoad(t *testing.T) {
	dsn := os.Getenv("MCP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("MCP_TEST_MYSQL_DSN not set")
	}
	mem, err := memory.NewMySQL(context.Background(), dsn, memory.MySQLOptions{Migrate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	my, err := NewMySQLStore(context.Background(), mem.DB(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	updateContract(t, my)
	// A file store's data, loaded into MySQL and dumped again, is the same.
	svc, fs := fileService(t, t.TempDir())
	scenario(t, context.Background(), svc, fs)
	d, _ := fs.Dump(context.Background())
	if err := my.Load(context.Background(), d, true); err != nil {
		t.Fatal(err)
	}
	if got, want := dumpJSON(t, my), dumpJSON(t, fs); got != want {
		t.Fatalf("MySQL round trip differs:\n%s", firstDiff(want, got))
	}
	// New messages are numbered after the loaded ones.
	back, _ := my.Dump(context.Background())
	m, err := my.AppendMessage(context.Background(), Message{ConversationID: back.Convs[0].ID, AuthorKind: KindUser, AuthorID: "ann", Kind: MsgMessage, Content: "after"})
	if err != nil || m.Seq <= d.Seq {
		t.Fatalf("seq after load: %d (loaded up to %d) %v", m.Seq, d.Seq, err)
	}
	if err := my.Load(context.Background(), d, false); err != ErrNotEmpty {
		t.Errorf("load over data: %v", err)
	}
}

// Times the stores keep are to the microsecond, in every store, so a token's
// expiry or a room's archiving time is the same whichever store holds it and
// after a backup moves it from one to another. (Before, a time with
// nanoseconds kept them in the file store and lost them in MySQL.)
func TestStoredTimesToTheMicrosecond(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2030, 5, 6, 7, 8, 9, 123456999, time.UTC) // 999 ns past the microsecond
	want := time.Date(2030, 5, 6, 7, 8, 9, 123456000, time.UTC)

	check := func(t *testing.T, s Store) {
		t.Helper()
		if err := s.SaveToken(ctx, Token{Hash: "precise-" + t.Name(), Kind: "reset", UserID: "ann", ExpiresAt: at}); err != nil {
			t.Fatal(err)
		}
		tok, err := s.GetToken(ctx, "precise-"+t.Name())
		if err != nil {
			t.Fatal(err)
		}
		if !tok.ExpiresAt.Equal(want) {
			t.Errorf("token expires %s, want %s", tok.ExpiresAt.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
		}
		c, err := s.CreateConversation(ctx, Conversation{Title: "precise", Participants: []Participant{{Kind: KindUser, ID: "ann"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetConversationArchived(ctx, c.ID, &at, "ann"); err != nil {
			t.Fatal(err)
		}
		c, err = s.GetConversation(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if c.ArchivedAt == nil || !c.ArchivedAt.Equal(want) {
			t.Errorf("archived at %v, want %s", c.ArchivedAt, want.Format(time.RFC3339Nano))
		}
	}

	t.Run("memory", func(t *testing.T) { check(t, NewMemStore(nil)) })
	_, fs := fileService(t, t.TempDir())
	t.Run("file", func(t *testing.T) { check(t, fs) })

	dsn := os.Getenv("MCP_TEST_MYSQL_DSN")
	if dsn == "" {
		return
	}
	mem, err := memory.NewMySQL(ctx, dsn, memory.MySQLOptions{Migrate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	my, err := NewMySQLStore(ctx, mem.DB(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("mysql", func(t *testing.T) { check(t, my) })

	// A backup from the file store, loaded into MySQL, gives the same times.
	d, _ := fs.Dump(ctx)
	if err := my.Load(ctx, d, true); err != nil {
		t.Fatal(err)
	}
	if got, want := dumpJSON(t, my), dumpJSON(t, fs); got != want {
		t.Fatalf("MySQL round trip differs:\n%s", firstDiff(want, got))
	}
}
