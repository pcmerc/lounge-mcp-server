package chat

// The files a Code chat's model has made, remembered with the chat
// rather than with its workspace, so they can be put back: after the
// workspace was deleted and started again (with another image, say), or
// files were deleted by hand. Three ways in: "Put back the chat's files" on
// the Code panel, a tick when starting a workspace, and the model's own
// workspace_restore tool ("put the files back").
//
// What's remembered: each file the model wrote with the file tools (or that
// was saved from a named code block), as last written (a file it deleted is
// forgotten), plus, for files it never wrote in a workspace, the latest
// version in the chat's project (files saved under replies while there was
// no workspace). Not what commands made: those weren't seen.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mcpserver/internal/tools"
)

const (
	recConsoleFiles     = "consolefiles" // conversation id → map[path]consoleFile
	maxConsoleFileBytes = 100 << 20      // remembered per chat
	maxConsoleFiles     = 2000
)

type consoleFile struct {
	Blob string    `json:"blob"` // sha256 of the contents
	Size int       `json:"size"`
	Mode string    `json:"mode,omitempty"`
	At   time.Time `json:"at"`
}

var safeIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (s *Service) consoleBlobDir(convID string) string {
	if s.media == nil || !safeIDRe.MatchString(convID) {
		return ""
	}
	return filepath.Join(s.media.Dir(), "code", "console-"+convID)
}

