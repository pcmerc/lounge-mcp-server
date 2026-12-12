package chat

// Syncing a code session with a folder on someone's computer. The browser
// does the comparing and the writing on that computer (static/folder.js);
// here are the session's side of it: what's in the workspace (with
// hashes), sending files in (a tar), reading one file whole, and deleting
// files (through applyCodeChanges, so it can be undone).
//
// Left out on both sides: .git, node_modules and other folders that are
// rebuilt or huge (syncSkip). When a folder first arrives in a workspace
// that isn't a Git repository, the session commits it as a starting point,
// so bots can see what changed since (git diff).

import (
	"archive/tar"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/sandbox"
)

const (
	maxSyncFiles     = 20000
	maxSyncFile      = 50 << 20  // one file
	maxSyncUpload    = 300 << 20 // one upload
	syncBatchBytes   = 24 << 20  // written to the container in batches this size
	syncHashesOutput = 16 << 20
)

// syncSkip: folders never synced (anywhere in the tree), and files.
var syncSkip = []string{".git", "node_modules", ".venv", "venv", "__pycache__", ".mypy_cache", ".pytest_cache", ".next", ".turbo", ".gradle", ".idea"}
var syncSkipFiles = []string{".DS_Store", "Thumbs.db"}

// SyncSkip lists them (the browser skips the same).
func SyncSkip() ([]string, []string) { return syncSkip, syncSkipFiles }

// skippedUpload: skippedPath, except a .git folder when keepGit.
func skippedUpload(p string, keepGit bool) bool {
	if keepGit && strings.HasPrefix(p, ".git/") {
		return slices.Contains(syncSkipFiles, path.Base(p))
	}
	return skippedPath(p)
}

func skippedPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		for _, s := range syncSkip {
			if part == s {
				return true
			}
		}
	}
	base := path.Base(p)
	for _, s := range syncSkipFiles {
		if base == s {
			return true
		}
	}
	return false
}

// CodeFileHash is a workspace file and its SHA-256.
type CodeFileHash struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

// CodeHashes lists the workspace's files (not the skipped folders) with
// their hashes.
func (s *Service) CodeHashes(ctx context.Context, convID string) ([]CodeFileHash, error) {
	cl, _, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return nil, err
	}
	var prune []string
	for i, d := range syncSkip {
		if i > 0 {
			prune = append(prune, "-o")
		}
		prune = append(prune, "-name", d)
	}
	// Each line: size TAB hash TAB path (paths with newlines are skipped).
	script := `cd /workspace || exit 0
find . \( "$@" \) -prune -o -type f -printf '%s\t%P\n' 2>/dev/null | head -n ` + strconv.Itoa(maxSyncFiles+1) + ` |
while IFS="$(printf '\t')" read -r size p; do
  h=$(sha256sum -- "$p" 2>/dev/null) || continue
  printf '%s\t%s\t%s\n' "$size" "${h%% *}" "$p"
done`
	args := append([]string{"sh", "-c", script, "sh"}, prune...)
	res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: args, Timeout: 5 * time.Minute, Limit: syncHashesOutput})
	if err != nil {
		return nil, err
	}
	if res.Truncated {
		return nil, inputErr("the workspace has too many files to compare (the limit is %d)", maxSyncFiles)
	}
	var out []CodeFileHash
	sc := bufio.NewScanner(strings.NewReader(res.Output))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 3)
		if len(f) != 3 || len(f[1]) != 64 || skippedPath(f[2]) {
			continue
		}
		size, _ := strconv.ParseInt(f[0], 10, 64)
		out = append(out, CodeFileHash{Path: f[2], Hash: f[1], Size: size})
	}
	if len(out) > maxSyncFiles {
		return nil, inputErr("the workspace has too many files to compare (the limit is %d)", maxSyncFiles)
	}
	return out, nil
}

// CodeOpenFile streams one workspace file (up to 50 MB), for writing it to
// someone's folder.
func (s *Service) CodeOpenFile(ctx context.Context, convID, p string) (io.ReadCloser, int64, error) {
	full, err := workspacePath(p)
	if err != nil {
		return nil, 0, err
	}
	cl, _, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return nil, 0, err
	}
	// Where it really is must be the workspace.
	res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"realpath", "-e", "--", full}, Timeout: 10 * time.Second, Limit: 4096})
	if err != nil {
		return nil, 0, err
	}
	real := strings.TrimSpace(res.Output)
	if res.ExitCode != 0 {
		return nil, 0, inputErr("%s doesn't exist", relPath(full))
	}
	if real != sandbox.Workspace && !strings.HasPrefix(real, sandbox.Workspace+"/") {
		return nil, 0, inputErr("%s leads outside the workspace", relPath(full))
	}
	rc, err := cl.Archive(ctx, cs.ContainerID, real)
	if err != nil {
		return nil, 0, err
	}
	tr := tar.NewReader(rc)
	h, err := tr.Next()
	if err != nil {
		rc.Close()
		return nil, 0, err
	}
	if h.Typeflag != tar.TypeReg {
		rc.Close()
		return nil, 0, inputErr("%s isn't an ordinary file", relPath(full))
	}
	if h.Size > maxSyncFile {
		rc.Close()
		return nil, 0, inputErr("%s is too big to copy (%d MB; the limit is %d MB)", relPath(full), h.Size>>20, maxSyncFile>>20)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(tr, h.Size), rc}, h.Size, nil
}

