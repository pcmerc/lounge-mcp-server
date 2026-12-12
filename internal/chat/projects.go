package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

// Projects: files bots write (and people upload) in a conversation, such as
// a small website or a script.
//
// A version of a project is a message: its Data["project"] lists every file
// (path, size, SHA-256) and what changed. File contents are stored once per
// conversation by content in the media folder, so versions are cheap, and
// deleting the conversation deletes them. Deleting the message that made a
// version makes the one before it current again. No database tables.
//
// Bots create files in one of two ways (Bot.Files):
//
//   - FilesTool: write_files and read_file tools, for models that call tools.
//   - FilesBlocks: the bot writes each file in a fenced code block named
//     with its path (```html index.html); the server takes the blocks out of
//     the message and saves them. Works with any model.
//
// Named code blocks are picked up in tool mode too, since models don't
// always use the tool.

const (
	FilesOff    = "off"
	FilesTool   = "tool"
	FilesBlocks = "blocks"

	writeFilesToolName = "write_files"
	readFileToolName   = "read_file"

	MaxProjectFiles     = 300
	MaxProjectFileBytes = 1 << 20  // a text file a bot writes, or a person uploads
	MaxProjectBinary    = 5 << 20  // an uploaded image, font or other binary file
	MaxProjectBytes     = 20 << 20 // one version, all files
	maxWritePerReply    = 4 << 20  // what one reply may write
	maxReadFileOutput   = 60000    // characters read_file returns
	contextFilesBudget  = 24000    // characters of file contents put in a bot's prompt
	contextFileMax      = 12000    // largest single file shown in full there
	projectScanLimit    = 20000    // messages looked through for versions
	activityFiles       = "writing files"
)

// ProjectFile is one file in a version.
type ProjectFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA    string `json:"sha"`
	Binary bool   `json:"binary,omitempty"`
}

// Project is a version of a project, as kept on the message that made it.
type Project struct {
	Name    string        `json:"name"`
	Version int           `json:"version"`
	Files   []ProjectFile `json:"files"`
	Added   []string      `json:"added,omitempty"`
	Changed []string      `json:"changed,omitempty"`
	Removed []string      `json:"removed,omitempty"`
	Summary string        `json:"summary,omitempty"`
}

func (p *Project) file(path string) (ProjectFile, bool) {
	for _, f := range p.Files {
		if f.Path == path {
			return f, true
		}
	}
	return ProjectFile{}, false
}

func (p *Project) totalBytes() int64 {
	var n int64
	for _, f := range p.Files {
		n += f.Size
	}
	return n
}

// ProjectOf returns the project version a message made, if any.
func ProjectOf(m Message) (*Project, bool) {
	raw, ok := m.Data["project"]
	if !ok || raw == nil {
		return nil, false
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	var p Project
	if json.Unmarshal(b, &p) != nil || p.Name == "" {
		return nil, false
	}
	return &p, true
}

func (b *Bot) filesMode() string {
	switch b.Files {
	case FilesTool, FilesBlocks:
		return b.Files
	}
	return FilesOff
}

// filesOn: projects can be stored here, and an admin hasn't switched them off.
func (s *Service) filesOn() bool { return s.media != nil && s.FeatureOn(FeatureFiles) }

// FilesOn reports whether projects are available.
func (s *Service) FilesOn() bool { return s.filesOn() }

// ---------------------------------------------------------------- names and paths

var projectNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// CleanProjectName lowercases a name and turns spaces into dashes.
func CleanProjectName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '_' }), "-")
	if !projectNameRe.MatchString(name) {
		return "", inputErr("a project name is 1-40 letters, digits and dashes, like portfolio-site")
	}
	return name, nil
}

// CleanProjectPath checks a file path from a model or an upload: relative,
// no "..", no empty or hidden-trick segments, printable, not too deep.
func CleanProjectPath(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || len(p) > 200 {
		return "", fmt.Errorf("%q isn't a usable file path (use a relative path like css/style.css)", p)
	}
	parts := strings.Split(p, "/")
	if len(parts) > 10 {
		return "", fmt.Errorf("%q is nested too deeply", p)
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || len(seg) > 100 || strings.TrimSpace(seg) != seg {
			return "", fmt.Errorf("%q isn't a usable file path", p)
		}
		for _, r := range seg {
			if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-+@ ()[]", r)) {
				return "", fmt.Errorf("%q has a character that file paths here can't use (%q)", p, r)
			}
		}
	}
	return p, nil
}

// isText: valid UTF-8 without NUL bytes.
func isText(data []byte) bool {
	return utf8.Valid(data) && !strings.ContainsRune(string(data), 0)
}

