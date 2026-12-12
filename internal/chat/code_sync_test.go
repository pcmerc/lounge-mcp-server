package chat

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

func tarOf(t *testing.T, files map[string]string, exec ...string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	isExec := map[string]bool{}
	for _, e := range exec {
		isExec[e] = true
	}
	for name, body := range files {
		mode := int64(0o644)
		if isExec[name] {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("tw.WriteHeader: %v", err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tw.Write: %v", err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}); err != nil {
		t.Fatalf("tw.WriteHeader: %v", err)
	}
	tw.Close()
	return &buf
}

func TestCodeSync(t *testing.T) {
	svc, ctx, conv := codeSessionForTest(t, &scripted{})
	files := map[string]string{
		"README.md":               "# Demo\n",
		"src/app.py":              "print('hi')\n",
		"run.sh":                  "#!/bin/sh\necho run\n",
		"node_modules/x/index.js": "skip me\n",
		"pkg/.git/config":         "skip me too\n",
		"../escape.txt":           "nope\n",
	}
	res, err := svc.CodeUpload(ctx, conv.ID, "Ann", "demo", tarOf(t, files, "run.sh"), true)
	if err != nil || res.Files != 3 || res.Skipped != 3 || !res.Baseline {
		t.Fatalf("upload: %+v %v", res, err)
	}
	ev, _ := svc.CodeRun(ctx, conv.ID, "Ann", false, "./run.sh && cat src/app.py && test ! -e node_modules && test ! -e link && test ! -e ../escape.txt && git log --oneline | wc -l", 0)
	if !strings.Contains(ev.Output, "run\nprint('hi')\n1") {
		t.Fatalf("after upload: %q", ev.Output)
	}
	// Hashes match the contents; skipped folders aren't listed.
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "mkdir -p node_modules/y && echo z > node_modules/y/z.js", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	hashes, err := svc.CodeHashes(ctx, conv.ID)
	if err != nil || len(hashes) != 3 {
		t.Fatalf("hashes: %+v %v", hashes, err)
	}
	for _, h := range hashes {
		sum := sha256.Sum256([]byte(files[h.Path]))
		if h.Hash != hex.EncodeToString(sum[:]) || h.Size != int64(len(files[h.Path])) {
			t.Fatalf("hash of %s: %+v", h.Path, h)
		}
	}
	// A file streams out whole.
	rc, size, err := svc.CodeOpenFile(ctx, conv.ID, "src/app.py")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != files["src/app.py"] || size != int64(len(got)) {
		t.Fatalf("open: %q %d", got, size)
	}
	// Later uploads replace files; deletions can be undone.
	if _, err := svc.CodeUpload(ctx, conv.ID, "Ann", "demo", tarOf(t, map[string]string{"src/app.py": "print('changed')\n"}), false); err != nil {
		t.Fatal(err)
	}
	del, err := svc.CodeDeleteFiles(ctx, conv.ID, "Ann", []string{"README.md"})
	if err != nil || len(del.Files) != 1 {
		t.Fatalf("delete: %+v %v", del, err)
	}
	ev, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat src/app.py; test -e README.md && echo still-there; git status --short", 0)
	if !strings.Contains(ev.Output, "changed") || strings.Contains(ev.Output, "still-there") || !strings.Contains(ev.Output, "D README.md") {
		t.Fatalf("after sync: %q", ev.Output)
	}
	if _, err := svc.UndoCode(ctx, conv.ID, del.Checkpoint, "", "Ann", false); err != nil {
		t.Fatal(err)
	}
	// A link planted in the workspace can't redirect an upload.
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "ln -s /tmp sneaky", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	if _, err := svc.CodeUpload(ctx, conv.ID, "Ann", "demo", tarOf(t, map[string]string{"sneaky/x.txt": "x"}), false); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("through a link: %v", err)
	}
	if _, _, err := svc.CodeOpenFile(ctx, conv.ID, "sneaky/../../etc/passwd"); err == nil {
		t.Fatal("read outside the workspace")
	}
}
