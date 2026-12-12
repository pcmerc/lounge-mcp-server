package web

// Syncing a code session with a folder on someone's computer: the session's
// side (chat/code_sync.go). The browser compares and writes on the
// computer (static/folder.js).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["codeChatFiles"] = (*Gateway).codeChatFiles
	methods["codeRestoreFiles"] = (*Gateway).codeRestoreFiles
	methods["codeHashes"] = (*Gateway).codeHashes
	methods["codeDeleteFiles"] = (*Gateway).codeDeleteFiles
	setLimit("codeHashes", 30, time.Minute)
	setLimit("codeDeleteFiles", 30, time.Minute)
	setLimit("codeUpload", 30, time.Minute)
}

func (g *Gateway) codeHashes(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p codeParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	files, err := g.chat.CodeHashes(ctx, c.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	if files == nil {
		files = []chat.CodeFileHash{}
	}
	dirs, names := chat.SyncSkip()
	return map[string]any{"files": files, "skip_dirs": dirs, "skip_files": names}, nil
}

func (g *Gateway) codeDeleteFiles(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string   `json:"conversation_id"`
		Paths          []string `json:"paths"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if len(p.Paths) > 2000 {
		return nil, badParams("That's a lot of files to delete at once (2,000 at most).")
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	res, err := g.chat.CodeDeleteFiles(ctx, c.ID, me.Label(), p.Paths)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return res, nil
}

// POST /ui/code/{conv}/upload?folder=name&first=1: a tar of files from a
// folder, into the workspace.
func (g *Gateway) handleCodeUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	c, _, e := g.codeConv(r.Context(), me, r.PathValue("conv"))
	if e != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": e.Message})
		return
	}
	if g.limitHit(me, "codeUpload") {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "That's a lot of uploads in a short time; wait a moment."})
		return
	}
	folder := path.Base(path.Clean("/" + r.URL.Query().Get("folder")))
	if folder == "/" || len(folder) > 120 {
		folder = ""
	}
	res, err := g.chat.CodeUpload(r.Context(), c.ID, me.Label(), folder, http.MaxBytesReader(w, r.Body, 310<<20), r.URL.Query().Get("first") == "1")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": inputOrInternal(err).Message})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// POST /ui/code/{conv}/upload-zip?name=x.zip&first=1: a project as a .zip,
// into the workspace (chat/code_zip.go). The body is the .zip; it's kept in a
// private temporary file while it's read (a zip is read from its end), and
// removed straight after.
func (g *Gateway) handleCodeUploadZip(w http.ResponseWriter, r *http.Request, me *chat.User) {
	c, _, e := g.codeConv(r.Context(), me, r.PathValue("conv"))
	if e != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": e.Message})
		return
	}
	if g.limitHit(me, "codeUpload") {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "That's a lot of uploads in a short time; wait a moment."})
		return
	}
	name := path.Base(path.Clean("/" + strings.ReplaceAll(r.URL.Query().Get("name"), "\\", "/")))
	if name == "/" || len(name) > 120 || strings.ContainsAny(name, "\n\r") {
		name = "project.zip"
	}
	tmp, err := os.CreateTemp("", "lounge-zip-*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "couldn't receive the file"})
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, http.MaxBytesReader(w, r.Body, maxZipUpload))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("That .zip is too big (up to %d MB).", maxZipUpload>>20)})
		return
	}
	if n == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That file is empty."})
		return
	}
	tmp.Close()
	res, err := g.chat.CodeUploadZip(r.Context(), c.ID, me.Label(), name, tmp.Name(), r.URL.Query().Get("first") == "1")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": inputOrInternal(err).Message})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// maxZipUpload: the largest .zip a project can come in (packed); unpacked,
// the folder limits apply (300 MB, 20,000 files).
const maxZipUpload = 300 << 20

// GET /ui/code/{conv}/raw?path=…: one workspace file, to write to a folder.
// Always a download, never shown as a page (it's whatever is in the
// workspace).
func (g *Gateway) handleCodeRaw(w http.ResponseWriter, r *http.Request, me *chat.User) {
	c, _, e := g.codeConv(r.Context(), me, r.PathValue("conv"))
	if e != nil {
		http.Error(w, e.Message, http.StatusNotFound)
		return
	}
	rc, size, err := g.chat.CodeOpenFile(r.Context(), c.ID, r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, inputOrInternal(err).Message, http.StatusNotFound)
		return
	}
	defer rc.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", `attachment; filename="file"`)
	h.Set("Content-Length", fmt.Sprint(size))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, rc)
}

// codeChatFiles: the files a Code chat remembers (console_files.go).
func (g *Gateway) codeChatFiles(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	files, err := g.chat.ConsoleChatFiles(ctx, c.ID, false)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"files": files}, nil
}

// codeRestoreFiles puts them back into the workspace.
func (g *Gateway) codeRestoreFiles(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	res, err := g.chat.RestoreConsoleFiles(ctx, c.ID, me.Label())
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return res, nil
}