// ---------------------------------------------------------------- finding versions

// projectRef points at a message that made a version.
type projectRef struct {
	Seq     int64
	ID      string
	Name    string
	Version int
}

// projectIndex remembers, per conversation, which messages made versions,
// so finding the current files doesn't read the whole history every reply.
type projectIndex struct {
	mu    sync.Mutex
	convs map[string]*convProjects
}

type convProjects struct {
	scanned int64 // highest seq looked at
	refs    []projectRef
	next    map[string]int // version numbers handed out but maybe not stored yet
}

func (s *Service) projects() *projectIndex {
	s.projOnce.Do(func() { s.projIdx = &projectIndex{convs: map[string]*convProjects{}} })
	return s.projIdx
}

// forgetProjects drops what's remembered about a conversation (after
// messages are deleted).
func (s *Service) forgetProjects(convID string) {
	idx := s.projects()
	idx.mu.Lock()
	delete(idx.convs, convID)
	idx.mu.Unlock()
}

// projectRefs lists the version messages of a conversation, oldest first.
func (s *Service) projectRefs(ctx context.Context, convID string) ([]projectRef, error) {
	idx := s.projects()
	idx.mu.Lock()
	defer idx.mu.Unlock()
	cp := idx.convs[convID]
	if cp == nil {
		cp = &convProjects{next: map[string]int{}}
		// First look: read backwards through the history.
		var found []projectRef
		before, seen := int64(0), 0
		for seen < projectScanLimit {
			page, err := s.store.ListMessages(ctx, convID, MessageQuery{BeforeSeq: before, Limit: 1000})
			if err != nil {
				return nil, err
			}
			if len(page) == 0 {
				break
			}
			if before == 0 {
				cp.scanned = page[len(page)-1].Seq
			}
			for i := len(page) - 1; i >= 0; i-- {
				if p, ok := ProjectOf(page[i]); ok {
					found = append(found, projectRef{Seq: page[i].Seq, ID: page[i].ID, Name: p.Name, Version: p.Version})
				}
			}
			seen += len(page)
			before = page[0].Seq
			if len(page) < 1000 {
				break
			}
		}
		for i, j := 0, len(found)-1; i < j; i, j = i+1, j-1 {
			found[i], found[j] = found[j], found[i]
		}
		cp.refs = found
		idx.convs[convID] = cp
	} else {
		// Later looks: only what's new.
		for {
			page, err := s.store.ListMessages(ctx, convID, MessageQuery{AfterSeq: cp.scanned, Limit: 1000})
			if err != nil {
				return nil, err
			}
			for _, m := range page {
				if p, ok := ProjectOf(m); ok {
					cp.refs = append(cp.refs, projectRef{Seq: m.Seq, ID: m.ID, Name: p.Name, Version: p.Version})
				}
				cp.scanned = m.Seq
			}
			if len(page) < 1000 {
				break
			}
		}
	}
	return append([]projectRef(nil), cp.refs...), nil
}

// nextVersion hands out the next version number for a project.
func (s *Service) nextVersion(convID, name string, latest int) int {
	idx := s.projects()
	idx.mu.Lock()
	defer idx.mu.Unlock()
	cp := idx.convs[convID]
	if cp == nil {
		return latest + 1
	}
	v := max(latest+1, cp.next[name]+1)
	cp.next[name] = v
	return v
}

// latestProject returns the current version of a project ("" = the project
// changed most recently), with the message that made it.
func (s *Service) latestProject(ctx context.Context, convID, name string) (*Project, Message, bool) {
	refs, err := s.projectRefs(ctx, convID)
	if err != nil {
		return nil, Message{}, false
	}
	for i := len(refs) - 1; i >= 0; i-- {
		if name != "" && refs[i].Name != name {
			continue
		}
		m, err := s.store.GetMessage(ctx, convID, refs[i].ID)
		if err != nil { // deleted elsewhere: look again from scratch next time
			s.forgetProjects(convID)
			continue
		}
		if p, ok := ProjectOf(m); ok {
			return p, m, true
		}
	}
	return nil, Message{}, false
}

// ProjectNames lists a conversation's projects, most recently changed first.
func (s *Service) projectNames(ctx context.Context, convID string) []string {
	refs, _ := s.projectRefs(ctx, convID)
	var out []string
	seen := map[string]bool{}
	for i := len(refs) - 1; i >= 0; i-- {
		if !seen[refs[i].Name] {
			seen[refs[i].Name] = true
			out = append(out, refs[i].Name)
		}
	}
	return out
}

