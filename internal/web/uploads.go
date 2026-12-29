package web

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"mcpserver/internal/chat"
	"mcpserver/internal/docs"
	"mcpserver/internal/media"
)

// Pictures, documents and other files people share in a conversation: POST
// /ui/upload as multipart/form-data with conversation_id, an optional
// content (the caption, which can @mention bots like any message), an
// optional reply_to and up to maxFilesPerMessage "files". Pictures are
// checked and stripped of hidden metadata; documents (PDF, Word…) have their
// text read for bots; other files (zip and the like) are kept as they came,
// for people to download (chat/sharedfiles.go). All go out as one message.

const maxFilesPerMessage = 10

func (g *Gateway) handleUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if g.media == nil {
		fail(http.StatusNotFound, "Sharing pictures is off on this server (it was started without -media-dir).")
		return
	}
	if g.chatUploads.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of pictures for one hour. Try again a bit later.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFilesPerMessage*media.MaxUpload+1<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(http.StatusRequestEntityTooLarge, "That's too much at once. Send fewer pictures per message.")
			return
		}
		fail(http.StatusBadRequest, "The upload didn't arrive in one piece. Try again.")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	convID := r.FormValue("conversation_id")
	c, e := g.readable(r.Context(), me, convID)
	if e != nil {
		fail(http.StatusNotFound, "That conversation doesn't exist.")
		return
	}
	if !c.IsMember(chat.KindUser, me.ID) && !isPublicRoom(&c) {
		fail(http.StatusForbidden, "Join this room first.")
		return
	}
	files := r.MultipartForm.File["files"]
	switch {
	case len(files) == 0:
		fail(http.StatusBadRequest, "Choose a picture or document to share.")
		return
	case len(files) > maxFilesPerMessage:
		fail(http.StatusBadRequest, "You can share up to 10 files in one message.")
		return
	}

	var refs []chat.ImageRef
	var docRefs []chat.DocRef
	var shared []chat.SharedFile
	undo := func() {
		for _, ref := range refs {
			g.media.DeletePicture(c.ID, ref.ID)
		}
		for _, d := range docRefs {
			g.chat.DeleteDocument(c.ID, d.ID)
		}
		for _, f := range shared {
			g.chat.DeleteSharedFile(c.ID, f.ID)
		}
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
	defer func() {
		if len(refs) > 0 || len(docRefs) > 0 || len(shared) > 0 {
			record()
		}
	}()
	for _, fh := range files {
		name := cleanFileName(fh.Filename)
		if fh.Size > media.MaxUpload {
			undo()
			fail(http.StatusRequestEntityTooLarge, name+" is too big: files can be up to 20 MB.")
			return
		}
		f, err := fh.Open()
		if err != nil {
			undo()
			fail(http.StatusBadRequest, "Couldn't read "+name+".")
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, media.MaxUpload+1))
		f.Close()
		if err != nil {
			undo()
			fail(http.StatusBadRequest, "Couldn't read "+name+".")
			return
		}
		if docs.Looks(name, data[:min(len(data), 16)]) {
			d, err := g.chat.SaveDocument(r.Context(), c.ID, name, data, r.FormValue("cloud") == "1")
			if err != nil {
				undo()
				var ie *chat.InputError
				if errors.As(err, &ie) {
					fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
				} else {
					g.log.Printf("web: saving a document in %s: %v", c.ID, err)
					fail(http.StatusInternalServerError, "Couldn't save "+name+".")
				}
				return
			}
			// Who shared it, and whether it may go to cloud models (local only unless ticked).
			if err := g.chat.NoteConvDoc(r.Context(), c.ID, d, me.ID, r.FormValue("cloud") == "1"); err != nil {
				undo()
				var ie *chat.InputError
				if errors.As(err, &ie) {
					fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
				} else {
					fail(http.StatusInternalServerError, "Couldn't save "+name+".")
				}
				return
			}
			g.chatUploads.fail(me.ID)
			docRefs = append(docRefs, d)
			continue
		}
		if !looksLikePicture(name, data) { // anything else: a file, for download (chat/sharedfiles.go)
			f, err := g.chat.SaveSharedFile(c.ID, name, data)
			if err != nil {
				undo()
				var ie *chat.InputError
				if errors.As(err, &ie) {
					fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
				} else {
					g.log.Printf("web: saving a file in %s: %v", c.ID, err)
					fail(http.StatusInternalServerError, "Couldn't save "+name+".")
				}
				return
			}
			g.chatUploads.fail(me.ID) // counts uploads, not failures
			shared = append(shared, f)
			continue
		}
		if err := g.chat.CheckPicture(name, data); err != nil { // the kinds admins allow (chat/pictures.go)
			undo()
			var ie *chat.InputError
			if errors.As(err, &ie) {
				fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
			} else {
				fail(http.StatusBadRequest, name+": "+capitalize(err.Error())+".")
			}
			return
		}
		up, err := g.media.SaveUpload(c.ID, data)
		if err != nil {
			undo()
			fail(http.StatusBadRequest, name+": "+capitalize(err.Error())+".")
			return
		}
		g.chatUploads.fail(me.ID) // counts pictures, not failures
		ref := chat.ImageRef{ID: up.ID, Width: up.Width, Height: up.Height,
			Source: chat.SourceUpload, Format: up.Ext, Name: name, Bytes: up.Bytes}
		// Who shared it, and whether it may go to cloud models (local only unless ticked).
		if err := g.chat.NoteConvImage(r.Context(), c.ID, ref, me.ID, r.FormValue("cloud") == "1"); err != nil {
			g.media.DeletePicture(c.ID, up.ID)
			undo()
			var ie *chat.InputError
			if errors.As(err, &ie) {
				fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
			} else {
				fail(http.StatusInternalServerError, "Couldn't save "+name+".")
			}
			return
		}
		refs = append(refs, ref)
	}

	res, err := g.chat.Send(r.Context(), chat.SendParams{
		ConversationID: c.ID, User: chat.Participant{ID: me.ID, Name: me.Label()},
		Content: r.FormValue("content"), Async: true, Images: refs, Docs: docRefs, Shared: shared, ReplyTo: r.FormValue("reply_to"), Thread: r.FormValue("thread"),
	})
	if err != nil && res.Message.ID == "" {
		undo()
		var ie *chat.InputError
		if errors.As(err, &ie) {
			fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
			return
		}
		g.log.Printf("web: sharing pictures in %s: %v", c.ID, err)
		fail(http.StatusInternalServerError, "Couldn't share the pictures.")
		return
	}
	g.unarchiveForMe(r.Context(), me, c.ID)
	writeJSON(w, http.StatusOK, map[string]any{"message": res.Message, "note": res.Note})
}

