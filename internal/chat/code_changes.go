package chat

// File changes in code sessions, with snapshots for undo.
//
// Every change made through the file tools (and the Files RPCs) goes
// through applyCodeChanges: it reads what's there, works out the new
// contents for every file (an edit's text must be found exactly once), asks
// for approval where the session's mode says so (code_modes.go), saves the
// originals, then applies everything. If one step fails, the ones before it
// are put back, so a multi-file change happens completely or not at all.
//
// The originals are kept in the media folder: code/<id>.changes.jsonl (one
// record per change, grouped by checkpoint: a bot's reply, or one change by
// a person) and code/<id>.blobs/<sha256> (file contents). Undo puts a
// checkpoint's files back, and won't overwrite a file that changed again
// since, unless asked to. Shell commands can't be undone this way: the
// permission modes are what keep them in check.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/sandbox"
)

const (
	maxChangeOps    = 50        // changes in one workspace_apply
	maxCheckpoints  = 200       // listed
	maxSnapshotData = 256 << 20 // originals kept per session
)

// CodeChange is one change, as recorded.
type CodeChange struct {
	N      int       `json:"n"`
	CP     string    `json:"cp"`
	At     time.Time `json:"at"`
	By     string    `json:"by"`
	ByBot  bool      `json:"by_bot,omitempty"`
	Kind   string    `json:"kind"` // write, edit, delete, rename, undo
	Path   string    `json:"path,omitempty"`
	To     string    `json:"to,omitempty"`     // rename
	Before string    `json:"before,omitempty"` // blob of the old contents ("" = no file)
	After  string    `json:"after,omitempty"`  // blob of the new contents ("" = no file)
	Mode   string    `json:"mode,omitempty"`   // the file's permissions, like 755
	Note   string    `json:"note,omitempty"`
}

// codeOp is a change asked for.
type codeOp struct {
	Kind    string  `json:"kind"` // write, edit, delete, rename
	Path    string  `json:"path"`
	Content *string `json:"content,omitempty"` // write
	Old     string  `json:"old_text,omitempty"`
	New     string  `json:"new_text,omitempty"`
	All     bool    `json:"replace_all,omitempty"`
	To      string  `json:"to,omitempty"`
}

// codeActor is who's changing things.
type codeActor struct {
	by    string
	byBot bool
	cp    string    // checkpoint
	turn  *codeTurn // a bot's reply (nil for people)
}

// fileState is a file as found, or as it will be.
type fileState struct {
	exists bool
	data   []byte
	mode   string // like 644
}

// ---------------------------------------------------------------- storage

func (s *Service) changesPath(id string) string {
	p := s.codeLogPath(id)
	if p == "" {
		return ""
	}
	return strings.TrimSuffix(p, ".jsonl") + ".changes.jsonl"
}

func (s *Service) blobDir(id string) string {
	p := s.codeLogPath(id)
	if p == "" {
		return ""
	}
	return strings.TrimSuffix(p, ".jsonl") + ".blobs"
}

func blobKey(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *Service) putBlob(id string, b []byte) (string, error) {
	dir := s.blobDir(id)
	if dir == "" {
		return "", fmt.Errorf("no media folder for snapshots")
	}
	key := blobKey(b)
	p := filepath.Join(dir, key)
	if _, err := os.Stat(p); err == nil {
		return key, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return "", err
	}
	return key, os.Rename(tmp, p)
}

func (s *Service) getBlob(id, key string) ([]byte, error) {
	if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("bad snapshot key")
	}
	return os.ReadFile(filepath.Join(s.blobDir(id), key))
}