// ProjectVersion is one entry of a project's history.
type ProjectVersion struct {
	MessageID string   `json:"message_id"`
	Version   int      `json:"version"`
	Author    string   `json:"author"`
	CreatedAt string   `json:"created_at"`
	Added     []string `json:"added,omitempty"`
	Changed   []string `json:"changed,omitempty"`
	Removed   []string `json:"removed,omitempty"`
	Files     int      `json:"files"`
}

// ProjectAt returns the version a message made, and the project's history.
func (s *Service) ProjectAt(ctx context.Context, convID, messageID string) (*Project, []ProjectVersion, error) {
	m, err := s.store.GetMessage(ctx, convID, messageID)
	if err != nil {
		return nil, nil, err
	}
	p, ok := ProjectOf(m)
	if !ok {
		return nil, nil, ErrNotFound
	}
	refs, err := s.projectRefs(ctx, convID)
	if err != nil {
		return nil, nil, err
	}
	var hist []ProjectVersion
	for _, r := range refs {
		if r.Name != p.Name {
			continue
		}
		vm, err := s.store.GetMessage(ctx, convID, r.ID)
		if err != nil {
			continue
		}
		vp, ok := ProjectOf(vm)
		if !ok {
			continue
		}
		hist = append(hist, ProjectVersion{MessageID: vm.ID, Version: vp.Version, Author: labelOf(vm),
			CreatedAt: vm.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), Added: vp.Added, Changed: vp.Changed, Removed: vp.Removed, Files: len(vp.Files)})
	}
	return p, hist, nil
}

// ProjectFileData reads one file of a version.
func (s *Service) ProjectFileData(p *Project, convID, filePath string) ([]byte, ProjectFile, error) {
	if s.media == nil {
		return nil, ProjectFile{}, ErrNotFound
	}
	f, ok := p.file(filePath)
	if !ok {
		return nil, ProjectFile{}, ErrNotFound
	}
	data, err := s.media.Blob(convID, f.SHA)
	if err != nil {
		return nil, ProjectFile{}, ErrNotFound
	}
	return data, f, nil
}

// ---------------------------------------------------------------- making versions

// FileInput is a file to write: its contents, or Delete.
type FileInput struct {
	Path    string
	Data    []byte
	Delete  bool
	Binary  bool // allowed for uploads only
	Comment string
}

// buildVersion applies changes to base (nil = a new project) and stores the
// new files. It returns nil when nothing actually changed.
func (s *Service) buildVersion(convID, name string, base *Project, changes []FileInput) (*Project, error) {
	if s.media == nil {
		return nil, errors.New("files can't be stored on this server (it was started without -media-dir)")
	}
	files := map[string]ProjectFile{}
	if base != nil {
		for _, f := range base.Files {
			files[f.Path] = f
		}
	}
	var added, changed, removed []string
	seen := map[string]bool{}
	for _, c := range changes {
		p, err := CleanProjectPath(c.Path)
		if err != nil {
			return nil, err
		}
		if seen[p] {
			continue // the last write of a path wins (changes come latest first)
		}
		seen[p] = true
		old, had := files[p]
		if c.Delete {
			if had {
				delete(files, p)
				removed = append(removed, p)
			}
			continue
		}
		binary := !isText(c.Data)
		switch {
		case binary && !c.Binary:
			return nil, fmt.Errorf("%s isn't text; only text files can be written here", p)
		case binary && len(c.Data) > MaxProjectBinary:
			return nil, fmt.Errorf("%s is too big (%s; up to %s)", p, sizeText(int64(len(c.Data))), sizeText(MaxProjectBinary))
		case !binary && len(c.Data) > MaxProjectFileBytes:
			return nil, fmt.Errorf("%s is too big (%s; files can be up to %s)", p, sizeText(int64(len(c.Data))), sizeText(MaxProjectFileBytes))
		}
		sha, err := s.media.SaveBlob(convID, c.Data)
		if err != nil {
			return nil, err
		}
		if had && old.SHA == sha {
			continue
		}
		files[p] = ProjectFile{Path: p, Size: int64(len(c.Data)), SHA: sha, Binary: binary}
		if had {
			changed = append(changed, p)
		} else {
			added = append(added, p)
		}
	}
	if len(added)+len(changed)+len(removed) == 0 {
		return nil, nil
	}
	out := &Project{Name: name, Added: sorted(added), Changed: sorted(changed), Removed: sorted(removed)}
	for _, f := range files {
		out.Files = append(out.Files, f)
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	if len(out.Files) > MaxProjectFiles {
		return nil, fmt.Errorf("a project can have up to %d files", MaxProjectFiles)
	}
	if out.totalBytes() > MaxProjectBytes {
		return nil, fmt.Errorf("the project would be %s; projects can be up to %s", sizeText(out.totalBytes()), sizeText(MaxProjectBytes))
	}
	latest := 0
	if base != nil {
		latest = base.Version
	}
	out.Version = s.nextVersion(convID, name, latest)
	return out, nil
}

func sorted(xs []string) []string { sort.Strings(xs); return xs }

func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// describeChange is a one-line summary: "added index.html; changed style.css".
func (p *Project) describeChange() string {
	var parts []string
	list := func(verb string, xs []string) {
		if len(xs) == 0 {
			return
		}
		if len(xs) > 4 {
			parts = append(parts, fmt.Sprintf("%s %s and %d more", verb, strings.Join(xs[:3], ", "), len(xs)-3))
			return
		}
		parts = append(parts, verb+" "+strings.Join(xs, ", "))
	}
	list("added", p.Added)
	list("changed", p.Changed)
	list("removed", p.Removed)
	return strings.Join(parts, "; ")
}

// ---------------------------------------------------------------- a reply's writes

// filesTurn collects what one reply writes, so the version is made once, on
// the reply message.
type filesTurn struct {
	mu      sync.Mutex
	project string // the project being written ("" = not decided yet)
	writes  []FileInput
	bytes   int
}

type filesTurnKey struct{}

func filesTurnFrom(ctx context.Context) *filesTurn {
	t, _ := ctx.Value(filesTurnKey{}).(*filesTurn)
	return t
}

func (t *filesTurn) add(project string, in []FileInput) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.project != "" && project != "" && project != t.project {
		return fmt.Errorf("this reply already writes project %q; change one project per reply", t.project)
	}
	n := 0
	for _, f := range in {
		n += len(f.Data)
	}
	if t.bytes+n > maxWritePerReply {
		return fmt.Errorf("that's more than %s of files for one reply", sizeText(maxWritePerReply))
	}
	if project != "" {
		t.project = project
	}
	t.bytes += n
	t.writes = append(t.writes, in...)
	return nil
}

