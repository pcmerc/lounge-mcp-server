package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"mcpserver/internal/chat"
	"mcpserver/internal/docs"
	"mcpserver/internal/mcp"
	"mcpserver/internal/media"
)

// Documents: downloads of shared documents, and bots' reference libraries.

func init() {
	methods["botLibrary"] = (*Gateway).botLibrary
	methods["removeLibraryDoc"] = (*Gateway).removeLibraryDoc
}

// serveDoc sends a stored document, always as a download (never shown in
// the page: a shared web page must not run as the Lounge), under the name
// it was added with. The name comes from the server's records, never from
// the link, so a link can't rename a document into a program (notes.txt
// saved as run.bat).
func serveDoc(w http.ResponseWriter, r *http.Request, path, kind, name string) {
	if name = cleanFileName(name); name == "" || name == "picture" {
		name = "document." + kind
	}
	if kind == "txt" && !strings.Contains(filepath.Ext(name), ".") {
		name += ".txt"
	}
	h := w.Header()
	h.Set("Content-Type", docs.Type(kind))
	if kind == "txt" || kind == "md" || kind == "csv" || kind == "html" {
		h.Set("Content-Type", docs.Type(kind)+"; charset=utf-8")
	}
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

// GET /ui/doc/{conv}/{id}: a document shared in a conversation.
func (g *Gateway) handleDoc(w http.ResponseWriter, r *http.Request, me *chat.User) {
	convID := r.PathValue("conv")
	if _, e := g.readable(r.Context(), me, convID); e != nil {
		http.NotFound(w, r)
		return
	}
	path, kind, name, err := g.chat.ConvDocFile(convID, r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serveDoc(w, r, path, kind, name)
}

// GET /ui/library/{bot}/{id}: a document from a bot's library (for the
// people who can change the bot).
func (g *Gateway) handleLibraryDoc(w http.ResponseWriter, r *http.Request, me *chat.User) {
	b, err := g.chat.Store().GetBot(r.Context(), r.PathValue("bot"))
	if err != nil || !g.canManageBot(me, &b) {
		http.NotFound(w, r)
		return
	}
	path, kind, name, err := g.chat.LibraryDocFile(b.Name, r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serveDoc(w, r, path, kind, name)
}

// POST /ui/library/upload: bot, files. Adds documents to a bot's library.
func (g *Gateway) handleLibraryUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if !g.chat.DocumentsOn() {
		fail(http.StatusNotFound, "Documents are off on this server (it was started without -media-dir).")
		return
	}
	if g.chatUploads.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of files for one hour. Try again a bit later.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFilesPerMessage*media.MaxUpload+1<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		fail(http.StatusBadRequest, "The upload didn't arrive in one piece (files can be up to 20 MB).")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	b, err := g.chat.Store().GetBot(r.Context(), r.FormValue("bot"))
	if err != nil {
		fail(http.StatusNotFound, "That bot doesn't exist.")
		return
	}
	if !g.canManageBot(me, &b) {
		fail(http.StatusForbidden, "Only this bot's creator or an admin can change its library.")
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 || len(files) > maxFilesPerMessage {
		fail(http.StatusBadRequest, "Choose 1 to 10 documents.")
		return
	}
	var total int64
	for _, fh := range files {
		total += fh.Size
	}
	record, err := g.chargeUpload(r.Context(), me, total)
	if err != nil {
		fail(http.StatusTooManyRequests, capitalize(err.Error())+".")
		return
	}
	var added []chat.DocRef
	var problems []string
	for _, fh := range files {
		name := cleanFileName(fh.Filename)
		f, err := fh.Open()
		if err != nil {
			problems = append(problems, name+": couldn't read it")
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, media.MaxUpload+1))
		f.Close()
		if err != nil || len(data) > media.MaxUpload {
			problems = append(problems, name+": too big (up to 20 MB)")
			continue
		}
		if !docs.Looks(name, data[:min(len(data), 16)]) && !(g.chat.DocReadersOn() && docs.ReaderKinds[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))] != "") {
			problems = append(problems, name+": not a document (PDF, Word, Excel, PowerPoint, OpenDocument, e-book, email, web page or text; with a document reader also pictures of pages and old Office files)")
			continue
		}
		d, err := g.chat.AddLibraryDocument(r.Context(), b.Name, name, me.ID, data)
		if err != nil {
			var ie *chat.InputError
			if errors.As(err, &ie) {
				problems = append(problems, ie.Msg)
			} else {
				g.log.Printf("web: library for %s: %v", b.Name, err)
				problems = append(problems, name+": couldn't save it")
			}
			continue
		}
		g.chatUploads.fail(me.ID)
		added = append(added, d)
	}
	if len(added) > 0 {
		record()
		g.note(r, me.ID, "addLibraryDocs", b.Name, true, "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "problems": problems, "library": nonNilDocs(g.chat.Library(b.Name))})
}

func nonNilDocs(l []chat.DocRef) []chat.DocRef {
	if l == nil {
		return []chat.DocRef{}
	}
	return l
}

func (g *Gateway) botLibrary(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, err := g.chat.Store().GetBot(ctx, p.Bot)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That bot doesn't exist.")
	}
	if !g.canManageBot(me, &b) {
		return nil, forbidden("Only this bot's creator or an admin can see its library.")
	}
	return map[string]any{"library": nonNilDocs(g.chat.Library(b.Name)), "enabled": g.chat.DocumentsOn()}, nil
}

func (g *Gateway) removeLibraryDoc(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
		ID  string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, err := g.chat.Store().GetBot(ctx, p.Bot)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That bot doesn't exist.")
	}
	if !g.canManageBot(me, &b) {
		return nil, forbidden("Only this bot's creator or an admin can change its library.")
	}
	if err := g.chat.RemoveLibraryDocument(ctx, b.Name, p.ID); errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That document isn't in the library.")
	} else if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"library": nonNilDocs(g.chat.Library(b.Name))}, nil
}