func (s *Service) blobBytes(id string) int64 {
	var n int64
	entries, _ := os.ReadDir(s.blobDir(id))
	for _, e := range entries {
		if fi, err := e.Info(); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// changesOf reads a session's change records.
func (s *Service) changesOf(id string) []CodeChange {
	f, err := os.Open(s.changesPath(id))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []CodeChange
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var c CodeChange
		if json.Unmarshal(sc.Bytes(), &c) == nil {
			out = append(out, c)
		}
	}
	return out
}

func (s *Service) recordChanges(id string, cs []CodeChange) error {
	p := s.changesPath(id)
	if p == "" {
		return fmt.Errorf("no media folder for snapshots")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	n := len(s.changesOf(id))
	for _, c := range cs {
		n++
		c.N = n
		b, _ := json.Marshal(c)
		if _, err := f.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- the workspace

// probe: where p really leads (must be the workspace), whether it's a
// file, and its permissions.
func (s *Service) probe(ctx context.Context, cl *sandbox.Client, cs CodeSession, full string) (fileState, error) {
	script := `r=$(realpath -m -- "$1") || exit 3; echo "$r"; if [ -d "$1" ]; then echo dir; elif [ -f "$1" ]; then echo file; stat -c %a -- "$1"; elif [ -e "$1" ]; then echo other; else echo none; fi`
	res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", script, "sh", full}, Timeout: 15 * time.Second, Limit: 4096})
	if err != nil {
		return fileState{}, err
	}
	lines := strings.Split(strings.TrimSpace(res.Output), "\n")
	if res.ExitCode != 0 || len(lines) < 2 {
		return fileState{}, inputErr("couldn't check %s", full)
	}
	real := lines[0]
	if real != sandbox.Workspace && !strings.HasPrefix(real, sandbox.Workspace+"/") {
		return fileState{}, inputErr("%s leads outside the workspace (to %s)", relPath(full), real)
	}
	switch lines[1] {
	case "dir":
		return fileState{}, inputErr("%s is a folder", relPath(full))
	case "other":
		return fileState{}, inputErr("%s isn't an ordinary file", relPath(full))
	case "none":
		return fileState{}, nil
	}
	st := fileState{exists: true, mode: "644"}
	if len(lines) > 2 {
		st.mode = strings.TrimSpace(lines[2])
	}
	data, err := cl.ReadFile(ctx, cs.ContainerID, full)
	if err != nil {
		return fileState{}, inputErr("%v", err)
	}
	st.data = data
	return st, nil
}

func relPath(full string) string { return strings.TrimPrefix(full, sandbox.Workspace+"/") }

// put makes the workspace's file match st (writing or deleting it).
func (s *Service) put(ctx context.Context, cl *sandbox.Client, cs CodeSession, cfg CodeConfig, full string, st fileState) error {
	if !st.exists {
		res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"rm", "-f", "--", full}, Timeout: 15 * time.Second, Limit: 4096})
		if err != nil {
			return err
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("couldn't delete %s: %s", relPath(full), strings.TrimSpace(res.Output))
		}
		return nil
	}
	uid, gid := cfg.uidGid()
	mode, _ := strconv.ParseInt(st.mode, 8, 64)
	if mode == 0 {
		mode = 0o644
	}
	return cl.WriteFiles(ctx, cs.ContainerID, sandbox.Workspace, []sandbox.File{{Path: relPath(full), Data: st.data, Mode: mode}}, uid, gid)
}

// ---------------------------------------------------------------- making changes

// CodeChangeResult says what was done.
type CodeChangeResult struct {
	Checkpoint string   `json:"checkpoint"`
	Files      []string `json:"files"`
	Summary    string   `json:"summary"`
}

// applyCodeChanges makes the changes, all or none (see the top of the file).
func (s *Service) applyCodeChanges(ctx context.Context, convID string, who codeActor, ops []codeOp) (CodeChangeResult, error) {
	if len(ops) == 0 {
		return CodeChangeResult{}, inputErr("no changes")
	}
	if len(ops) > maxChangeOps {
		return CodeChangeResult{}, inputErr("that's %d changes; make at most %d at once", len(ops), maxChangeOps)
	}
	if s.media == nil {
		return CodeChangeResult{}, inputErr("code sessions need the media folder")
	}
	cl, cfg, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return CodeChangeResult{}, err
	}
	unlock := s.code.locks.lock("run:" + cs.ID)
	defer func() { unlock() }() // (unlock changes while waiting for approval)

	// 1. What's there now, and what each file becomes.
	orig := map[string]fileState{} // by full path, as found
	now := map[string]fileState{}  // as it will be
	var order []string             // paths, in the order first touched
	look := func(full string) (fileState, error) {
		if st, ok := now[full]; ok {
			return st, nil
		}
		st, err := s.probe(ctx, cl, cs, full)
		if err != nil {
			return st, err
		}
		orig[full], now[full] = st, st
		order = append(order, full)
		return st, nil
	}
	var steps []string // "edit a.go" … for the summary
	renamed := map[string]bool{}
	for i, op := range ops {
		where := ""
		if len(ops) > 1 {
			where = fmt.Sprintf("change %d: ", i+1)
		}
		full, err := workspacePath(op.Path)
		if err != nil {
			return CodeChangeResult{}, inputErr("%s%v", where, err)
		}
		if full == sandbox.Workspace {
			return CodeChangeResult{}, inputErr("%sthat's the workspace folder, not a file", where)
		}
		if renamed[full] {
			return CodeChangeResult{}, inputErr("%s%s was renamed earlier in these changes; rename files in a change of their own", where, relPath(full))
		}
		st, err := look(full)
		if err != nil {
			return CodeChangeResult{}, inputErr("%s%v", where, err)
		}
		rel := relPath(full)
		switch op.Kind {
		case "write":
			if op.Content == nil {
				return CodeChangeResult{}, inputErr("%swrite needs the file's content", where)
			}
			if len(*op.Content) > maxCodeWrite {
				return CodeChangeResult{}, inputErr("%s%s is too big to write here (the limit is 1 MB)", where, rel)
			}
			mode := st.mode
			if mode == "" {
				mode = "644"
			}
			now[full] = fileState{exists: true, data: []byte(*op.Content), mode: mode}
			steps = append(steps, map[bool]string{true: "rewrite ", false: "create "}[st.exists]+rel)
		case "edit":
			if !st.exists {
				return CodeChangeResult{}, inputErr("%s%s doesn't exist (write it instead)", where, rel)
			}
			if op.Old == "" {
				return CodeChangeResult{}, inputErr("%sold_text is empty: give the exact text to replace", where)
			}
			text := string(st.data)
			n := strings.Count(text, op.Old)
			switch {
			case n == 0:
				return CodeChangeResult{}, inputErr("%sold_text isn't in %s: read the file again and copy the text exactly (spaces and line breaks too)", where, rel)
			case n > 1 && !op.All:
				return CodeChangeResult{}, inputErr("%sold_text is in %s %d times: include more of the surrounding text so it's found once, or set replace_all", where, rel, n)
			}
			if op.All {
				text = strings.ReplaceAll(text, op.Old, op.New)
			} else {
				text = strings.Replace(text, op.Old, op.New, 1)
			}
			if len(text) > maxCodeWrite {
				return CodeChangeResult{}, inputErr("%s%s would be too big (the limit is 1 MB)", where, rel)
			}
			now[full] = fileState{exists: true, data: []byte(text), mode: st.mode}
			steps = append(steps, "edit "+rel)
		case "delete":
			if !st.exists {
				return CodeChangeResult{}, inputErr("%s%s doesn't exist", where, rel)
			}
			now[full] = fileState{}
			steps = append(steps, "delete "+rel)
		case "rename":
			if !st.exists {
				return CodeChangeResult{}, inputErr("%s%s doesn't exist", where, rel)
			}
			to, err := workspacePath(op.To)
			if err != nil {
				return CodeChangeResult{}, inputErr("%s%v", where, err)
			}
			if to == full || to == sandbox.Workspace {
				return CodeChangeResult{}, inputErr("%srename needs a different new name", where)
			}
			dst, err := look(to)
			if err != nil {
				return CodeChangeResult{}, inputErr("%s%v", where, err)
			}
			if dst.exists {
				return CodeChangeResult{}, inputErr("%s%s already exists", where, relPath(to))
			}
			now[to] = st
			now[full] = fileState{}
			renamed[to] = true
			steps = append(steps, "rename "+rel+" → "+relPath(to))
		default:
			return CodeChangeResult{}, inputErr("%sunknown change %q (write, edit, delete or rename)", where, op.Kind)
		}
	}
	// What actually differs.
	var touched []string
	for _, full := range order {
		a, b := orig[full], now[full]
		if a.exists != b.exists || string(a.data) != string(b.data) {
			touched = append(touched, full)
		}
	}
	if len(touched) == 0 {
		return CodeChangeResult{Summary: "Nothing changed: the files already look like that."}, nil
	}
	summary := strings.Join(steps, ", ")
	if len(summary) > 300 {
		summary = fmt.Sprintf("%s and %d more", strings.Join(steps[:3], ", "), len(steps)-3)
	}

	// 2. Approval, where the mode needs it (with the diff).
	if who.turn != nil {
		var diff strings.Builder
		for _, full := range touched {
			diff.WriteString(fileDiff(relPath(full), orig[full], now[full]))
		}
		d := diff.String()
		if len(d) > 40<<10 {
			d = d[:40<<10] + "\n… (more)\n"
		}
		unlock() // people may run commands while it waits
		err := s.gateChange(ctx, who.turn, summary, d)
		relock := s.code.locks.lock("run:" + cs.ID)
		unlock = relock
		if err != nil {
			return CodeChangeResult{}, err
		}
		// Nothing changed meanwhile?
		for _, full := range touched {
			st, err := s.probe(ctx, cl, cs, full)
			if err != nil || st.exists != orig[full].exists || string(st.data) != string(orig[full].data) {
				return CodeChangeResult{}, inputErr("%s changed while waiting for approval; read it again and redo the change", relPath(full))
			}
		}
	}

	// 3. Keep the originals.
	if s.blobBytes(cs.ID) > maxSnapshotData {
		return CodeChangeResult{}, inputErr("this session has kept %d MB of snapshots for undo, its limit; delete the session or start a new one to keep changing files with the file tools", maxSnapshotData>>20)
	}
	type rec struct {
		full          string
		before, after string
		mode          string
	}
	var recs []rec
	for _, full := range touched {
		r := rec{full: full, mode: orig[full].mode}
		if orig[full].exists {
			if r.before, err = s.putBlob(cs.ID, orig[full].data); err != nil {
				return CodeChangeResult{}, err
			}
		}
		if now[full].exists {
			if r.after, err = s.putBlob(cs.ID, now[full].data); err != nil {
				return CodeChangeResult{}, err
			}
			if r.mode == "" {
				r.mode = now[full].mode
			}
		}
		recs = append(recs, r)
	}

	// 4. Apply, putting things back if a step fails.
	var done []string
	for _, full := range touched {
		if err := s.put(ctx, cl, cs, cfg, full, now[full]); err != nil {
			for _, back := range done {
				_ = s.put(context.WithoutCancel(ctx), cl, cs, cfg, back, orig[back])
			}
			return CodeChangeResult{}, fmt.Errorf("couldn't change %s (%v); nothing was changed", relPath(full), err)
		}
		done = append(done, full)
	}

	// 5. Record it, and say so.
	at := time.Now().UTC()
	var changes []CodeChange
	var files []string
	for _, r := range recs {
		kind := "edit"
		switch {
		case r.before == "":
			kind = "write"
		case r.after == "":
			kind = "delete"
		}
		rel := relPath(r.full)
		changes = append(changes, CodeChange{CP: who.cp, At: at, By: who.by, ByBot: who.byBot, Kind: kind, Path: rel, Before: r.before, After: r.after, Mode: r.mode})
		files = append(files, rel)
		a, b := orig[r.full], now[r.full]
		add, del := lineCounts(string(a.data), string(b.data))
		ev := CodeEvent{Kind: kind, By: who.by, ByBot: who.byBot, Path: rel, Bytes: len(b.data), CP: who.cp, Diff: fmt.Sprintf("+%d −%d", add, del)}
		s.codeEvent(cs, ev)
	}
	if err := s.recordChanges(cs.ID, changes); err != nil {
		s.log.Printf("chat: code %s: recording changes: %v", cs.ID, err)
	}
	if who.turn != nil {
		who.turn.noteChange(files...)
	}
	if who.byBot { // a console chat remembers what its model made (console_files.go)
		if _, ok := s.ConsoleChatOf(convID); ok {
			changed := map[string]*fileState{}
			for _, full := range touched {
				st := now[full]
				changed[relPath(full)] = &st
			}
			s.rememberConsoleFiles(convID, changed)
		}
	}
	go s.refreshDiff(cs)
	return CodeChangeResult{Checkpoint: who.cp, Files: files, Summary: summary}, nil
}