// pending returns a path's contents as written so far this reply.
func (t *filesTurn) pending(p string) ([]byte, bool, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.writes) - 1; i >= 0; i-- {
		if t.writes[i].Path == p {
			return t.writes[i].Data, t.writes[i].Delete, true
		}
	}
	return nil, false, false
}

// finishFiles saves what the reply wrote (tool calls and named code blocks)
// as a new version. It returns the message text (blocks replaced by a short
// mention) and the version, or a note about why the files couldn't be saved.
func (s *Service) finishFiles(ctx context.Context, conv *Conversation, b Bot, t *filesTurn, text string) (string, *Project) {
	if t == nil || b.filesMode() == FilesOff || !s.filesOn() {
		return text, nil
	}
	shown := text
	text, blocks := takeFileBlocks(text)
	if conv.Kind == ConvConsole {
		text = shown // in the console the code stays in the reply too
	}
	if len(blocks) > 0 {
		if err := t.add("", blocks); err != nil {
			return text + "\n\n(The files weren't saved: " + err.Error() + ".)", nil
		}
	}
	t.mu.Lock()
	writes := append([]FileInput(nil), t.writes...)
	name := t.project
	t.mu.Unlock()
	if len(writes) == 0 {
		return text, nil
	}
	if name == "" {
		if names := s.projectNames(ctx, conv.ID); len(names) > 0 {
			name = names[0]
		} else {
			name = defaultProjectName(s.projectConv(conv))
		}
	}
	base, _, _ := s.latestProject(ctx, conv.ID, name)
	// Latest write of a path wins: buildVersion keeps the first it sees.
	rev := make([]FileInput, len(writes))
	for i, w := range writes {
		rev[len(writes)-1-i] = w
	}
	p, err := s.buildVersion(conv.ID, name, base, rev)
	if err != nil {
		s.log.Printf("chat: files from %s in %s: %v", b.Name, conv.ID, err)
		return strings.TrimSpace(text + "\n\n(The files weren't saved: " + err.Error() + ".)"), nil
	}
	if p == nil {
		return text, nil
	}
	if strings.TrimSpace(text) == "" {
		text = "Updated the project: " + p.describeChange() + "."
	}
	return text, p
}

