package docs

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// fakePdftotext puts a shell script in pdftotext's place for one test.
func fakePdftotext(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	path := filepath.Join(t.TempDir(), "pdftotext")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := pdftotext
	pdftotext = path
	t.Cleanup(func() { pdftotext = old })
}

func TestPdftotextOutputIsCapped(t *testing.T) {
	// A PDF that makes pdftotext write without end (like a small, heavily
	// compressed one): only pdftotextMax is read, and the program is stopped.
	fakePdftotext(t, `exec yes "Seite für Seite"`)
	old := pdftotextMax
	pdftotextMax = 1 << 20
	t.Cleanup(func() { pdftotextMax = old })

	start := time.Now()
	r, err := runPdftotext(context.Background(), []byte("%PDF-1.4"))
	if err != nil {
		t.Fatalf("runPdftotext: %v", err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("took %v: it waited for the program instead of stopping it", took)
	}
	if len(r.Text) == 0 || len(r.Text) > pdftotextMax {
		t.Fatalf("got %d bytes of text, want 1 to %d", len(r.Text), pdftotextMax)
	}
	if !utf8.ValidString(r.Text) {
		t.Fatal("the cut left half a character at the end")
	}
	if !strings.HasPrefix(r.Text, "Seite für Seite\n") {
		t.Fatalf("text starts %q", r.Text[:40])
	}
}

func TestPdftotextOrdinaryOutput(t *testing.T) {
	fakePdftotext(t, `printf 'page one\n\fpage two\n\f'`)
	r, err := runPdftotext(context.Background(), []byte("%PDF-1.4"))
	if err != nil {
		t.Fatalf("runPdftotext: %v", err)
	}
	if r.Text != "page one\n"+PageBreak+"page two\n" || r.Pages != 2 { // as before: only the last page break goes
		t.Fatalf("got %q, %d pages", r.Text, r.Pages)
	}

	fakePdftotext(t, `echo broken >&2; exit 1`)
	if _, err := runPdftotext(context.Background(), []byte("%PDF-1.4")); err == nil {
		t.Fatal("a failing pdftotext should be an error (the built-in reader is tried next)")
	}
}

func TestTrimPartialRune(t *testing.T) {
	for in, want := range map[string]string{
		"abc": "abc", "ab\xc3": "ab", "a\xe2\x82": "a", "a\xf0\x9f\x98": "a", "é": "é", "": "", "\xef\xbf\xbd": "\xef\xbf\xbd",
	} {
		if got := string(trimPartialRune([]byte(in))); got != want {
			t.Errorf("trimPartialRune(%q) = %q, want %q", in, got, want)
		}
	}
}