// ---------------------------------------------------------------- checkpoints and undo

// CodeCheckpoint is one group of changes (a bot's reply, or one change by
// a person).
type CodeCheckpoint struct {
	ID       string           `json:"id"`
	By       string           `json:"by"`
	ByBot    bool             `json:"by_bot,omitempty"`
	At       time.Time        `json:"at"`
	Files    []CheckpointFile `json:"files"`
	Undone   bool             `json:"undone,omitempty"`
	UndoneBy string           `json:"undone_by,omitempty"`
}

// CheckpointFile is a file a checkpoint changed.
type CheckpointFile struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // created, changed, deleted
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Undone  bool   `json:"undone,omitempty"`
}

// CodeCheckpoints lists a session's checkpoints, newest first.
func (s *Service) CodeCheckpoints(cs CodeSession) []CodeCheckpoint {
	all := s.changesOf(cs.ID)
	byID := map[string]*CodeCheckpoint{}
	var ids []string
	undone := map[string]map[string]string{} // cp → path ("" = all) → by
	for _, c := range all {
		if c.Kind == "undo" {
			if undone[c.CP] == nil {
				undone[c.CP] = map[string]string{}
			}
			undone[c.CP][c.Path] = c.By
			continue
		}
		cp := byID[c.CP]
		if cp == nil {
			cp = &CodeCheckpoint{ID: c.CP, By: c.By, ByBot: c.ByBot, At: c.At}
			byID[c.CP] = cp
			ids = append(ids, c.CP)
		}
		first, last := s.checkpointEnds(all, c.CP, c.Path)
		found := false
		for _, f := range cp.Files {
			found = found || f.Path == c.Path
		}
		if found {
			continue
		}
		f := CheckpointFile{Path: c.Path, Kind: "changed"}
		if first.Before == "" {
			f.Kind = "created"
		} else if last.After == "" {
			f.Kind = "deleted"
		}
		a, _ := s.getBlobText(cs.ID, first.Before)
		b, _ := s.getBlobText(cs.ID, last.After)
		f.Added, f.Removed = lineCounts(a, b)
		cp.Files = append(cp.Files, f)
	}
	out := []CodeCheckpoint{}
	for i := len(ids) - 1; i >= 0 && len(out) < maxCheckpoints; i-- {
		cp := byID[ids[i]]
		if u := undone[cp.ID]; u != nil {
			if by, ok := u[""]; ok {
				cp.Undone, cp.UndoneBy = true, by
			}
			all := true
			for j := range cp.Files {
				if _, ok := u[cp.Files[j].Path]; ok || cp.Undone {
					cp.Files[j].Undone = true
				}
				all = all && cp.Files[j].Undone
			}
			if all && !cp.Undone {
				cp.Undone = true
				for _, by := range u {
					cp.UndoneBy = by
				}
			}
		}
		out = append(out, *cp)
	}
	return out
}

