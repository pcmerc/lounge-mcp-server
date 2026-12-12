package chat

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// zipDir zips a folder under prefix ("proj-main/"), plus extra hand-made
// entries.
func zipDir(t *testing.T, dir, prefix string, extra func(zw *zip.Writer)) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		info, _ := d.Info()
		h, _ := zip.FileInfoHeader(info)
		h.Name = prefix + filepath.ToSlash(rel)
		h.Method = zip.Deflate
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(p)
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		extra(zw)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "p.zip")
	if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	return out
}

func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("os.MkdirAll: %v", err)
		}
		mode := fs.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatalf("os.WriteFile: %v", err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=T", "-c", "user.email=t@x", "commit", "-qm", "initial"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func TestZipRoot(t *testing.T) {
	mk := func(names ...string) []*zip.File {
		var out []*zip.File
		for _, n := range names {
			out = append(out, &zip.File{FileHeader: zip.FileHeader{Name: n}})
		}
		return out
	}
	cases := []struct {
		names []string
		want  string
	}{
		{[]string{"proj-main/a.go", "proj-main/src/b.go", "__MACOSX/._a"}, "proj-main/"},
		{[]string{"a.go", "src/b.go"}, ""},
		{[]string{"one/a", "two/b"}, ""},
		{[]string{".git/config", ".git/HEAD"}, ""},
		{[]string{"../x/a", "../x/b"}, ""},
	}
	for _, c := range cases {
		if got := zipRoot(mk(c.names...)); got != c.want {
			t.Errorf("%v: %q, want %q", c.names, got, c.want)
		}
	}
}

func TestCodeUploadZip(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	svc, ctx, conv := codeSessionForTest(t, &scripted{})
	repo := gitRepo(t, map[string]string{
		"README.md":               "# Demo\n",
		"src/app.py":              "print('hi')\n",
		"run.sh":                  "#!/bin/sh\necho run\n",
		"node_modules/x/index.js": "skip me\n",
	})
	zp := zipDir(t, repo, "proj-main/", func(zw *zip.Writer) {
		w, _ := zw.Create("proj-main/../escape.txt")
		if _, err := w.Write([]byte("nope")); err != nil {
			t.Errorf("w.Write: %v", err)
		}
		h := &zip.FileHeader{Name: "proj-main/link"}
		h.SetMode(fs.ModeSymlink | 0o777)
		w, _ = zw.CreateHeader(h)
		if _, err := w.Write([]byte("/etc/passwd")); err != nil {
			t.Errorf("w.Write: %v", err)
		}
		w, _ = zw.CreateHeader(&zip.FileHeader{Name: "proj-main/secret.txt", Flags: 0x1})
		if _, err := w.Write([]byte("encrypted")); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	})
	res, err := svc.CodeUploadZip(ctx, conv.ID, "Ann", "proj.zip", zp, true)
	if err != nil || res.Files < 4 || res.Skipped < 3 {
		t.Fatalf("first: %+v %v", res, err)
	}
	ev, _ := svc.CodeRun(ctx, conv.ID, "Ann", false,
		"./run.sh && cat src/app.py && test ! -e node_modules && test ! -e link && test ! -e secret.txt && test ! -e ../escape.txt && test ! -e proj-main && git log --format=%s && git branch --show-current", 0)
	if !strings.Contains(ev.Output, "run\nprint('hi')\ninitial\nmain") {
		t.Fatalf("after the first .zip (history kept, wrapper folder taken off): %q", ev.Output)
	}

	// A second .zip: its .git is left out (the session has one), the
	// workspace is saved first, and the branch isn't touched.
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "echo 'work in progress' > notes.txt", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	repo2 := gitRepo(t, map[string]string{"src/app.py": "print('changed')\n", "new.txt": "new\n"})
	res, err = svc.CodeUploadZip(ctx, conv.ID, "Ann", "update.zip", zipDir(t, repo2, "", nil), false)
	if err != nil || !res.GitOut || !strings.HasPrefix(res.Snapshot, "refs/lounge/before-upload-") || res.Files != 2 {
		t.Fatalf("second: %+v %v", res, err)
	}
	ev, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat src/app.py new.txt && git log --format=%s main && git status --porcelain | sort", 0)
	if !strings.Contains(ev.Output, "print('changed')\nnew\ninitial\n") || strings.Contains(ev.Output, "before uploading") {
		t.Fatalf("after the second .zip: %q", ev.Output)
	}
	// It can be undone from the saved state.
	ev, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "git restore --source="+res.Snapshot+" -- . && cat src/app.py notes.txt", 0)
	if !strings.Contains(ev.Output, "print('hi')\nwork in progress") {
		t.Fatalf("undo: %q", ev.Output)
	}

	// A .zip holding just src/: that's the project's own folder, not a wrapper.
	only := filepath.Join(t.TempDir(), "src.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("src/app.py")
	if _, err := w.Write([]byte("print('src')\n")); err != nil {
		t.Fatalf("w.Write: %v", err)
	}
	zw.Close()
	if err := os.WriteFile(only, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	if _, err := svc.CodeUploadZip(ctx, conv.ID, "Ann", "src.zip", only, false); err != nil {
		t.Fatal(err)
	}
	ev, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat src/app.py; test ! -e app.py && echo kept", 0)
	if !strings.Contains(ev.Output, "print('src')\nkept") {
		t.Fatalf("src/ taken for a wrapper: %q", ev.Output)
	}

	// Not a zip.
	bad := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(bad, []byte("not a zip"), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	if _, err := svc.CodeUploadZip(ctx, conv.ID, "Ann", "x.zip", bad, false); err == nil {
		t.Fatal("accepted a broken .zip")
	}
}