// defaultProjectName names a conversation's first project after its room.
func defaultProjectName(conv *Conversation) string {
	title := conv.Title // a console chat's is its own title (projectConv)
	if conv.Kind == ConvRoom || conv.Kind == ConvConsole {
		if n, err := CleanProjectName(title); err == nil && len(n) <= 40 {
			return n
		}
		var b strings.Builder
		for _, r := range strings.ToLower(title) {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
				b.WriteRune(r)
			case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
				b.WriteByte('-')
			}
		}
		slug := strings.Trim(b.String(), "-")
		if len(slug) > 40 { // a long title: its first words
			slug = slug[:40]
			if i := strings.LastIndexByte(slug, '-'); i > 10 {
				slug = slug[:i]
			}
			slug = strings.Trim(slug, "-")
		}
		if n, err := CleanProjectName(slug); err == nil && len(n) <= 40 {
			return n
		}
	}
	return "project"
}

// ---------------------------------------------------------------- named code blocks

var (
	fileFenceRe  = regexp.MustCompile("(?ms)^[ \\t]*(```+|~~~+)([^\\n`]*)\\n(.*?)\\n[ \\t]*```+[ \\t]*$")
	fileMarkerRe = regexp.MustCompile(`^\s*(?://|#|<!--|/\*|--|;)\s*(?:file(?:name)?|path)\s*:\s*([^\s*>]+)\s*(?:-->|\*/)?\s*$`)
	headingRe    = regexp.MustCompile("^\\s*(?:#{1,6}\\s*)?(?:\\*\\*|__|`)?(?:File:\\s*)?([\\w][\\w./-]*\\.[A-Za-z0-9]{1,8}|Dockerfile|Makefile)(?:\\*\\*|__|`)?:?\\s*$")
	attrRe       = regexp.MustCompile(`(?:title|file|filename|path)=["']?([^"'\s]+)`)
	knownNames   = map[string]bool{"Dockerfile": true, "Makefile": true, "Procfile": true, "LICENSE": true, "Gemfile": true}
)

// blockPath finds a file path in a fence's info string ("html index.html",
// "index.html", "js title=app.js", "html:index.html").
func blockPath(info string) string {
	info = strings.TrimSpace(info)
	if m := attrRe.FindStringSubmatch(info); m != nil {
		return m[1]
	}
	for _, tok := range strings.Fields(info) {
		if i := strings.IndexByte(tok, ':'); i > 0 && i < len(tok)-1 { // html:index.html
			tok = tok[i+1:]
		}
		if knownNames[tok] {
			return tok
		}
		base := path.Base(tok)
		if dot := strings.LastIndexByte(base, '.'); dot > 0 && dot < len(base)-1 {
			if p, err := CleanProjectPath(tok); err == nil {
				return p
			}
		}
	}
	return ""
}

// takeFileBlocks takes named code blocks out of a reply. Unnamed blocks (an
// example, a command to run) stay in the message.
func takeFileBlocks(text string) (string, []FileInput) {
	var files []FileInput
	lines := func(s string) []string { return strings.Split(s, "\n") }
	out := fileFenceRe.ReplaceAllStringFunc(text, func(block string) string {
		m := fileFenceRe.FindStringSubmatch(block)
		info, body := m[2], m[3]
		p := blockPath(info)
		if p == "" { // a marker on the first line: // file: app.js
			if ls := lines(body); len(ls) > 0 {
				if mm := fileMarkerRe.FindStringSubmatch(ls[0]); mm != nil {
					if cp, err := CleanProjectPath(mm[1]); err == nil {
						p, body = cp, strings.Join(ls[1:], "\n")
					}
				}
			}
		}
		if p == "" {
			return block
		}
		files = append(files, FileInput{Path: p, Data: []byte(body + "\n")})
		return "📄 `" + p + "`"
	})
	// A file name on its own line just before a block: **index.html**
	if len(files) == 0 {
		ls := lines(text)
		var keep []string
		for i := 0; i < len(ls); i++ {
			if hm := headingRe.FindStringSubmatch(ls[i]); hm != nil && i+1 < len(ls) {
				rest := strings.Join(ls[i+1:], "\n")
				if loc := fileFenceRe.FindStringSubmatchIndex(rest); loc != nil && strings.TrimSpace(rest[:loc[0]]) == "" {
					if cp, err := CleanProjectPath(hm[1]); err == nil {
						body := rest[loc[6]:loc[7]]
						files = append(files, FileInput{Path: cp, Data: []byte(body + "\n")})
						keep = append(keep, "📄 `"+cp+"`")
						consumed := strings.Count(rest[:loc[1]], "\n") + 1
						i += consumed
						continue
					}
				}
			}
			keep = append(keep, ls[i])
		}
		if len(files) > 0 {
			out = strings.Join(keep, "\n")
		}
	}
	return strings.TrimSpace(out), files
}

// ---------------------------------------------------------------- what bots see