// CodeUploadResult says what an upload did.
type CodeUploadResult struct {
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Skipped  int    `json:"skipped,omitempty"`
	Baseline bool   `json:"baseline,omitempty"` // committed as the starting point
	Note     string `json:"note,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`     // the git ref holding the workspace as it was before
	GitOut   bool   `json:"git_left_out,omitempty"` // the upload's .git was left out (the session has its own)
}

// uploadOpts: where an upload came from, and how to treat it.
type uploadOpts struct {
	from     string // "their folder x", "the .zip x.zip"
	first    bool   // the workspace's first files: commit them as the starting point
	keepGit  bool   // keep a .git folder in it (unless the session already has one)
	snapshot bool   // first save the workspace as it is, in git, so this can be undone
}

// CodeUpload writes a tar of files into the workspace (replacing what's
// there at those paths). first: the folder's first arrival (commit it as
// the starting point when the workspace isn't a Git repository).
func (s *Service) CodeUpload(ctx context.Context, convID, by, folder string, r io.Reader, first bool) (CodeUploadResult, error) {
	from := "their folder"
	if folder != "" {
		from = "their folder " + folder
	}
	return s.codeUpload(ctx, convID, by, r, uploadOpts{from: from, first: first})
}

// snapshotScript saves the workspace as it is under a ref of its own
// ($2), without touching the branch, the index or any file: a commit made
// from a temporary index. A workspace that isn't a repository yet becomes
// one, with everything committed.
const snapshotScript = `cd /workspace || exit 0
[ -n "$(ls -A 2>/dev/null)" ] || exit 0
L="-c user.name=Lounge -c user.email=lounge@localhost"
if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  git init -q && git add -A && git $L commit -qm "$1" && echo "committed"; exit $?
fi
idx=$(mktemp) || exit 1
cp "$(git rev-parse --git-path index)" "$idx" 2>/dev/null
export GIT_INDEX_FILE="$idx"
git add -A && tree=$(git write-tree) || { rm -f "$idx"; exit 1; }
if parent=$(git rev-parse -q --verify HEAD); then c=$(git $L commit-tree "$tree" -p "$parent" -m "$1"); else c=$(git $L commit-tree "$tree" -m "$1"); fi
rm -f "$idx"
[ -n "$c" ] && git update-ref "$2" "$c" && echo "saved $c"`

