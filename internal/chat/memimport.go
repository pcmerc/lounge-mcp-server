package chat

// Importing memory from other assistants. Two kinds of file come in:
//
//   - a memory.md (the Lounge's own download, Claude's memory.md and the
//     like): "## Name" headings are projects, list items and paragraphs notes;
//   - a claude.ai memory export: a .zip of Markdown files, each with a
//     "---" header (name, description, aliases…) and notes written as
//     "- [stated] …". profile.md and preferences.md hold notes about the
//     person (General); areas/*.md and topics/*.md one subject each (a
//     project each). people/*.md are notes about *other* people: never
//     imported (bots would carry them into every private chat), only counted.
//     A single file from such an export works too.
//
// Nothing is saved here: PreviewMemoryImport returns what would be added, the
// person ticks what to keep, and ImportMemoryNotes saves those, checked again
// like notes typed by hand.
//
// Safety: the zip is read in memory, never unpacked to disk, so its paths
// mean nothing outside it; only .md files are read, with limits on the
// file, on each entry and in all (zip bombs stop at the limit); links,
// folders other than the known ones and anything hidden are skipped. The
// text is only ever stored as notes, never run or followed.

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mcpserver/internal/ids"
)

const (
	maxImportFile    = 512 << 10 // the uploaded file (a zip, or one .md)
	maxImportEntries = 300       // entries in a zip
	maxImportEntry   = 256 << 10 // one Markdown file, unpacked
	maxImportTotal   = 2 << 20   // all of them, unpacked
	maxImportNotes   = 1000      // notes in a preview
)

// ImportNote is one note found in a file.
type ImportNote struct {
	Text    string `json:"text"`
	Project string `json:"project"` // "" = General
	Known   bool   `json:"known,omitempty"`
	Cut     bool   `json:"cut,omitempty"` // shortened to the longest a note can be
}

// MemoryImportPreview is what a file would add.
type MemoryImportPreview struct {
	Format  string       `json:"format"` // "claude-export", "claude-file" or "markdown"
	Notes   []ImportNote `json:"notes"`
	People  int          `json:"people"`  // notes about other people, left out
	Skipped []string     `json:"skipped"` // files not read, and why
}