// Small local models treat every instruction as something to act on, so
// these say plainly that files are only for when someone asks for them.
const filesToolInstructions = `If someone asks you for code, a website, a script or another file, you can create or change files with the write_files tool. ` +
	`People see them under your message, can open and download them, and can preview web pages. ` +
	`Always write whole files (not excerpts or diffs). For websites, start with index.html and use relative links (css/style.css, not /css/style.css). ` +
	`Don't paste file contents into your message: just say briefly what you made or changed. ` +
	artifactTips +
	`When nobody has asked for files, just talk: don't write files, and don't mention files or projects.`

// consoleFilesInstructions: in Code, whole files go to the chat's
// project (and stay in the reply); snippets don't.
const consoleFilesInstructions = "When you write a complete file (a script, a module, a configuration file, a web page), put it in a fenced code block " +
	"whose first line names the language and the file's path, like:\n```python hello.py\nprint(\"Hello\")\n```\n" +
	"Each named block is saved to this chat's project, which the person can browse and download as one .zip with all its files. " +
	"A later block with the same path replaces the file, so keep paths the same when you change a file, and use folders in bigger projects (src/app.py). " +
	"Write named files in full, never excerpts or diffs. Short examples, commands to run and snippets go in code blocks without a file name; they aren't saved."

const filesBlockInstructions = "If someone asks you for code, a website, a script or another file, you can create or change files. " +
	"Write each file in full in a fenced code block whose first line names the language and the file's path, like:\n" +
	"```html index.html\n<!doctype html>...\n```\n" +
	"Those blocks become files that people can open, download and preview (they're taken out of your message). " +
	"Only write the files you create or change; for websites, start with index.html and use relative links (css/style.css). " +
	"Code blocks without a file name stay in your message as examples. " +
	artifactTips +
	"When nobody has asked for files, just talk: don't write files, and don't mention files or projects."

// artifactTips: what the Lounge can show live beside the conversation (the
// artifact panel), so bots pick a format it renders. Previews work offline,
// so only the bundled packages exist.
const artifactTips = "People see these live in a preview: a web page (index.html); " +
	"an interactive app, tool or dashboard as a React component in App.jsx or App.tsx with `export default function App()`; " +
	"a document in Markdown (a .md file, such as report.md; it can include ```mermaid diagrams); a diagram alone (.mmd, Mermaid); a picture (.svg). " +
	"React apps can import only react, react-dom and d3 (no other packages or CDN links); style them with Tailwind classes or a .css file, " +
	"and put extra components in more .jsx files imported with relative paths (./Chart). Prefer a single file unless more are needed. " +
	"To change something you made, write the whole file again with the same path. "

// fileWords: a message that may be about the project's files.
var fileWords = regexp.MustCompile(`(?i)\b(files?|code|html|css|js|javascript|script|site|website|page|project|app|function|bug|fix|change|edit|update|add|remove)\b|\w\.\w{1,5}\b`)

