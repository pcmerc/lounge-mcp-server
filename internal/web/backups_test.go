package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mcpserver/internal/backup"
)

func TestAdminBackups(t *testing.T) {
	r := newRig(t)
	cfg := r.cfg
	cfg.Backups = &backup.Manager{Dir: filepath.Join(t.TempDir(), "backups"), Keep: 3,
		Options: func() backup.Options { return backup.Options{Store: r.svc.Dumper()} }}
	cfg.StoreKind = "memory"
	gw, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.ts.Close()
	r.ts, r.gw = httptest.NewServer(gw.Handler()), gw
	defer r.ts.Close()
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")

	if _, e := bo.rpc("listBackups", nil); e == nil {
		t.Fatal("a non-admin listed backups")
	}
	made := ann.must("makeBackup", nil)
	name := made["name"].(string)
	list := ann.must("listBackups", nil)["backups"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["manifest"].(map[string]any)["counts"].(map[string]any)["users"] != float64(2) {
		t.Fatalf("list: %v", list)
	}
	link := ann.must("backupDownloadLink", map[string]any{"name": name})["url"].(string)
	resp, err := ann.c.Get(r.ts.URL + link)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/gzip" || len(body) < 100 ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), name) {
		t.Fatalf("download: %d %v %d bytes", resp.StatusCode, resp.Header, len(body))
	}
	// The link is only for the admin it was made for.
	resp, _ = bo.c.Get(r.ts.URL + link)
	if resp.StatusCode == 200 {
		t.Error("someone else used the download link")
	}
	resp.Body.Close()
	resp, _ = http.Get(r.ts.URL + link)
	if resp.StatusCode == 200 {
		t.Error("downloaded without signing in")
	}
	resp.Body.Close()
	// A tampered link fails.
	resp, _ = ann.c.Get(r.ts.URL + link[:len(link)-3] + "AAA")
	if resp.StatusCode == 200 {
		t.Error("tampered link worked")
	}
	resp.Body.Close()
	if _, e := ann.rpc("backupDownloadLink", map[string]any{"name": "../../etc/passwd"}); e == nil {
		t.Error("a link for a file outside the folder")
	}
	ann.must("deleteBackup", map[string]any{"name": name})
	if n := len(ann.must("listBackups", nil)["backups"].([]any)); n != 0 {
		t.Errorf("after delete: %d", n)
	}
}