func (s *Service) codeUpload(ctx context.Context, convID, by string, r io.Reader, o uploadOpts) (CodeUploadResult, error) {
	cl, cfg, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return CodeUploadResult{}, err
	}
	unlock := s.code.locks.lock("run:" + cs.ID)
	defer unlock()
	uid, gid := cfg.uidGid()
	res := CodeUploadResult{}
	if o.keepGit && !o.first {
		// The session's own repository wins: a second .git over it would break it.
		out, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", "[ -e /workspace/.git ] && echo yes; true"}, Timeout: 30 * time.Second, Limit: 64})
		if err != nil {
			return res, err
		}
		if strings.Contains(out.Output, "yes") {
			o.keepGit = false
			res.GitOut = true
			s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: "Left out the .git folder of " + o.from + ": the session has its own repository."})
		}
	}
	if o.snapshot && !o.first {
		ref := fmt.Sprintf("refs/lounge/before-upload-%d", time.Now().Unix())
		out, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", snapshotScript, "sh", "The workspace before uploading " + o.from, ref},
			Timeout: 3 * time.Minute, Limit: 8192})
		if err != nil || out.ExitCode != 0 {
			msg := ""
			if err == nil {
				msg = strings.TrimSpace(out.Output)
			}
			if msg != "" {
				msg = " (" + clip(msg, 200) + ")"
			}
			return res, inputErr("couldn't save the workspace as it is first (with git), so nothing was replaced%s", msg)
		}
		switch {
		case strings.Contains(out.Output, "saved"):
			res.Snapshot = ref
			s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: "Saved the workspace as it was, in git (" + ref + "). To go back: git restore --source=" + ref + " -- ."})
		case strings.Contains(out.Output, "committed"):
			res.Snapshot = "HEAD"
			s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: "Committed the workspace as it was (git), so the upload's changes show as a diff."})
		}
	}
	tr := tar.NewReader(io.LimitReader(r, maxSyncUpload+1))
	var batch []sandbox.File
	var batchBytes int
	checked := map[string]bool{}
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		// No folder on the way may lead outside the workspace (a link).
		var dirs []string
		for _, f := range batch {
			if d := path.Dir(f.Path); d != "." && !checked[d] {
				checked[d] = true
				dirs = append(dirs, sandbox.Workspace+"/"+d)
			}
		}
		for len(dirs) > 0 {
			n := min(len(dirs), 400)
			out, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: append([]string{"sh", "-c", `for d; do realpath -m -- "$d"; done`, "sh"}, dirs[:n]...),
				Timeout: 30 * time.Second, Limit: 1 << 20})
			if err != nil {
				return err
			}
			for _, real := range strings.Split(strings.TrimSpace(out.Output), "\n") {
				if real != "" && real != sandbox.Workspace && !strings.HasPrefix(real, sandbox.Workspace+"/") {
					return inputErr("a folder in the workspace leads outside it (to %s): remove that link first", real)
				}
			}
			dirs = dirs[n:]
		}
		// Files that are links now are replaced, not written through.
		var links []string
		for _, f := range batch {
			links = append(links, sandbox.Workspace+"/"+f.Path)
		}
		for len(links) > 0 {
			n := min(len(links), 400)
			if _, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: append([]string{"sh", "-c", `for f; do [ -L "$f" ] && rm -f -- "$f"; done; true`, "sh"}, links[:n]...),
				Timeout: 30 * time.Second, Limit: 4096}); err != nil {
				return err // don't write through links that are still there
			}
			links = links[n:]
		}
		if err := cl.WriteFiles(ctx, cs.ContainerID, sandbox.Workspace, batch, uid, gid); err != nil {
			return err
		}
		batch, batchBytes = nil, 0
		return nil
	}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, inputErr("that isn't a tar file the Lounge can read (%v)", err)
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			continue // folders are made as needed; links and devices aren't copied
		}
		name := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		if name == "" || name != strings.TrimPrefix(h.Name, "./") || strings.Contains(name, "\n") || skippedUpload(name, o.keepGit) {
			res.Skipped++
			continue
		}
		if h.Size > maxSyncFile {
			res.Skipped++
			continue
		}
		if res.Files >= maxSyncFiles {
			return res, inputErr("that's more than %d files; leave out folders you don't need", maxSyncFiles)
		}
		data, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return res, err
		}
		res.Bytes += int64(len(data))
		if res.Bytes > maxSyncUpload {
			return res, inputErr("that's more than %d MB; leave out folders you don't need", maxSyncUpload>>20)
		}
		mode := h.Mode & 0o777
		if mode&0o100 != 0 {
			mode = 0o755
		} else {
			mode = 0o644
		}
		batch = append(batch, sandbox.File{Path: name, Data: data, Mode: mode})
		batchBytes += len(data)
		res.Files++
		if batchBytes >= syncBatchBytes {
			if err := flush(); err != nil {
				return res, err
			}
		}
	}
	if err := flush(); err != nil {
		return res, err
	}
	what := fmt.Sprintf("%d files", res.Files)
	if res.Files == 1 {
		what = "1 file"
	}
	s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: fmt.Sprintf("Sent %s from %s (%s).", what, o.from, sizeText(res.Bytes))})
	if o.first && res.Files > 0 {
		script := `cd /workspace && if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then echo repo; else
git init -q && git add -A && git -c user.name=Lounge -c user.email=lounge@localhost commit -qm "$1" && echo committed; fi`
		out, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", script, "sh", "The workspace as it came, from " + o.from},
			Timeout: 2 * time.Minute, Limit: 8192})
		if err == nil && strings.Contains(out.Output, "committed") {
			res.Baseline = true
			s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: "Committed it as the starting point (git), so changes show as a diff."})
		}
	}
	go s.refreshDiff(cs)
	return res, nil
}

// CodeDeleteFiles deletes files (a folder's deletions coming in), as one
// change that can be undone.
func (s *Service) CodeDeleteFiles(ctx context.Context, convID, by string, paths []string) (CodeChangeResult, error) {
	var ops []codeOp
	for _, p := range paths {
		if skippedPath(p) {
			continue
		}
		ops = append(ops, codeOp{Kind: "delete", Path: p})
	}
	if len(ops) == 0 {
		return CodeChangeResult{}, nil
	}
	var res CodeChangeResult
	cp := newCheckpointID()
	for len(ops) > 0 { // applyCodeChanges takes 50 at a time; same checkpoint
		n := min(len(ops), maxChangeOps)
		r, err := s.applyCodeChanges(ctx, convID, codeActor{by: by, cp: cp}, ops[:n])
		if err != nil {
			return res, err
		}
		res.Checkpoint = r.Checkpoint
		res.Files = append(res.Files, r.Files...)
		ops = ops[n:]
	}
	return res, nil
}