// checkpointEnds: a file's first and last change in a checkpoint.
func (s *Service) checkpointEnds(all []CodeChange, cp, p string) (CodeChange, CodeChange) {
	var first, last CodeChange
	seen := false
	for _, c := range all {
		if c.CP == cp && c.Kind != "undo" && c.Path == p {
			if !seen {
				first, seen = c, true
			}
			last = c
		}
	}
	return first, last
}

func (s *Service) getBlobText(id, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	b, err := s.getBlob(id, key)
	return string(b), err
}

// CodeCheckpointDiff is a checkpoint's changes as a unified diff (one file,
// or all).
func (s *Service) CodeCheckpointDiff(cs CodeSession, cp, only string) (string, error) {
	all := s.changesOf(cs.ID)
	var paths []string
	seen := map[string]bool{}
	for _, c := range all {
		if c.CP == cp && c.Kind != "undo" && !seen[c.Path] && (only == "" || c.Path == only) {
			seen[c.Path] = true
			paths = append(paths, c.Path)
		}
	}
	if len(paths) == 0 {
		return "", inputErr("no such change")
	}
	var sb strings.Builder
	for _, p := range paths {
		first, last := s.checkpointEnds(all, cp, p)
		a, err := s.getBlobText(cs.ID, first.Before)
		if err != nil {
			return "", err
		}
		b, err := s.getBlobText(cs.ID, last.After)
		if err != nil {
			return "", err
		}
		sb.WriteString(fileDiff(p, fileState{exists: first.Before != "", data: []byte(a)}, fileState{exists: last.After != "", data: []byte(b)}))
	}
	return sb.String(), nil
}