// filesContext tells a bot about the conversation's current project: the
// file list, and the contents of the smaller files when the project is in
// play (changed recently, or the latest message may be about it). Otherwise
// the bot only hears that files are available, so it doesn't steer every
// reply toward them.
func (s *Service) filesContext(ctx context.Context, conv *Conversation, b Bot, history []Message) string {
	if b.filesMode() == FilesOff || !s.filesOn() {
		return ""
	}
	var sb strings.Builder
	if conv.Kind == ConvConsole {
		sb.WriteString(consoleFilesInstructions)
	} else if b.filesMode() == FilesTool {
		sb.WriteString(filesToolInstructions)
	} else {
		sb.WriteString(filesBlockInstructions)
	}
	names := s.projectNames(ctx, conv.ID)
	if len(names) == 0 {
		return sb.String()
	}
	p, m, ok := s.latestProject(ctx, conv.ID, names[0])
	if !ok {
		return sb.String()
	}
	inPlay := false
	for i := len(history) - 1; i >= 0 && i >= len(history)-6; i-- {
		if history[i].ID == m.ID {
			inPlay = true
		}
	}
	for i := len(history) - 1; i >= 0; i-- { // the latest message from a person
		if history[i].AuthorKind == KindUser {
			if fileWords.MatchString(history[i].Content) || strings.Contains(strings.ToLower(history[i].Content), strings.ToLower(p.Name)) {
				inPlay = true
			}
			break
		}
	}
	if !inPlay {
		fmt.Fprintf(&sb, "\n\nEarlier in this conversation files were made (project %q: %d file%s). Only bring them up if asked.", p.Name, len(p.Files), plural(len(p.Files)))
		return sb.String()
	}
	fmt.Fprintf(&sb, "\n\nCurrent project %q, version %d (last changed by %s). Files:", p.Name, p.Version, labelOf(m))
	for _, f := range p.Files {
		kind := ""
		if f.Binary {
			kind = ", binary"
		}
		fmt.Fprintf(&sb, "\n- %s (%s%s)", f.Path, sizeText(f.Size), kind)
	}
	if len(names) > 1 {
		fmt.Fprintf(&sb, "\nOther projects here: %s.", strings.Join(names[1:], ", "))
		if b.filesMode() == FilesTool {
			sb.WriteString(" Name the project in write_files to change one of them.")
		}
	}
	budget := contextFilesBudget
	var shown, hidden []string
	var body strings.Builder
	for _, f := range p.Files {
		if f.Binary {
			continue
		}
		if f.Size > contextFileMax || int(f.Size) > budget {
			hidden = append(hidden, f.Path)
			continue
		}
		data, _, err := s.ProjectFileData(p, conv.ID, f.Path)
		if err != nil {
			continue
		}
		budget -= len(data)
		shown = append(shown, f.Path)
		fmt.Fprintf(&body, "\n\n--- %s ---\n%s", f.Path, strings.TrimRight(string(data), "\n"))
	}
	if len(shown) > 0 {
		sb.WriteString("\n\nCurrent contents (change them by writing the whole file again):")
		sb.WriteString(body.String())
	}
	if len(hidden) > 0 {
		if b.filesMode() == FilesTool {
			fmt.Fprintf(&sb, "\n\nNot shown here (too long): %s. Use read_file to see one before changing it.", strings.Join(hidden, ", "))
		} else {
			fmt.Fprintf(&sb, "\n\nNot shown here (too long): %s. Only rewrite them if you're asked to and know their contents.", strings.Join(hidden, ", "))
		}
	}
	return sb.String()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// projectNote is how a version appears in a message's text in bots' context.
func projectNote(m Message) string {
	p, ok := ProjectOf(m)
	if !ok {
		return ""
	}
	return fmt.Sprintf("[project %s, version %d: %s]", p.Name, p.Version, p.describeChange())
}

// ---------------------------------------------------------------- tools

type writeFilesTool struct {
	svc  *Service
	bot  Bot
	conv *Conversation
}

func (t *writeFilesTool) Name() string { return writeFilesToolName }
func (t *writeFilesTool) Description() string {
	return "Create, replace or delete files in this conversation's project. Write each file's complete contents. " +
		"People can view, download and preview the files. Use relative paths like index.html or css/style.css."
}
func (t *writeFilesTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"project": map[string]any{"type": "string", "description": "Project name, like portfolio-site. Leave out to use the current project (or start one)."},
		"files": map[string]any{"type": "array", "description": "Files to write, each in full", "items": map[string]any{
			"type": "object", "properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "Relative path, like index.html or src/app.js"},
				"content": map[string]any{"type": "string", "description": "The whole file"},
			}, "required": []string{"path", "content"}}},
		"delete": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Paths of files to remove"},
	}, "required": []string{"files"}}
}
func (t *writeFilesTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}

type writeFilesArgs struct {
	Project string `json:"project"`
	Files   []struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	} `json:"files"`
	Delete []string `json:"delete"`
}

func (t *writeFilesTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	ft := filesTurnFrom(ctx)
	if ft == nil {
		return tools.Result{}, errors.New("files can't be written right now")
	}
	var a writeFilesArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return tools.Result{}, errors.New("give files as a list of {path, content}")
	}
	if len(a.Files) == 0 && len(a.Delete) == 0 {
		return tools.Result{}, errors.New("no files given")
	}
	name := ""
	if strings.TrimSpace(a.Project) != "" {
		n, err := CleanProjectName(a.Project)
		if err != nil {
			return tools.Result{}, err
		}
		name = n
	}
	var in []FileInput
	var paths []string
	for _, f := range a.Files {
		p, err := CleanProjectPath(f.Path)
		if err != nil {
			return tools.Result{}, err
		}
		if len(f.Content) > MaxProjectFileBytes {
			return tools.Result{}, fmt.Errorf("%s is too big (files can be up to %s)", p, sizeText(MaxProjectFileBytes))
		}
		in = append(in, FileInput{Path: p, Data: []byte(f.Content)})
		paths = append(paths, p)
	}
	for _, d := range a.Delete {
		p, err := CleanProjectPath(d)
		if err != nil {
			return tools.Result{}, err
		}
		in = append(in, FileInput{Path: p, Delete: true})
		paths = append(paths, p+" (deleted)")
	}
	if err := ft.add(name, in); err != nil {
		return tools.Result{}, err
	}
	t.svc.activity(t.conv.ID, KindBot, t.bot.Name, t.bot.Label(), activityFiles, true)
	return tools.Result{Output: "Saved " + strings.Join(paths, ", ") + ". They appear with your message when you finish. " +
		"Don't repeat the contents in your message; say briefly what you did."}, nil
}

