package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/media"
)

// End-to-end encrypted direct chats (chat/e2e.go). The server only passes
// on public keys, wrapped keys and ciphertext.

func init() {
	methods["e2eStatus"] = (*Gateway).e2eStatus
	methods["setE2EKey"] = (*Gateway).setE2EKey
	methods["enableE2E"] = (*Gateway).enableE2E
	methods["shareE2EKey"] = (*Gateway).shareE2EKey
	methods["sendEncrypted"] = (*Gateway).sendEncrypted
	methods["rewrapE2EKey"] = (*Gateway).rewrapE2EKey
	sensitiveMethods["rewrapE2EKey"] = true // a bad copy would lock them out
}

func publicPart(k chat.E2EKey) map[string]any {
	return map[string]any{"user_id": k.UserID, "key_id": k.KeyID, "public": k.Public, "created_at": k.CreatedAt}
}

// e2eStatus: my key (with its encrypted private part), and for a chat: the
// other person's public key, whether it's encrypted, and the chat key
// wrapped for me.
func (g *Gateway) e2eStatus(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	out := map[string]any{}
	if k, ok := g.chat.E2EKeyOf(me.ID); ok {
		out["me"] = k
	}
	if p.ConversationID == "" {
		return out, nil
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	other := ""
	possible := c.Kind == chat.ConvDirect
	for _, pt := range c.Participants {
		if pt.Kind == chat.KindBot {
			possible = false
		} else if pt.ID != me.ID {
			other = pt.ID
		}
	}
	out["possible"] = possible && other != ""
	if other != "" {
		if k, ok := g.chat.E2EKeyOf(other); ok {
			out["other"] = publicPart(k)
		} else {
			out["other"] = map[string]any{"user_id": other}
		}
	}
	if ec, ok := g.chat.E2EConvOf(c.ID); ok {
		out["enabled"] = true
		out["created_by"] = ec.CreatedBy
		if env, ok := ec.Envelopes[me.ID]; ok {
			out["envelope"] = env
		}
		if env, ok := ec.Envelopes[other]; ok {
			out["other_envelope_key"] = env.KeyID
		}
	}
	return out, nil
}

func (g *Gateway) setE2EKey(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Public   string           `json:"public"`
		Wrapped  chat.WrappedKey  `json:"wrapped"`
		Recovery *chat.WrappedKey `json:"recovery"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, had := g.chat.E2EKeyOf(me.ID); had && !recentlyAuthenticated(ctx) {
		return nil, reauthError() // replacing a key is what someone with a stolen session would do
	}
	k, err := g.chat.SetE2EKey(ctx, me.ID, p.Public, p.Wrapped, p.Recovery)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return k, nil
}

// rewrapE2EKey: my key under a new passphrase and/or recovery code (the
// browser decrypted it with the old passphrase or the recovery code).
func (g *Gateway) rewrapE2EKey(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		KeyID    string           `json:"key_id"`
		Wrapped  *chat.WrappedKey `json:"wrapped"`
		Recovery *chat.WrappedKey `json:"recovery"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	k, err := g.chat.RewrapE2EKey(ctx, me.ID, p.KeyID, p.Wrapped, p.Recovery)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return k, nil
}

func (g *Gateway) enableE2E(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string                   `json:"conversation_id"`
		Envelopes      map[string]chat.Envelope `json:"envelopes"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	ec, err := g.chat.EnableE2E(ctx, c.ID, me.ID, p.Envelopes)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"enabled": true, "created_by": ec.CreatedBy}, nil
}

func (g *Gateway) shareE2EKey(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string        `json:"conversation_id"`
		UserID         string        `json:"user_id"`
		Envelope       chat.Envelope `json:"envelope"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if e := inputOrInternal(g.chat.ShareE2EKey(ctx, c.ID, me.ID, p.UserID, p.Envelope)); e != nil {
		return nil, e
	}
	return map[string]any{"shared": true}, nil
}

func (g *Gateway) sendEncrypted(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string          `json:"conversation_id"`
		Payload        chat.E2EPayload `json:"payload"`
		ReplyTo        string          `json:"reply_to"`
		Thread         string          `json:"thread"`
		Files          []string        `json:"files"` // uploaded with POST /ui/e2e-file
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	res, err := g.chat.Send(ctx, chat.SendParams{
		ConversationID: c.ID, User: chat.Participant{ID: me.ID, Name: me.Label()},
		E2E: &p.Payload, E2EFiles: p.Files, ReplyTo: p.ReplyTo, Thread: p.Thread, Async: true,
	})
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.unarchiveForMe(ctx, me, c.ID)
	return res, nil
}

// POST /ui/e2e-file?conversation_id=…: an encrypted file (the raw bytes),
// for a message in an encrypted chat. Returns its id for sendEncrypted.
func (g *Gateway) handleSealedUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if g.media == nil {
		fail(http.StatusNotFound, "Files are off on this server (it was started without -media-dir).")
		return
	}
	if g.chatUploads.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of files for one hour. Try again a bit later.")
		return
	}
	convID := r.URL.Query().Get("conversation_id")
	c, e := g.membership(r.Context(), me, convID)
	if e != nil {
		fail(http.StatusNotFound, "That conversation doesn't exist.")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, media.MaxSealed+1))
	if err != nil {
		fail(http.StatusRequestEntityTooLarge, "Files can be up to 20 MB.")
		return
	}
	id, err := g.chat.SaveSealedFile(r.Context(), c.ID, me.ID, data)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
			return
		}
		g.log.Printf("web: saving an encrypted file in %s: %v", c.ID, err)
		fail(http.StatusInternalServerError, "Couldn't save the file.")
		return
	}
	g.chatUploads.fail(me.ID) // counts files, not failures
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

// GET /ui/e2e-file/{conv}/{id}: an encrypted file, for the chat's people
// (their browser decrypts it).
func (g *Gateway) handleSealedFile(w http.ResponseWriter, r *http.Request, me *chat.User) {
	c, e := g.membership(r.Context(), me, r.PathValue("conv"))
	if e != nil {
		http.NotFound(w, r)
		return
	}
	p, err := g.chat.SealedFile(c.ID, r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, p)
}
