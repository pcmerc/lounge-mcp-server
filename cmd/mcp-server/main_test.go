package main

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSessionSecret(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "lounge-session-key")
	a, from, err := sessionSecret("", file, "key-one-0123456789abcdef0123456789")
	if err != nil || len(a) != 32 || from != "new "+file {
		t.Fatalf("made: %x %q %v", a, from, err)
	}
	b, from, _ := sessionSecret("", file, "key-two-0123456789abcdef0123456789")
	if string(a) != string(b) || from != file {
		t.Error("the session key should come from its file, whatever the secret key")
	}
	d, _, _ := sessionSecret("", "", "key-one-0123456789abcdef0123456789")
	if len(d) != 32 || string(d) == string(a) || string(d) == "key-one-0123456789abcdef0123456789"[:32] {
		t.Errorf("derived: %x", d)
	}
	// A file that can't be made: derived from the secret key, and said.
	bad := filepath.Join(file, "nested") // file is a file, not a folder
	if s, from, err := sessionSecret("", bad, "key-one-0123456789abcdef0123456789"); len(s) != 32 || from != "the secret key" || err == nil {
		t.Errorf("fallback: %q %v", from, err)
	}
	if e, _, _ := sessionSecret("from-the-environment-0123456789abc", file, "key-one"); string(e) != "from-the-environment-0123456789abc" {
		t.Errorf("MCP_SESSION_SECRET should win: %q", e)
	}
	if _, _, err := sessionSecret("short", file, ""); err == nil {
		t.Error("a short MCP_SESSION_SECRET accepted")
	}
	if n, _, _ := sessionSecret("", "", ""); n != nil {
		t.Errorf("no key: %x", n)
	}
}

func TestCheckKeyFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	path := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	var buf bytes.Buffer
	checkKeyFile(log.New(&buf, "", 0), path)
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 || !strings.Contains(buf.String(), "0600") {
		t.Fatalf("%v %q", fi.Mode().Perm(), buf.String())
	}
	buf.Reset()
	checkKeyFile(log.New(&buf, "", 0), path)
	if buf.Len() != 0 {
		t.Error("warned about a private file")
	}
}
