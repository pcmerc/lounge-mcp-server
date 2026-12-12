package web

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"

	"mcpserver/internal/chat"
	"mcpserver/internal/docs"
	"mcpserver/internal/media"
)

// Pictures and documents people share in a conversation: POST /ui/upload
// as multipart/form-data with conversation_id, an optional content (the
// caption, which can @mention bots like any message), an optional reply_to
// and up to maxFilesPerMessage "files". Pictures are checked and stripped of
// hidden metadata; documents (PDF, Word…) have their text read for bots.
// All go out as one message.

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
	undo := func() {
		for _, ref := range refs {
			g.media.DeletePicture(c.ID, ref.ID)
		}
		for _, d := range docRefs {
			g.chat.DeleteDocument(c.ID, d.ID)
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
		if len(refs) > 0 || len(docRefs) > 0 {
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
		Content: r.FormValue("content"), Async: true, Images: refs, Docs: docRefs, ReplyTo: r.FormValue("reply_to"), Thread: r.FormValue("thread"),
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
