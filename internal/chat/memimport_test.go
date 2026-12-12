package chat

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"hash/crc32"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

type zipEntry struct {
	name, body string
	mode       fs.FileMode
}

func makeZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatalf("w.Write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const profileMD = `---
name: profile
description: John — DevOps Engineer at Epitel
sources: [chat]
aliases: [John]
---

- [stated] DevOps Engineer in the DevOps department
- [stated] also handles customer support and IT setup for new employees
`

const areaMD = `---
name: chat-lounge
description: The chat lounge project; read for related coding work
sources: [chat, cowork]
aliases: [lounge, mcp chat lounge]
---

Work:
- [stated] building a multi-user, multi-bot chat on their own MCP server
- [stated] wants security kept in mind always (for=code)
- 2026-11-02: moved backups to the NAS
- [stated] see [[profile]] and [[chat-lounge|the lounge]]
`

func TestPreviewClaudeExport(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	big := strings.Repeat("x", maxImportEntry+10)
	data := makeZip(t, []zipEntry{
		{name: "profile.md", body: profileMD},
		{name: "preferences.md", body: "---\nname: preferences\n---\n\n- [stated] keep answers short\n"},
		{name: "areas/chat-lounge.md", body: areaMD},
		{name: "areas/domain-migration.md", body: "---\nname: domain-migration\n---\n- [stated] moving subdomains\n"},
		{name: "topics/coding.md", body: "---\nname: coding\n---\n- [stated] prefers Go\n"},
		{name: "people/eli-son.md", body: "---\nname: eli-son\n---\n- [stated] Eli is 9\n- [stated] likes chess\n"},
		{name: "../evil.md", body: "- escaped\n"},
		{name: "areas/../../evil2.md", body: "- escaped\n"},
		{name: ".hidden.md", body: "- hidden\n"},
		{name: "__MACOSX/._profile.md", body: "junk"},
		{name: "notes.txt", body: "- not markdown\n"},
		{name: "secrets/keys.md", body: "- not a memory folder\n"},
		{name: "areas/link.md", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777},
		{name: "areas/huge.md", body: big},
	})
	p, err := svc.PreviewMemoryImport("ann", "memory-export.zip", data)
	if err != nil {
		t.Fatal(err)
	}
	byProject := map[string][]string{}
	for _, n := range p.Notes {
		byProject[n.Project] = append(byProject[n.Project], n.Text)
		if strings.Contains(n.Text, "[stated]") || strings.Contains(n.Text, "(for=") || strings.Contains(n.Text, "[[") {
			t.Errorf("tags left in: %q", n.Text)
		}
		if strings.Contains(n.Text, "escaped") || strings.Contains(n.Text, "hidden") || strings.Contains(n.Text, "not ") || strings.Contains(n.Text, "Eli") || strings.Contains(n.Text, "chess") {
			t.Errorf("imported what it shouldn't: %q", n.Text)
		}
		if strings.HasPrefix(n.Text, "name:") || strings.HasPrefix(n.Text, "description:") || n.Text == "---" || n.Text == "Work:" {
			t.Errorf("header or label as a note: %q", n.Text)
		}
	}
	gen := strings.Join(byProject[""], "|")
	if !strings.Contains(gen, "DevOps Engineer in the DevOps department") || !strings.Contains(gen, "keep answers short") {
		t.Errorf("General: %q", gen)
	}
	lounge := strings.Join(byProject["Chat lounge"], "|")
	for _, want := range []string{"building a multi-user", "wants security kept in mind always", "2026-11-02: moved backups to the NAS", "see Profile and the lounge"} {
		if !strings.Contains(lounge, want) {
			t.Errorf("Chat lounge lacks %q: %q", want, lounge)
		}
	}
	if len(byProject["Domain migration"]) != 1 || len(byProject["Coding"]) != 1 {
		t.Errorf("projects: %v", byProject)
	}
	if p.People != 2 {
		t.Errorf("people notes counted: %d", p.People)
	}
	skipped := strings.Join(p.Skipped, "|")
	for _, want := range []string{"notes.txt", "secrets/keys.md", "link.md", "huge.md"} {
		if !strings.Contains(skipped, want) {
			t.Errorf("not reported as skipped: %s (%s)", want, skipped)
		}
	}

	// Import what was chosen; the next preview marks it as kept.
	m, n, err := svc.ImportMemoryNotes(ctx, "ann", p.Notes)
	if err != nil || n != len(p.Notes) {
		t.Fatalf("import: %d of %d, %v", n, len(p.Notes), err)
	}
	if !slices.Contains(m.Projects, "Chat lounge") || !slices.Contains(m.Projects, "Coding") {
		t.Errorf("projects made: %v", m.Projects)
	}
	for _, it := range m.Items {
		if it.Source != "import" {
			t.Errorf("source %q", it.Source)
		}
	}
	again, _ := svc.PreviewMemoryImport("ann", "memory-export.zip", data)
	for _, n := range again.Notes {
		if !n.Known {
			t.Errorf("not marked as kept: %q", n.Text)
		}
	}
	if _, n, _ := svc.ImportMemoryNotes(ctx, "ann", p.Notes); n != 0 {
		t.Errorf("imported twice: %d", n)
	}
}

func TestPreviewWrappedExportAndSingleFiles(t *testing.T) {
	svc, _ := newService(t, &scripted{})
	// The export inside one folder.
	data := makeZip(t, []zipEntry{{name: "memory/profile.md", body: profileMD}, {name: "memory/areas/chat-lounge.md", body: areaMD}})
	p, err := svc.PreviewMemoryImport("ann", "x.zip", data)
	if err != nil || len(p.Notes) < 5 {
		t.Fatalf("wrapped: %+v %v", p, err)
	}
	// One file from an export.
	p, err = svc.PreviewMemoryImport("ann", "chat-lounge.md", []byte(areaMD))
	if err != nil || p.Format != "claude-file" || p.Notes[0].Project != "Chat lounge" {
		t.Fatalf("single area: %+v %v", p, err)
	}
	p, _ = svc.PreviewMemoryImport("ann", "profile.md", []byte(profileMD))
	if p.Notes[0].Project != "" || strings.Contains(p.Notes[0].Text, "[stated]") {
		t.Fatalf("single profile: %+v", p)
	}
	// The Lounge's own memory.md still works.
	p, _ = svc.PreviewMemoryImport("ann", "memory.md", []byte("# Memory\n\n## General\n\n- likes tea\n\n## Garden\n\n- tomatoes in May\n"))
	if p.Format != "markdown" || len(p.Notes) != 2 || p.Notes[1].Project != "Garden" {
		t.Fatalf("memory.md: %+v", p)
	}
}

func TestPreviewRefusesBadFiles(t *testing.T) {
	svc, _ := newService(t, &scripted{})
	if _, err := svc.PreviewMemoryImport("ann", "x.zip", []byte("PK\x03\x04garbage")); err == nil {
		t.Error("broken zip accepted")
	}
	if _, err := svc.PreviewMemoryImport("ann", "x.md", bytes.Repeat([]byte("a"), maxImportFile+1)); err == nil {
		t.Error("oversized file accepted")
	}
	if _, err := svc.PreviewMemoryImport("ann", "x.md", []byte{0xff, 0xfe, 0x00}); err == nil {
		t.Error("binary accepted")
	}
	var many []zipEntry
	for i := 0; i <= maxImportEntries; i++ {
		many = append(many, zipEntry{name: "areas/a" + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + ".md", body: "- x"})
	}
	if _, err := svc.PreviewMemoryImport("ann", "x.zip", makeZip(t, many)); err == nil {
		t.Error("too many entries accepted")
	}
	// A zip bomb whose header claims a small size: reading stops at the limit.
	payload := bytes.Repeat([]byte("- boom\n"), (maxImportEntry/7)+1000)
	var comp bytes.Buffer
	fw, _ := flate.NewWriter(&comp, flate.BestCompression)
	if _, err := fw.Write(payload); err != nil {
		t.Fatalf("fw.Write: %v", err)
	}
	fw.Close()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.CreateRaw(&zip.FileHeader{Name: "areas/bomb.md", Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(payload),
		CompressedSize64: uint64(comp.Len()), UncompressedSize64: 10})
	if _, err := w.Write(comp.Bytes()); err != nil {
		t.Fatalf("w.Write: %v", err)
	}
	zw.Close()
	p, err := svc.PreviewMemoryImport("ann", "bomb.zip", buf.Bytes())
	if err == nil && len(p.Notes) > 0 {
		t.Fatalf("a lying entry was read past its limit: %d notes", len(p.Notes))
	}
}

func TestTidyImportedNote(t *testing.T) {
	cases := map[string]string{
		"- [stated] likes tea":                    "likes tea",
		"[stated] [inferred] two tags":            "two tags",
		"works in Go (for=code)":                  "works in Go",
		"1. numbered":                             "numbered",
		"see [[chat-lounge]]":                     "see Chat lounge",
		"zero\u200bwidth and \u202ereversed text": "zerowidth and reversed text",
	}
	for in, want := range cases {
		if got, _ := tidyImportedNote(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	if got, cut := tidyImportedNote(strings.Repeat("a", maxMemoryText+50)); !cut || len([]rune(got)) != maxMemoryText {
		t.Errorf("long note: cut %v, %d", cut, len([]rune(got)))
	}
}
