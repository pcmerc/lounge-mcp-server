package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/llm"
	"mcpserver/internal/memory"
	"mcpserver/internal/tools"
)

func fileService(t *testing.T, dir string) (*Service, *FileStore) {
	t.Helper()
	fs, err := OpenFileStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() }) // before the folder goes: Windows can't delete open files
	reg := tools.NewRegistry()
	mem, _ := memory.NewInMemory(nil, "")
	svc := NewService(fs, map[string]llm.Model{"echo": llm.Echo{}}, reg, mem, nil)
	return svc, fs
}

func dumpJSON(t *testing.T, d Dumper) string {
	t.Helper()
	dd, err := d.Dump(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Stores write "none" differently (null or an empty list or object);
	// both mean the same, so they're compared as one.
	raw, _ := json.Marshal(dd)
	var v any
	_ = json.Unmarshal(raw, &v)
	// A conversation's members are a set: MySQL lists them by when they
	// joined, then kind and id, the other stores in the order they were added.
	if m, ok := v.(map[string]any); ok {
		convs, _ := m["conversations"].([]any)
		for _, c := range convs {
			cm, _ := c.(map[string]any)
			ps, _ := cm["participants"].([]any)
			key := func(p any) string {
				pm, _ := p.(map[string]any)
				return fmt.Sprint(pm["joined_at"], "|", pm["kind"], "|", pm["id"])
			}
			sort.SliceStable(ps, func(i, j int) bool { return key(ps[i]) < key(ps[j]) })
		}
	}
	b, _ := json.MarshalIndent(emptyAsNull(v), "", " ")
	return string(b)
}

// emptyAsNull also rounds times to the microsecond: MySQL keeps times to the
// microsecond (rounding), the other stores to the nanosecond.
func emptyAsNull(v any) any {
	switch x := v.(type) {
	case string:
		if len(x) > 27 && x[19] == '.' {
			if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
				return t.Round(time.Microsecond).UTC().Format(time.RFC3339Nano)
			}
		}
	case []any:
		if len(x) == 0 {
			return nil
		}
		for i := range x {
			x[i] = emptyAsNull(x[i])
		}
	case map[string]any:
		if len(x) == 0 {
			return nil
		}
		for k := range x {
			x[k] = emptyAsNull(x[k])
		}
	}
	return v
}

// Everything done through the service is there again after a restart,
// with the same ids, numbers and times.
func TestFileStoreSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	svc, fs := fileService(t, dir)
	ctx := context.Background()
	scenario(t, ctx, svc, fs)
	before := dumpJSON(t, fs)
	fs.Close()

	_, again := fileService(t, dir)
	if after := dumpJSON(t, again); after != before {
		t.Fatalf("after a restart the data differs:\n%s", firstDiff(before, after))
	}
	// The journal was folded into a fresh snapshot at start.
	if st, _ := os.Stat(filepath.Join(dir, journalName)); st.Size() != 0 {
		t.Errorf("journal not compacted: %d bytes", st.Size())
	}
	// More changes after that, and another restart.
	svc2 := NewService(again, map[string]llm.Model{"echo": llm.Echo{}}, tools.NewRegistry(), nil, nil)
	conv, _ := svc2.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"echo-bot"}})
	if _, err := svc2.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "again"}); err != nil {
		t.Fatal(err)
	}
	before = dumpJSON(t, again)
	again.Close()
	_, third := fileService(t, dir)
	if after := dumpJSON(t, third); after != before {
		t.Fatalf("second restart:\n%s", firstDiff(before, after))
	}
}