type readFileTool struct {
	svc  *Service
	bot  Bot
	conv *Conversation
}

func (t *readFileTool) Name() string { return readFileToolName }
func (t *readFileTool) Description() string {
	return "Read a file from this conversation's project (as it is now, including files you wrote in this reply)."
}
func (t *readFileTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"project": map[string]any{"type": "string", "description": "Project name; leave out for the current project"},
		"path":    map[string]any{"type": "string", "description": "The file's path, like index.html"},
	}, "required": []string{"path"}}
}
func (t *readFileTool) MaxOutput() int { return maxReadFileOutput }
func (t *readFileTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	raw, _ := json.Marshal(map[string]string{"path": strings.Join(args, " ")})
	return t.RunJSON(ctx, raw)
}
func (t *readFileTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Project string `json:"project"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return tools.Result{}, errors.New("give a path")
	}
	p, err := CleanProjectPath(a.Path)
	if err != nil {
		return tools.Result{}, err
	}
	if ft := filesTurnFrom(ctx); ft != nil {
		if data, deleted, ok := ft.pending(p); ok {
			if deleted {
				return tools.Result{}, fmt.Errorf("you deleted %s in this reply", p)
			}
			return tools.Result{Output: string(data)}, nil
		}
	}
	name := ""
	if a.Project != "" {
		if name, err = CleanProjectName(a.Project); err != nil {
			return tools.Result{}, err
		}
	}
	proj, _, ok := t.svc.latestProject(ctx, t.conv.ID, name)
	if !ok {
		return tools.Result{}, errors.New("there are no files yet")
	}
	data, f, err := t.svc.ProjectFileData(proj, t.conv.ID, p)
	if err != nil {
		return tools.Result{}, fmt.Errorf("%s isn't in project %s", p, proj.Name)
	}
	if f.Binary {
		return tools.Result{Output: fmt.Sprintf("%s is a binary file (%s); it can't be shown as text.", p, sizeText(f.Size))}, nil
	}
	return tools.Result{Output: string(data)}, nil
}

// filesTools adds write_files and read_file for a tool-mode bot.
func (s *Service) filesTools(b Bot, conv *Conversation, set map[string]tools.Tool, defs []llm.ToolDef) []llm.ToolDef {
	if b.filesMode() != FilesTool || !s.filesOn() {
		return defs
	}
	for _, t := range []tools.Tool{&writeFilesTool{svc: s, bot: b, conv: conv}, &readFileTool{svc: s, bot: b, conv: conv}} {
		desc, schema := tools.Describe(t)
		set[t.Name()] = t
		defs = append(defs, llm.ToolDef{Name: t.Name(), Description: desc, Parameters: schema})
	}
	return defs
}

// compactWriteArgs is what's kept of a write_files call in the history: the
// paths and sizes, not the contents (those are in the version).
func compactWriteArgs(raw json.RawMessage) (any, string) {
	var a writeFilesArgs
	if json.Unmarshal(raw, &a) != nil {
		return nil, writeFilesToolName
	}
	type fileNote struct {
		Path  string `json:"path"`
		Bytes int    `json:"bytes"`
	}
	var notes []fileNote
	for _, f := range a.Files {
		notes = append(notes, fileNote{f.Path, len(f.Content)})
	}
	out := map[string]any{"files": notes}
	if a.Project != "" {
		out["project"] = a.Project
	}
	if len(a.Delete) > 0 {
		out["delete"] = a.Delete
	}
	b, _ := json.Marshal(out)
	return out, writeFilesToolName + " " + string(b)
}

// ---------------------------------------------------------------- people adding files

// projectForUpload picks the project an upload goes to.
func (s *Service) projectForUpload(ctx context.Context, conv *Conversation, name string) (string, *Project, error) {
	if strings.TrimSpace(name) != "" {
		n, err := CleanProjectName(name)
		if err != nil {
			return "", nil, err
		}
		p, _, _ := s.latestProject(ctx, conv.ID, n)
		return n, p, nil
	}
	if names := s.projectNames(ctx, conv.ID); len(names) > 0 {
		p, _, _ := s.latestProject(ctx, conv.ID, names[0])
		return names[0], p, nil
	}
	return defaultProjectName(s.projectConv(conv)), nil, nil
}