var (
	memTagRe   = regexp.MustCompile(`^(\[[a-z][a-z _-]{0,24}\]\s*)+`)
	memForRe   = regexp.MustCompile(`\s*\(for=[a-z, -]{1,40}\)\s*$`)
	memLinkRe  = regexp.MustCompile(`\[\[([^\]|]{1,80})(?:\|([^\]]{1,80}))?\]\]`)
	frontKeyRe = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_-]*):\s*(.*)$`)
)

// PreviewMemoryImport reads an uploaded file (a .zip or a Markdown file) and
// says what would be added to the person's memory.
func (s *Service) PreviewMemoryImport(userID, name string, data []byte) (MemoryImportPreview, error) {
	if len(data) == 0 {
		return MemoryImportPreview{}, inputErr("that file is empty")
	}
	if len(data) > maxImportFile {
		return MemoryImportPreview{}, inputErr("that file is too big (up to 512 KB)")
	}
	var p MemoryImportPreview
	var err error
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) || strings.EqualFold(path.Ext(name), ".zip") {
		p, err = previewZip(data)
	} else {
		if !utf8.Valid(data) {
			return MemoryImportPreview{}, inputErr("that isn't a text file or a .zip")
		}
		text := string(data)
		if _, _, ok := splitFront(text); ok {
			p.Format = "claude-file"
			base := strings.TrimSuffix(path.Base(strings.ReplaceAll(name, "\\", "/")), path.Ext(name))
			kind := "areas"
			if base == "profile" || base == "preferences" {
				kind = ""
			}
			addClaudeFile(&p, kind, base, text)
		} else {
			p.Format = "markdown"
			for _, n := range parseMemoryMarkdown(text) {
				p.Notes = append(p.Notes, ImportNote{Text: n.text, Project: n.project})
			}
		}
	}
	if err != nil {
		return MemoryImportPreview{}, err
	}
	if p.Skipped == nil {
		p.Skipped = []string{}
	}
	// Tidy, drop repeats, mark what's already kept.
	m := s.UserMemoryOf(userID)
	seen := map[string]bool{}
	var out []ImportNote
	for _, n := range p.Notes {
		text, cut := tidyImportedNote(n.Text)
		if text == "" {
			continue
		}
		proj, perr := cleanProject(n.Project)
		if perr != nil {
			proj = ""
		}
		key := strings.ToLower(proj + "\x00" + text)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ImportNote{Text: text, Project: proj, Known: m.knows(text, proj), Cut: cut})
		if len(out) >= maxImportNotes {
			p.Skipped = append(p.Skipped, "more notes than can be imported at once: the rest were left out")
			break
		}
	}
	p.Notes = out
	if p.Notes == nil {
		p.Notes = []ImportNote{}
	}
	return p, nil
}

func previewZip(data []byte) (MemoryImportPreview, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return MemoryImportPreview{}, inputErr("that .zip couldn't be opened")
	}
	if len(zr.File) > maxImportEntries {
		return MemoryImportPreview{}, inputErr("that .zip has too many files (up to %d)", maxImportEntries)
	}
	p := MemoryImportPreview{Format: "claude-export"}
	// Exports may sit in one folder inside the zip ("memory/profile.md").
	root := commonRoot(zr.File)
	total := 0
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if f.FileInfo().IsDir() || strings.HasSuffix(name, "/") {
			continue
		}
		rel := strings.TrimPrefix(name, root)
		if strings.HasPrefix(rel, "__MACOSX/") || hiddenPath(rel) {
			continue
		}
		if !f.Mode().IsRegular() || strings.HasPrefix(rel, "/") || strings.Contains("/"+rel+"/", "/../") || strings.ContainsRune(rel, 0) {
			p.Skipped = append(p.Skipped, clip(rel, 80)+": not an ordinary file")
			continue
		}
		if !strings.EqualFold(path.Ext(rel), ".md") {
			p.Skipped = append(p.Skipped, clip(rel, 80)+": not a Markdown file")
			continue
		}
		dir, base := path.Split(rel)
		dir = strings.TrimSuffix(dir, "/")
		stem := strings.TrimSuffix(base, path.Ext(base))
		kind := ""
		switch {
		case dir == "" && (strings.EqualFold(stem, "profile") || strings.EqualFold(stem, "preferences")):
		case dir == "":
			kind = "markdown" // a memory.md beside them, say
		case strings.EqualFold(dir, "areas"), strings.EqualFold(dir, "topics"):
			kind = strings.ToLower(dir)
		case strings.EqualFold(dir, "people"):
			kind = "people"
		default:
			p.Skipped = append(p.Skipped, clip(rel, 80)+": not a folder memory is read from")
			continue
		}
		if f.UncompressedSize64 > maxImportEntry {
			p.Skipped = append(p.Skipped, clip(rel, 80)+": too big")
			continue
		}
		rc, err := f.Open()
		if err != nil {
			p.Skipped = append(p.Skipped, clip(rel, 80)+": couldn't be read")
			continue
		}
		// The header's size can lie: never read more than the limit.
		b, err := io.ReadAll(io.LimitReader(rc, maxImportEntry+1))
		rc.Close()
		if err != nil || len(b) > maxImportEntry {
			p.Skipped = append(p.Skipped, clip(rel, 80)+": couldn't be read, or too big")
			continue
		}
		total += len(b)
		if total > maxImportTotal {
			return MemoryImportPreview{}, inputErr("the files in that .zip are too big in all (up to 2 MB)")
		}
		if !utf8.Valid(b) {
			p.Skipped = append(p.Skipped, clip(rel, 80)+": not text")
			continue
		}
		if kind == "markdown" {
			if _, _, ok := splitFront(string(b)); !ok {
				for _, n := range parseMemoryMarkdown(string(b)) {
					p.Notes = append(p.Notes, ImportNote{Text: n.text, Project: n.project})
				}
				continue
			}
			kind = "areas"
		}
		if kind == "people" {
			p.People += len(claudeNotes(string(b)))
			continue
		}
		addClaudeFile(&p, kind, stem, string(b))
	}
	if len(p.Notes) == 0 && p.People == 0 && len(p.Skipped) == 0 {
		return MemoryImportPreview{}, inputErr("there's no memory in that .zip (expected profile.md, areas/, topics/…)")
	}
	return p, nil
}

// addClaudeFile adds one file of a claude.ai export: profile and preferences
// to General, an area or topic to a project named after it.
func addClaudeFile(p *MemoryImportPreview, kind, stem, text string) {
	front, _, _ := splitFront(text)
	project := ""
	if kind == "areas" || kind == "topics" {
		name := front["name"]
		if name == "" {
			name = stem
		}
		project = projectTitle(name)
	}
	for _, n := range claudeNotes(text) {
		p.Notes = append(p.Notes, ImportNote{Text: n, Project: project})
	}
}

// claudeNotes are a claude.ai memory file's notes: its list items (tags like
// [stated] and endings like (for=code) taken off), and paragraphs of prose
// that aren't just a label ("Work:").
func claudeNotes(text string) []string {
	_, body, ok := splitFront(text)
	if !ok {
		body = text
	}
	var out []string
	for _, n := range parseMemoryMarkdown(body) {
		t := strings.TrimSpace(n.text)
		if strings.HasSuffix(t, ":") && !strings.ContainsAny(strings.TrimSuffix(t, ":"), ".:") && utf8.RuneCountInString(t) < 60 {
			continue // a label, like "Work:"
		}
		out = append(out, t)
	}
	return out
}

// tidyImportedNote takes list marks, tags and [[links]] off a note, and cuts
// it to the longest a note can be.
func tidyImportedNote(t string) (string, bool) {
	t = strings.Join(strings.Fields(strings.ReplaceAll(t, "\n", " ")), " ")
	t = strings.TrimLeft(t, "-*+• ")
	if numbered(t) {
		t = strings.TrimSpace(t[strings.IndexAny(t, ".)")+1:])
	}
	t = memTagRe.ReplaceAllString(t, "")
	t = memForRe.ReplaceAllString(t, "")
	t = memLinkRe.ReplaceAllStringFunc(t, func(s string) string {
		m := memLinkRe.FindStringSubmatch(s)
		if m[2] != "" {
			return m[2]
		}
		return projectTitle(m[1])
	})
	t = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u200b' || r == '\u202e' || r == '\u202d' {
			return -1
		}
		return r
	}, strings.TrimSpace(t))
	if t == "" {
		return "", false
	}
	if utf8.RuneCountInString(t) > maxMemoryText {
		r := []rune(t)[:maxMemoryText-1]
		return strings.TrimSpace(string(r)) + "…", true
	}
	return t, false
}

// splitFront splits a "---" header (simple "key: value" lines) from the body.
func splitFront(text string) (map[string]string, string, bool) {
	text = strings.TrimPrefix(strings.ReplaceAll(text, "\r", ""), "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		return nil, text, false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return nil, text, false
	}
	head := text[4 : 4+end]
	body := strings.TrimPrefix(text[4+end+4:], "\n")
	front := map[string]string{}
	for _, line := range strings.Split(head, "\n") {
		if m := frontKeyRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			front[strings.ToLower(m[1])] = strings.Trim(strings.TrimSpace(m[2]), `"'`)
		}
	}
	return front, body, true
}