// pictureExts: names that say "picture". Such a file is checked as one
// (and refused if it isn't), never kept as a file to download.
var pictureExts = []string{"jpg", "jpeg", "png", "gif", "webp", "tif", "tiff", "bmp", "heic", "heif", "avif"}

// looksLikePicture: a picture by its contents or its name.
func looksLikePicture(name string, data []byte) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	return chat.IsPicture(data) || slices.Contains(pictureExts, ext)
}

// fileKinds: the kinds of file people may share, for the page, which checks
// them itself in encrypted chats (the server can't read those files).
func fileKinds(list []chat.IngestType) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		out = append(out, map[string]any{"key": t.Key, "label": t.Label, "on": t.On, "exts": t.Exts, "max_mb": t.MaxMB})
	}
	return out
}

// GET /ui/file/{conv}/{id}: a file shared in a conversation, always as a
// download of plain bytes under the name it was shared with (never one from
// the link), so a browser never shows or runs it here.
func (g *Gateway) handleSharedFile(w http.ResponseWriter, r *http.Request, me *chat.User) {
	convID := r.PathValue("conv")
	if _, e := g.readable(r.Context(), me, convID); e != nil {
		http.NotFound(w, r)
		return
	}
	path, name, err := g.chat.SharedFilePath(convID, r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	http.ServeFile(w, r, path)
}

// cleanFileName keeps a short, printable base name for display.
func cleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '"' {
			return -1
		}
		return r
	}, name)
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	if name == "" || name == "." || name == "/" {
		name = "picture"
	}
	return name
}