func scenario(t *testing.T, ctx context.Context, svc *Service, fs *FileStore) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := svc.Store().CreateUser(ctx, User{ID: "ann", DisplayName: "Ann", PasswordHash: "h1", IsAdmin: true})
	must(err)
	_, err = svc.Store().CreateUser(ctx, User{ID: "bo", DisplayName: "Bo", PasswordHash: "h2"})
	must(err)
	must(svc.Store().SetUserEmail(ctx, "bo", "bo@example.com", true))
	must(svc.Store().SetUserPassword(ctx, "ann", "h3"))
	_, err = svc.SaveBot(ctx, Bot{Name: "echo-bot", Backend: "echo"})
	must(err)
	_, err = svc.Store().UpsertImageBackend(ctx, imagegen.Config{Name: "sd", URL: "http://sd"})
	must(err)
	must(svc.Store().SetSetting(ctx, "feature.pictures", "false"))
	must(svc.Store().PutRecord(ctx, "pin", "c1/m1", `{"id":"m1"}`))
	must(svc.Store().PutRecord(ctx, "pin", "c1/m2", `{"id":"m2"}`))
	must(svc.Store().DeleteRecord(ctx, "pin", "c1/m2"))
	must(svc.Store().SaveToken(ctx, Token{Hash: "abc", Kind: "reset", UserID: "bo", ExpiresAt: time.Now().Add(time.Hour)}))
	must(svc.Store().AddUsage(ctx, "user:ann", "2026-11", TokenCount{In: 10, Out: 20}))
	must(svc.Store().AddUsage(ctx, "user:ann", "2026-11", TokenCount{In: 1, Out: 2}))
	conv, err := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "general", Users: []Participant{{ID: "ann"}, {ID: "bo"}}, Bots: []string{"echo-bot"}})
	must(err)
	for _, text := range []string{"hello", "how are you", "bye"} {
		_, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: text})
		must(err)
	}
	msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{})
	_, err = svc.Store().DeleteMessages(ctx, conv.ID, []string{msgs[1].ID})
	must(err)
	must(svc.Store().SetUserArchived(ctx, "bo", conv.ID, true))
	_, err = svc.Store().SetAutoReply(ctx, AutoReply{ConversationID: conv.ID, Kind: KindBot, ID: "echo-bot", Enabled: true, Often: "sometimes"})
	must(err)
	direct, err := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindUser, ID: "bo"})
	must(err)
	_, err = svc.Send(ctx, SendParams{ConversationID: direct.ID, User: Participant{ID: "bo"}, Content: "psst"})
	must(err)
	gone, err := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "temp", Users: []Participant{{ID: "ann"}}})
	must(err)
	must(svc.Store().DeleteConversation(ctx, gone.ID))
	must(svc.Store().RemoveParticipant(ctx, conv.ID, KindUser, "bo"))
}

// firstDiff shows where two dumps first differ, with the lines before it
// (so it's clear which record and field it is).
func firstDiff(a, b string) string {
	la, lb := bytes.Split([]byte(a), []byte("\n")), bytes.Split([]byte(b), []byte("\n"))
	for i := 0; i < len(la) && i < len(lb); i++ {
		if !bytes.Equal(la[i], lb[i]) {
			var sb strings.Builder
			for j := max(0, i-8); j < i; j++ {
				fmt.Fprintf(&sb, "  %4d   %s\n", j+1, la[j])
			}
			fmt.Fprintf(&sb, "  %4d - %s   (expected)\n", i+1, la[i])
			fmt.Fprintf(&sb, "  %4d + %s   (got)", i+1, lb[i])
			return sb.String()
		}
	}
	return fmt.Sprintf("lengths differ: %d lines expected, %d got", len(la), len(lb))
}

// A crash in the middle of writing a line loses only that change.
func TestFileStoreTornWrite(t *testing.T) {
	dir := t.TempDir()
	svc, fs := fileService(t, dir)
	ctx := context.Background()
	if _, err := svc.Store().CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"}); err != nil {
		t.Fatalf("svc.Store().CreateUser: %v", err)
	}
	fs.Close()
	j, _ := os.OpenFile(filepath.Join(dir, journalName), os.O_APPEND|os.O_WRONLY, 0)
	if _, err := j.WriteString(`{"op":"user","k":"bo","v":{"id":"bo","display_na`); err != nil {
		t.Fatalf("j.WriteString: %v", err)
	}
	j.Close()
	_, again := fileService(t, dir)
	if _, err := again.GetUser(ctx, "ann"); err != nil {
		t.Fatal("lost a complete change")
	}
	if _, err := again.GetUser(ctx, "bo"); err == nil {
		t.Fatal("kept half a change")
	}
}

