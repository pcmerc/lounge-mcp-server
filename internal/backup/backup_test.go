package backup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"mcpserver/internal/chat"
)

func filled(t *testing.T, dir string) *chat.FileStore {
	t.Helper()
	fs, err := chat.OpenFileStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	ctx := context.Background()
	if _, err := fs.CreateUser(ctx, chat.User{ID: "ann", DisplayName: "Ann", PasswordHash: "secret-hash", IsAdmin: true}); err != nil {
		t.Fatal(err)
	}
	if err := fs.SetUserEmail(ctx, "ann", "ann@example.com", true); err != nil {
		t.Fatalf("fs.SetUserEmail: %v", err)
	}
	if err := fs.SetSetting(ctx, "provider.x", "sealed:abc"); err != nil {
		t.Fatalf("fs.SetSetting: %v", err)
	}
	c, err := fs.CreateConversation(ctx, chat.Conversation{Kind: chat.ConvRoom, Title: "general", Participants: []chat.Participant{{Kind: chat.KindUser, ID: "ann"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, txt := range []string{"one", "two", "three"} {
		if _, err := fs.AppendMessage(ctx, chat.Message{ConversationID: c.ID, AuthorKind: chat.KindUser, AuthorID: "ann", Kind: chat.MsgMessage, Content: txt,
			Data: map[string]any{"images": []any{map[string]any{"id": "p1"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	return fs
}

func dumpOf(t *testing.T, d chat.Dumper) string {
	t.Helper()
	dd, err := d.Dump(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(dd)
	return string(b)
}

func TestBackupAndRestore(t *testing.T) {
	root := t.TempDir()
	src := filled(t, filepath.Join(root, "data"))
	media := filepath.Join(root, "media")
	if err := os.MkdirAll(filepath.Join(media, "conv1"), 0o700); err != nil {
		t.Fatalf("os.MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(media, "conv1", "p1.png"), []byte("\x89PNG fake"), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "memory.json"), []byte(`{"facts":[]}`), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	key := []byte("0123456789abcdef0123456789abcdef")
	archive := filepath.Join(root, "b", Name(time.Now()))

	m, err := WriteFile(context.Background(), archive, Options{Store: src, StoreKind: "file", MediaDir: media,
		MemoryFile: filepath.Join(root, "memory.json"), SecretKey: key, ServerVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Counts["messages"] != 3 || m.MediaFiles != 1 || !m.HasMemory || m.HasSecretKey || m.KeyID == "" {
		t.Fatalf("manifest: %+v", m)
	}
	if st, _ := os.Stat(archive); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows: no Unix modes
		t.Errorf("backup readable by others: %v", st.Mode())
	}

	// Into a new server: same data, files and memory; the key isn't in it.
	dst := filepath.Join(root, "new")
	into, err := chat.OpenFileStore(filepath.Join(dst, "data"), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Restore(context.Background(), archive, RestoreOptions{Store: into, MediaDir: filepath.Join(dst, "media"),
		MemoryFile: filepath.Join(dst, "memory.json"), SecretKeyFile: filepath.Join(dst, "key")})
	if err != nil {
		t.Fatal(err)
	}
	if dumpOf(t, into) != dumpOf(t, src) {
		t.Fatal("restored data differs")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "media", "conv1", "p1.png")); string(b) != "\x89PNG fake" || res.MediaFiles != 1 {
		t.Fatalf("media: %q %d", b, res.MediaFiles)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "memory.json")); string(b) != `{"facts":[]}` {
		t.Fatal("memory not restored")
	}
	if !res.KeyMismatch || res.KeyRestored {
		t.Errorf("key: %+v (the backup's passwords need a key this server lacks)", res)
	}
	// It survives a restart of the new store.
	want := dumpOf(t, into)
	into.Close()
	again, _ := chat.OpenFileStore(filepath.Join(dst, "data"), nil)
	if dumpOf(t, again) != want {
		t.Fatal("restored data lost at restart")
	}
	// Not over existing data unless asked.
	if _, err := Restore(context.Background(), archive, RestoreOptions{Store: again}); err == nil {
		t.Fatal("restored over existing data")
	}
	if _, err := Restore(context.Background(), archive, RestoreOptions{Store: again, Replace: true}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	again.Close()

	// With the key: it's restored to the key file.
	withKey := filepath.Join(root, "k.tar.gz")
	if _, err := WriteFile(context.Background(), withKey, Options{Store: src, SecretKey: key, IncludeKey: true}); err != nil {
		t.Fatal(err)
	}
	third, _ := chat.OpenFileStore(filepath.Join(root, "third"), nil)
	defer third.Close()
	res, err = Restore(context.Background(), withKey, RestoreOptions{Store: third, SecretKeyFile: filepath.Join(root, "third-key")})
	if err != nil || !res.KeyRestored || res.KeyMismatch {
		t.Fatalf("with key: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "third-key")); string(b) != string(key) {
		t.Fatal("key not written")
	}
}

func TestRestoreRefusesBadArchives(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "x.tar.gz")
	if err := os.WriteFile(bad, []byte("not a backup"), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	fs, _ := chat.OpenFileStore(filepath.Join(dir, "d"), nil)
	defer fs.Close()
	if _, err := Restore(context.Background(), bad, RestoreOptions{Store: fs}); err == nil {
		t.Fatal("accepted junk")
	}
	for _, p := range []string{"../x", "a/../../x", "/etc/passwd", "a\\b", ""} {
		if _, ok := safeRel(p); ok {
			t.Errorf("safeRel(%q) allowed", p)
		}
	}
	if r, ok := safeRel("conv/p.png"); !ok || r != filepath.FromSlash("conv/p.png") {
		t.Errorf("safeRel ordinary: %q %v", r, ok)
	}
}

func TestManagerKeepsTheNewest(t *testing.T) {
	root := t.TempDir()
	src := filled(t, filepath.Join(root, "data"))
	m := &Manager{Dir: filepath.Join(root, "backups"), Keep: 2, Options: func() Options { return Options{Store: src} }}
	for i := 0; i < 3; i++ {
		if _, err := m.Now(context.Background()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond) // names are per second
	}
	list, _ := m.List()
	if len(list) != 2 || list[0].Manifest == nil || list[0].Manifest.Counts["messages"] != 3 {
		t.Fatalf("list: %+v", list)
	}
	if _, err := m.Path("../data/snapshot.json"); err == nil {
		t.Error("Path allowed an escape")
	}
	if err := m.Delete(list[1].Name); err != nil {
		t.Fatal(err)
	}
}
