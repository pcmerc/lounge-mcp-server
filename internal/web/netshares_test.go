package web

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNetSharesWeb(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo") // ann is the first account: an admin
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "helper", "backend": "echo"}})
	for _, m := range []string{"adminNetShares", "adminSaveNetShares", "adminProbeNetShare", "adminShareLog", "adminStorage"} {
		if _, e := bo.rpc(m, map[string]any{"shares": []any{}}); e == nil {
			t.Errorf("bo called %s", m)
		}
	}
	smb := os.Getenv("LOUNGE_TEST_SMB")
	host, port := "127.0.0.1", 1
	if smb != "" {
		h, p, _ := strings.Cut(smb, ":")
		host = h
		port, _ = strconv.Atoi(p)
	}
	share := map[string]any{"name": "nas", "kind": "smb", "host": host, "port": port, "share": "FILES", "root": "team", "user": "lounge", "password": "s3cret-pass"}
	ann.must("adminSaveNetShares", map[string]any{"shares": []any{share}})
	got := ann.must("adminNetShares", nil)["shares"].([]any)[0].(map[string]any)
	if got["password"] != nil || got["has_password"] != true {
		t.Fatalf("listed: %v", got)
	}
	if l := bo.must("shares", nil)["shares"].([]any); len(l) != 0 {
		t.Fatal("bo sees an admins-only share")
	}
	if _, e := bo.rpc("shareList", map[string]any{"share": "nas"}); e == nil {
		t.Fatal("bo listed an admins-only share")
	}
	if _, e := bo.rpc("shareImport", map[string]any{"share": "nas", "paths": []string{"hello.txt"}, "to": "library", "bot": "helper"}); e == nil {
		t.Fatal("bo imported into ann's bot")
	}
	if _, e := ann.rpc("shareImport", map[string]any{"share": "nas", "paths": []string{"hello.txt"}, "to": "elsewhere"}); e == nil {
		t.Fatal("imported to nowhere")
	}
	if _, ok := ann.must("adminStorage", nil)["folders"].([]any); !ok {
		t.Fatal("Storage has no folder list")
	}
	dir := t.TempDir()
	if rep := checkStorage(StorageDir{Name: "media", Path: dir}); !rep.Writable || rep.Error != "" || rep.Path != dir {
		t.Fatalf("storage check: %+v", rep)
	}
	if rep := checkStorage(StorageDir{Name: "backups", Path: dir + "/later"}); !rep.Missing || !rep.Writable || rep.Path != filepath.Join(dir, "later") {
		t.Fatalf("not made yet: %+v", rep)
	}
	if rep := checkStorage(StorageDir{Name: "media", Path: dir + "/no/such"}); rep.Writable || rep.Error == "" {
		t.Fatalf("missing folder: %+v", rep)
	}
	if smb == "" {
		return
	}
	// With a real SMB server.
	if p := ann.must("adminProbeNetShare", share); p["ok"] != true {
		t.Fatalf("probe: %v", p)
	}
	list := ann.must("shareList", map[string]any{"share": "nas"})["entries"].([]any)
	if len(list) < 2 {
		t.Fatalf("list: %v", list)
	}
	if _, e := ann.rpc("shareList", map[string]any{"share": "nas", "path": "../"}); e == nil {
		t.Fatal("listed above the share's folder")
	}
	out := ann.must("shareImport", map[string]any{"share": "nas", "paths": []string{"hello.txt", "../outside.txt"}, "to": "library", "bot": "helper"})
	if out["added"].(float64) != 1 || len(out["problems"].([]any)) != 1 {
		t.Fatalf("import: %v", out)
	}
	// Bo, let in by name, may import into his own lab, but not ann's bot.
	share["people"] = []string{"bo"}
	share["password"] = ""
	ann.must("adminSaveNetShares", map[string]any{"shares": []any{share}})
	if l := bo.must("shares", nil)["shares"].([]any); len(l) != 1 {
		t.Fatal("bo doesn't see the share")
	}
	if out := bo.must("shareImport", map[string]any{"share": "nas", "paths": []string{"reports/q1.md"}, "to": "lab"}); out["added"].(float64) != 1 {
		t.Fatalf("bo's lab import: %v", out)
	}
	if _, e := bo.rpc("shareImport", map[string]any{"share": "nas", "paths": []string{"hello.txt"}, "to": "library", "bot": "helper"}); e == nil {
		t.Fatal("bo imported into ann's bot")
	}
	log := ann.must("adminShareLog", map[string]any{"share": "nas"})["log"].([]any)
	if len(log) < 3 {
		t.Fatalf("log: %v", log)
	}
}
