package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/backup"
)

// Off-site copies: settings checks always; with LOUNGE_TEST_S3 (rclone serve
// s3 --auth-key LOUNGEKEY,lounge-secret-123, bucket "files"), a backup is
// sent encrypted, listed, pruned, and fetched back.
func TestOffsiteBackups(t *testing.T) {
	r := newRig(t)
	cfg := r.cfg
	dir := filepath.Join(t.TempDir(), "backups")
	cfg.Backups = &backup.Manager{Dir: dir, Keep: 5,
		Options: func() backup.Options { return backup.Options{Store: r.svc.Dumper()} }}
	cfg.StoreKind = "memory"
	gw, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.ts.Close()
	r.ts, r.gw = httptest.NewServer(gw.Handler()), gw
	defer r.ts.Close()
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	for _, m := range []string{"adminOffsite", "adminSaveOffsite", "adminTestOffsite", "adminOffsiteSend", "adminOffsiteFetch"} {
		if _, e := bo.rpc(m, map[string]any{}); e == nil {
			t.Errorf("bo called %s", m)
		}
	}
	addr := os.Getenv("LOUNGE_TEST_S3")
	if addr == "" {
		addr = "127.0.0.1:1"
	}
	s := map[string]any{"on": true, "endpoint": "http://" + addr, "bucket": "files", "prefix": "lounge-" + strings.ToLower(t.Name()), "path_style": true,
		"access_key": "LOUNGEKEY", "secret": "lounge-secret-123", "passphrase": "short", "keep": 2}
	if _, e := ann.rpc("adminSaveOffsite", s); e == nil || !strings.Contains(e.Message, "12 characters") {
		t.Fatalf("a short passphrase: %v", e)
	}
	for k, v := range map[string]any{"endpoint": "http://s3.example.com", "bucket": "Bad_Bucket", "endpoint ": ""} {
		bad := map[string]any{}
		for kk, vv := range s {
			bad[kk] = vv
		}
		bad["passphrase"] = "a long enough passphrase"
		bad[strings.TrimSpace(k)] = v
		if _, e := ann.rpc("adminSaveOffsite", bad); e == nil {
			t.Errorf("saved with %s=%v", k, v)
		}
	}
	s["passphrase"] = "correct horse battery staple"
	ann.must("adminSaveOffsite", s)
	got := ann.must("adminOffsite", nil)["settings"].(map[string]any)
	if got["secret"] != nil || got["passphrase"] != nil || got["has_secret"] != true || got["has_passphrase"] != true {
		t.Fatalf("settings shown: %v", got)
	}
	if os.Getenv("LOUNGE_TEST_S3") == "" {
		return
	}
	if res := ann.must("adminTestOffsite", s); res["ok"] != true {
		t.Fatalf("test: %v", res)
	}
	waitIdle := func() map[string]any {
		for i := 0; i < 300; i++ {
			st := ann.must("adminOffsite", nil)
			if st["status"].(map[string]any)["busy"] == "" {
				return st
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("still busy")
		return nil
	}
	// Three backups: each sent after it's made; only the newest two stay.
	var names []string
	for i := 0; i < 3; i++ {
		b := ann.must("makeBackup", nil)
		names = append(names, b["name"].(string))
		time.Sleep(50 * time.Millisecond)
		waitIdle()
		if i < 2 {
			time.Sleep(1100 * time.Millisecond) // backup names are by the second
		}
	}
	st := waitIdle()
	if e := st["status"].(map[string]any)["last_error"]; e != "" {
		t.Fatalf("send: %v", e)
	}
	copies := st["copies"].([]any)
	if len(copies) != 2 || copies[0].(map[string]any)["name"] != names[2]+".enc" {
		t.Fatalf("copies: %v (made %v)", copies, names)
	}
	// What's in the bucket is encrypted.
	raw, err := os.ReadFile(filepath.Join(os.Getenv("LOUNGE_TEST_S3_DIR"), "files", s["prefix"].(string), names[2]+".enc"))
	if err == nil && !strings.HasPrefix(string(raw), "LOUNGE-BACKUP-ENC1\n") {
		t.Fatal("the copy isn't encrypted")
	}
	// Fetch it back: with a wrong passphrase nothing is left; with the saved one it's a backup again.
	ann.must("deleteBackup", map[string]any{"name": names[2]})
	ann.must("adminOffsiteFetch", map[string]any{"name": names[2] + ".enc", "passphrase": "wrong wrong wrong wrong"})
	if e := waitIdle()["status"].(map[string]any)["last_error"].(string); !strings.Contains(e, "passphrase") {
		t.Fatalf("wrong passphrase: %q", e)
	}
	if _, err := os.Stat(filepath.Join(dir, names[2])); err == nil {
		t.Fatal("a wrongly decrypted file was left")
	}
	ann.must("adminOffsiteFetch", map[string]any{"name": names[2] + ".enc"})
	if e := waitIdle()["status"].(map[string]any)["last_error"]; e != "" {
		t.Fatalf("fetch: %v", e)
	}
	if _, err := backup.Inspect(filepath.Join(dir, names[2])); err != nil {
		t.Fatalf("fetched backup: %v", err)
	}
	if _, e := ann.rpc("adminOffsiteFetch", map[string]any{"name": "../../etc/passwd"}); e == nil {
		t.Fatal("fetched a strange name")
	}
}