func (s *Service) consoleFiles(convID string) map[string]consoleFile {
	out := map[string]consoleFile{}
	if raw, ok := s.recGet(recConsoleFiles, convID); ok {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// rememberConsoleFiles notes what the model of a console chat just wrote
// (data nil: deleted).
func (s *Service) rememberConsoleFiles(convID string, changed map[string]*fileState) {
	dir := s.consoleBlobDir(convID)
	if dir == "" || len(changed) == 0 {
		return
	}
	s.consoleFilesMu.Lock()
	defer s.consoleFilesMu.Unlock()
	files := s.consoleFiles(convID)
	total := 0
	for _, f := range files {
		total += f.Size
	}
	for p, st := range changed {
		if old, ok := files[p]; ok {
			total -= old.Size
		}
		if st == nil || !st.exists {
			delete(files, p)
			continue
		}
		if total+len(st.data) > maxConsoleFileBytes || len(files) >= maxConsoleFiles {
			s.log.Printf("chat: console %s: not remembering %s (the chat's files are at their limit)", convID, p)
			delete(files, p)
			continue
		}
		key := blobKey(st.data)
		bp := filepath.Join(dir, key)
		if _, err := os.Stat(bp); err != nil {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				continue
			}
			if os.WriteFile(bp+".tmp", st.data, 0o600) != nil || os.Rename(bp+".tmp", bp) != nil {
				continue
			}
		}
		files[p] = consoleFile{Blob: key, Size: len(st.data), Mode: st.mode, At: time.Now().UTC()}
		total += len(st.data)
	}
	b, _ := json.Marshal(files)
	if err := s.recPut(context.Background(), recConsoleFiles, convID, string(b)); err != nil {
		s.log.Printf("chat: console %s: remembering files: %v", convID, err)
	}
	// Blobs nothing refers to any more.
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.Blob] = true
	}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if !keep[e.Name()] {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

func (s *Service) forgetConsoleFiles(convID string) {
	_ = s.recDel(context.Background(), recConsoleFiles, convID)
	if dir := s.consoleBlobDir(convID); dir != "" {
		os.RemoveAll(dir)
	}
}

// ChatFile is a file a console chat can put back.
type ChatFile struct {
	Path string `json:"path"`
	Size int    `json:"size"`
	From string `json:"from"` // "workspace" (the model wrote it there) or "project" (saved under a reply)
	data []byte
	mode string
}

// ConsoleChatFiles: the files of a console chat, without their contents
// unless withData.
func (s *Service) ConsoleChatFiles(ctx context.Context, convID string, withData bool) ([]ChatFile, error) {
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	if conv.Kind != ConvConsole {
		return nil, inputErr("only Code chats remember their files")
	}
	var out []ChatFile
	seen := map[string]bool{}
	for p, f := range s.consoleFiles(convID) {
		cf := ChatFile{Path: p, Size: f.Size, From: "workspace", mode: f.Mode}
		if withData {
			b, err := os.ReadFile(filepath.Join(s.consoleBlobDir(convID), f.Blob))
			if err != nil {
				continue
			}
			cf.data = b
		}
		seen[p] = true
		out = append(out, cf)
	}
	// The chat's project: its newest version.
	if msgs, err := s.store.ListMessages(ctx, convID, MessageQuery{Limit: 200}); err == nil {
		for i := len(msgs) - 1; i >= 0; i-- {
			p, ok := ProjectOf(msgs[i])
			if !ok {
				continue
			}
			for _, f := range p.Files {
				if seen[f.Path] || f.Binary || skippedPath(f.Path) {
					continue
				}
				cf := ChatFile{Path: f.Path, Size: int(f.Size), From: "project"}
				if withData {
					b, _, err := s.ProjectFileData(p, convID, f.Path)
					if err != nil {
						continue
					}
					cf.data = b
				}
				seen[f.Path] = true
				out = append(out, cf)
			}
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// RestoreResult says what putting the files back did.
type RestoreResult struct {
	Written    []string `json:"written"`
	Same       int      `json:"same"` // already there as they were
	Checkpoint string   `json:"checkpoint,omitempty"`
}

// RestoreConsoleFiles writes a console chat's files back into its workspace
// (the ones missing or different), as one undoable step. who is a person,
// or the model's turn (then the permission mode applies).
func (s *Service) restoreConsoleFiles(ctx context.Context, convID string, who codeActor) (RestoreResult, error) {
	files, err := s.ConsoleChatFiles(ctx, convID, true)
	if err != nil {
		return RestoreResult{}, err
	}
	if len(files) == 0 {
		return RestoreResult{}, inputErr("this chat has no files to put back yet")
	}
	cl, _, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return RestoreResult{}, err
	}
	var res RestoreResult
	var ops []codeOp
	var exec []string
	for _, f := range files {
		full, err := workspacePath(f.Path)
		if err != nil {
			continue
		}
		if st, err := s.probe(ctx, cl, cs, full); err == nil && st.exists && string(st.data) == string(f.data) {
			res.Same++
			continue
		}
		text := string(f.data)
		ops = append(ops, codeOp{Kind: "write", Path: f.Path, Content: &text})
		if len(f.mode) == 3 && strings.ContainsAny(f.mode[:1], "1357") {
			exec = append(exec, full)
		}
	}
	if who.cp == "" {
		who.cp = newCheckpointID()
	}
	for len(ops) > 0 {
		n := min(len(ops), maxChangeOps)
		r, err := s.applyCodeChanges(ctx, convID, who, ops[:n])
		if err != nil {
			return res, err
		}
		res.Checkpoint = r.Checkpoint
		res.Written = append(res.Written, r.Files...)
		ops = ops[n:]
	}
	if len(exec) > 0 { // scripts stay runnable
		if _, err := s.CodeRun(ctx, convID, who.by, who.byBot, "chmod +x "+shellQuoteAll(exec), 0); err != nil {
			return res, fmt.Errorf("the files were written, but making scripts runnable failed: %w", err)
		}
	}
	return res, nil
}

// RestoreConsoleFiles: by a person (the Code panel, or starting a workspace).
func (s *Service) RestoreConsoleFiles(ctx context.Context, convID, by string) (RestoreResult, error) {
	return s.restoreConsoleFiles(ctx, convID, codeActor{by: by})
}

func shellQuoteAll(paths []string) string {
	q := make([]string, len(paths))
	for i, p := range paths {
		q[i] = "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

// workspaceRestoreTool: the model puts the chat's files back when asked.
type workspaceRestoreTool struct{ codeTool }

func (t *workspaceRestoreTool) Name() string { return "workspace_restore" }
func (t *workspaceRestoreTool) Description() string {
	return "Put back into the workspace the files you made earlier in this chat (after the workspace was reset, started again with another image, or files were deleted). " +
		"Only files that are missing or different are written; it says which."
}
func (t *workspaceRestoreTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *workspaceRestoreTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, nil)
}
func (t *workspaceRestoreTool) RunJSON(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	res, err := t.svc.restoreConsoleFiles(ctx, t.conv, t.actor())
	if err != nil {
		return tools.Result{}, err
	}
	if len(res.Written) == 0 {
		return tools.Result{Output: fmt.Sprintf("All %d files are already there.", res.Same)}, nil
	}
	return tools.Result{Output: fmt.Sprintf("Put back %d files: %s (%d were already there).", len(res.Written), strings.Join(res.Written, ", "), res.Same)}, nil
}