// UndoResult says what an undo did.
type UndoResult struct {
	Restored  []string `json:"restored"`
	Conflicts []string `json:"conflicts,omitempty"` // changed again since (not touched unless forced)
}

// UndoCode puts a checkpoint's files back as they were before it (one file,
// or all). Files changed again since are left alone unless force.
func (s *Service) UndoCode(ctx context.Context, convID, cp, only, by string, force bool) (UndoResult, error) {
	cl, cfg, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return UndoResult{}, err
	}
	unlock := s.code.locks.lock("run:" + cs.ID)
	defer unlock()
	all := s.changesOf(cs.ID)
	var paths []string
	seen := map[string]bool{}
	for _, c := range all {
		if c.CP == cp && c.Kind == "undo" && (c.Path == "" || c.Path == only) {
			return UndoResult{}, inputErr("that's already been undone")
		}
	}
	for _, c := range all {
		if c.CP == cp && c.Kind != "undo" && !seen[c.Path] && (only == "" || c.Path == only) {
			seen[c.Path] = true
			paths = append(paths, c.Path)
		}
	}
	if len(paths) == 0 {
		return UndoResult{}, inputErr("no such change")
	}
	res := UndoResult{}
	type plan struct {
		full string
		want fileState
	}
	var plans []plan
	for _, p := range paths {
		first, last := s.checkpointEnds(all, cp, p)
		full := sandbox.Workspace + "/" + p
		cur, err := s.probe(ctx, cl, cs, full)
		if err != nil {
			return UndoResult{}, err
		}
		expect := last.After
		curKey := ""
		if cur.exists {
			curKey = blobKey(cur.data)
		}
		if curKey != expect && !force {
			res.Conflicts = append(res.Conflicts, p)
			continue
		}
		want := fileState{}
		if first.Before != "" {
			data, err := s.getBlob(cs.ID, first.Before)
			if err != nil {
				return UndoResult{}, fmt.Errorf("the snapshot of %s is missing: %v", p, err)
			}
			want = fileState{exists: true, data: data, mode: first.Mode}
		}
		plans = append(plans, plan{full: full, want: want})
	}
	if len(res.Conflicts) > 0 {
		return res, nil // nothing done: they decide
	}
	// Keep what's there now, so an undo can itself be undone.
	undoCP := newCheckpointID()
	var recs []CodeChange
	var done []plan
	for _, p := range plans {
		cur, _ := s.probe(ctx, cl, cs, p.full)
		if err := s.put(ctx, cl, cs, cfg, p.full, p.want); err != nil {
			for _, d := range done {
				_ = s.put(context.WithoutCancel(ctx), cl, cs, cfg, d.full, d.want)
			}
			return UndoResult{}, fmt.Errorf("couldn't restore %s: %v", relPath(p.full), err)
		}
		done = append(done, plan{full: p.full, want: cur})
		c := CodeChange{CP: undoCP, At: time.Now().UTC(), By: by, Kind: "edit", Path: relPath(p.full), Mode: cur.mode, Note: "undo " + cp}
		if cur.exists {
			c.Before, _ = s.putBlob(cs.ID, cur.data)
		}
		if p.want.exists {
			c.After, _ = s.putBlob(cs.ID, p.want.data)
		}
		switch {
		case c.Before == "":
			c.Kind = "write"
		case c.After == "":
			c.Kind = "delete"
		}
		recs = append(recs, c)
		res.Restored = append(res.Restored, relPath(p.full))
	}
	recs = append(recs, CodeChange{CP: cp, At: time.Now().UTC(), By: by, Kind: "undo", Path: only})
	if err := s.recordChanges(cs.ID, recs); err != nil {
		s.log.Printf("chat: code %s: recording undo: %v", cs.ID, err)
	}
	what := "the changes"
	if only != "" {
		what = only
	}
	s.codeEvent(cs, CodeEvent{Kind: "undo", By: by, CP: cp, Text: fmt.Sprintf("Undid %s (%s)", what, strings.Join(res.Restored, ", "))})
	go s.refreshDiff(cs)
	return res, nil
}