// The journal is folded into the snapshot when it grows.
func TestFileStoreCompacts(t *testing.T) {
	old := compactAtBytes
	compactAtBytes = 2000
	defer func() { compactAtBytes = old }()
	dir := t.TempDir()
	svc, fs := fileService(t, dir)
	ctx := context.Background()
	for i := 0; i < 40; i++ {
		if err := svc.Store().SetSetting(ctx, "x", time.Now().String()); err != nil {
			t.Fatalf("svc.Store().SetSetting: %v", err)
		}
	}
	if st, _ := os.Stat(filepath.Join(dir, journalName)); st.Size() > 2500 {
		t.Errorf("journal %d bytes", st.Size())
	}
	before := dumpJSON(t, fs)
	fs.Close()
	_, again := fileService(t, dir)
	if dumpJSON(t, again) != before {
		t.Fatal("compacted data differs")
	}
}

// A dump loads into an empty store, and the data matches.
func TestDumpLoad(t *testing.T) {
	svc, fs := fileService(t, t.TempDir())
	scenario(t, context.Background(), svc, fs)
	d, _ := fs.Dump(context.Background())
	into := NewMemStore(nil)
	if err := into.Load(context.Background(), d, false); err != nil {
		t.Fatal(err)
	}
	if dumpJSON(t, into) != dumpJSON(t, fs) {
		t.Fatal("loaded data differs")
	}
	if err := into.Load(context.Background(), d, false); err != ErrNotEmpty {
		t.Errorf("loading over data: %v", err)
	}
}

// Two servers can't share a data folder.
func TestFileStoreLock(t *testing.T) {
	dir := t.TempDir()
	a, err := OpenFileStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFileStore(dir, nil); err == nil {
		t.Fatal("a second store opened the same folder")
	}
	a.Close()
	b, err := OpenFileStore(dir, nil)
	if err != nil {
		t.Fatalf("after closing: %v", err)
	}
	b.Close()
}

// UpdateMessage keeps the id, number and time, in every store.
func updateContract(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	c, err := s.CreateConversation(ctx, Conversation{Kind: ConvRoom, Title: "u", Participants: []Participant{{Kind: KindUser, ID: "ann"}}})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := s.AppendMessage(ctx, Message{ConversationID: c.ID, AuthorKind: KindUser, AuthorID: "ann", Kind: MsgMessage, Content: "teh cat"})
	m.Content, m.Data = "the cat", map[string]any{"edited_at": "x"}
	got, err := s.UpdateMessage(ctx, m)
	if err != nil || got.Content != "the cat" || got.Seq != m.Seq || !got.CreatedAt.Equal(m.CreatedAt) || got.Data["edited_at"] != "x" {
		t.Fatalf("update: %+v %v", got, err)
	}
	if hits, _ := s.SearchMessages(ctx, SearchQuery{ConversationID: c.ID, Query: "the cat", Limit: 5}); len(hits) == 0 {
		t.Error("search doesn't find the new text")
	}
	if _, err := s.UpdateMessage(ctx, Message{ConversationID: c.ID, ID: "nope", Content: "x"}); err == nil {
		t.Error("updated a message that isn't there")
	}
}

func TestUpdateMessage(t *testing.T) {
	updateContract(t, NewMemStore(nil))
	dir := t.TempDir()
	fs, _ := OpenFileStore(dir, nil)
	updateContract(t, fs)
	want := dumpJSON(t, fs)
	fs.Close()
	again, _ := OpenFileStore(dir, nil)
	defer again.Close()
	if dumpJSON(t, again) != want {
		t.Fatal("an edit was lost at restart")
	}
}