// projectTitle makes a file's name a project's: "chat-lounge" → "Chat lounge".
func projectTitle(name string) string {
	name = strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ", "#", "").Replace(name))
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return ""
	}
	r := []rune(name)
	if len(r) > maxProjectName {
		r = r[:maxProjectName]
	}
	r[0] = unicode.ToUpper(r[0])
	return strings.TrimSpace(string(r))
}

// commonRoot is the one folder every entry is in, if there is one ("memory/").
func commonRoot(files []*zip.File) string {
	root := ""
	for i, f := range files {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		top, _, found := strings.Cut(name, "/")
		if !found || top == "__MACOSX" {
			if !found {
				return ""
			}
			continue
		}
		if i == 0 || root == "" {
			root = top
		} else if top != root {
			return ""
		}
	}
	if root == "" || strings.EqualFold(root, "areas") || strings.EqualFold(root, "topics") || strings.EqualFold(root, "people") {
		return ""
	}
	return root + "/"
}

func hiddenPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ImportMemoryNotes saves the notes the person chose from a preview: each is
// checked as if they'd typed it; repeats and notes already kept are skipped.
func (s *Service) ImportMemoryNotes(ctx context.Context, userID string, notes []ImportNote) (UserMemory, int, error) {
	if len(notes) > maxImportNotes {
		return UserMemory{}, 0, inputErr("too many notes at once (up to %d)", maxImportNotes)
	}
	added := 0
	m, err := s.updateUserMemory(ctx, userID, func(m *UserMemory) error {
		now := time.Now().UTC()
		for _, n := range notes {
			text, err := cleanMemoryText(n.Text)
			if err != nil {
				return err
			}
			proj, err := cleanProject(n.Project)
			if err != nil {
				return err
			}
			if m.knows(text, proj) {
				continue
			}
			if err := m.addProject(proj); err != nil {
				return err
			}
			if len(m.Items) >= maxMemoryItems {
				return inputErr("your memory is full (%d notes): delete some first, or import fewer", maxMemoryItems)
			}
			m.Items = append(m.Items, MemoryItem{ID: ids.New(), Text: text, Project: proj, Source: "import", Created: now, Updated: now})
			added++
		}
		return nil
	})
	if err != nil {
		return UserMemory{}, 0, err
	}
	return m, added, nil
}