// deleteChanges removes a session's snapshots (DeleteCode).
func (s *Service) deleteChanges(id string) {
	if p := s.changesPath(id); p != "" {
		os.Remove(p)
	}
	if d := s.blobDir(id); d != "" {
		os.RemoveAll(d)
	}
}

// ---------------------------------------------------------------- diffs

// lineCounts: lines added and removed going from a to b.
func lineCounts(a, b string) (int, int) {
	ops := lineDiff(splitLines(a), splitLines(b))
	add, del := 0, 0
	for _, o := range ops {
		switch o.op {
		case '+':
			add++
		case '-':
			del++
		}
	}
	return add, del
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	l := strings.SplitAfter(s, "\n")
	if l[len(l)-1] == "" {
		l = l[:len(l)-1]
	}
	return l
}

type diffOp struct {
	op   byte // ' ', '-', '+'
	text string
}

// lineDiff: the shortest edit from a to b (Myers' algorithm).
func lineDiff(a, b []string) []diffOp {
	// Trim the common start and end: most edits are small.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out []diffOp
	for _, l := range a[:pre] {
		out = append(out, diffOp{' ', l})
	}
	out = append(out, myers(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, l := range a[len(a)-suf:] {
		out = append(out, diffOp{' ', l})
	}
	return out
}

func myers(a, b []string) []diffOp {
	n, m := len(a), len(b)
	if n == 0 || m == 0 || n*m > 4_000_000 { // all different, or too big to compare closely
		var out []diffOp
		for _, l := range a {
			out = append(out, diffOp{'-', l})
		}
		for _, l := range b {
			out = append(out, diffOp{'+', l})
		}
		return out
	}
	max := n + m
	v := make([]int, 2*max+2)
	var trace [][]int
	for d := 0; d <= max; d++ {
		snap := make([]int, len(v))
		copy(snap, v)
		trace = append(trace, snap)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[max+k-1] < v[max+k+1]) {
				x = v[max+k+1]
			} else {
				x = v[max+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[max+k] = x
			if x >= n && y >= m {
				return backtrack(trace, a, b, max, d)
			}
		}
	}
	return nil
}

func backtrack(trace [][]int, a, b []string, max, d int) []diffOp {
	x, y := len(a), len(b)
	var rev []diffOp
	for ; d > 0; d-- {
		v := trace[d]
		k := x - y
		var pk int
		if k == -d || (k != d && v[max+k-1] < v[max+k+1]) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := v[max+pk]
		py := px - pk
		for x > px && y > py {
			x--
			y--
			rev = append(rev, diffOp{' ', a[x]})
		}
		if x == px {
			y--
			rev = append(rev, diffOp{'+', b[y]})
		} else {
			x--
			rev = append(rev, diffOp{'-', a[x]})
		}
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, diffOp{' ', a[x]})
	}
	out := make([]diffOp, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

// fileDiff: a unified diff of one file, 3 lines of context.
func fileDiff(name string, a, b fileState) string {
	if looksBinary(a.data) || looksBinary(b.data) {
		return fmt.Sprintf("--- %s\n+++ %s\n(binary file)\n", diffName("a/", name, a.exists), diffName("b/", name, b.exists))
	}
	ops := lineDiff(splitLines(string(a.data)), splitLines(string(b.data)))
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", diffName("a/", name, a.exists), diffName("b/", name, b.exists))
	const ctx = 3
	// Hunks: runs of changes with context around them.
	type pos struct{ i, ai, bi int }
	var changes []int
	for i, o := range ops {
		if o.op != ' ' {
			changes = append(changes, i)
		}
	}
	if len(changes) == 0 {
		return ""
	}
	ai, bi := make([]int, len(ops)+1), make([]int, len(ops)+1)
	for i, o := range ops {
		ai[i+1], bi[i+1] = ai[i], bi[i]
		if o.op != '+' {
			ai[i+1]++
		}
		if o.op != '-' {
			bi[i+1]++
		}
	}
	for c := 0; c < len(changes); {
		start := max(0, changes[c]-ctx)
		end := changes[c]
		for c < len(changes) && changes[c] <= end+2*ctx {
			end = changes[c]
			c++
		}
		end = min(len(ops)-1, end+ctx)
		na, nb := 0, 0
		for i := start; i <= end; i++ {
			if ops[i].op != '+' {
				na++
			}
			if ops[i].op != '-' {
				nb++
			}
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", ai[start]+min(1, na), na, bi[start]+min(1, nb), nb)
		for i := start; i <= end; i++ {
			line := ops[i].text
			sb.WriteByte(ops[i].op)
			sb.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				sb.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return sb.String()
}

func diffName(prefix, name string, exists bool) string {
	if !exists {
		return "/dev/null"
	}
	return prefix + path.Clean(name)
}

var _ = sort.Strings
