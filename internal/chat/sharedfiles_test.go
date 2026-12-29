package chat

import (
	"strings"
	"testing"
)

func TestFileKind(t *testing.T) {
	for _, c := range []struct {
		name string
		data string
		want string
	}{
		{"photos.zip", "PK\x03\x04", "archives"},
		{"backup.tar.gz", "\x1f\x8b\x08", "archives"},
		{"BIG.7Z", "7z\xbc\xaf\x27\x1c", "archives"},
		{"export", "PK\x03\x04", "archives"},
		{"setup.exe", "", "programs"},
		{"Report.pdf.exe", "%PDF-", "programs"},
		{"budget.xlsm", "PK\x03\x04", "programs"},
		{"disk.iso", "CD001", "programs"},
		{"photos.zip", "MZ\x90\x00", "programs"},
		{"readme", "#!/bin/sh\nrm -rf ~", "programs"},
		{"lib.bin", "\x7fELF", "programs"},
		{"App.class", "\xca\xfe\xba\xbe", "programs"},
		{"survey.dat", "\x00\x01", "other"},
		{"clip.mp4", "\x00\x00\x00\x18ftypmp42", "other"},
		{"logo.svg", "<svg xmlns=", "other"},
	} {
		if got := fileKind(c.name, []byte(c.data)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestFileNote(t *testing.T) {
	m := Message{Data: map[string]any{"files": []SharedFile{{ID: "1", Name: "plans.zip", Kind: "archives", Bytes: 2_500_000}, {ID: "2", Name: "x.dat", Kind: "other", Bytes: 900}}}}
	n := fileNote(m)
	if !strings.Contains(n, "plans.zip (compressed file, 2.4 MB)") || !strings.Contains(n, "x.dat (file, 900 bytes)") || !strings.Contains(n, "can't open") {
		t.Fatalf("note: %q", n)
	}
	if fileNote(Message{}) != "" {
		t.Fatal("a note for no files")
	}
}

func TestFileKindsAreNotDocuments(t *testing.T) {
	for _, name := range []string{"a.zip", "b.exe", "c.dat"} {
		if k := ingestKind(name, nil); k != "" {
			t.Errorf("%s is a kind of document: %s", name, k)
		}
	}
	seen := map[string]bool{}
	for _, k := range ingestKinds {
		for _, e := range k.Exts {
			if k.File && seen[e] {
				t.Errorf(".%s is in two kinds", e)
			}
			if !k.Picture && k.Key != "scans" {
				seen[e] = true
			}
		}
	}
}
