package web

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Download my data (chat/export.go). Asking for the link needs the password
// from the last 15 minutes; the link is signed, works for 5 minutes, and
// only for the person it was made for (who must still be an admin to fetch
// someone else's data).

const exportLinkLifetime = 5 * time.Minute

func init() {
	methods["exportLink"] = (*Gateway).exportLink
	sensitiveMethods["exportLink"] = true
}

func (g *Gateway) exportLink(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		UserID string `json:"user_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	who := me.ID
	if p.UserID != "" && p.UserID != me.ID {
		if !me.IsAdmin {
			return nil, forbidden("Only admins can download someone else's data.")
		}
		if _, err := g.chat.Store().GetUser(ctx, p.UserID); err != nil {
			return nil, mcp.NewError(mcp.CodeNotFound, "There's no such person.")
		}
		who = p.UserID
	}
	payload := who + "|" + me.ID + "|" + strconv.FormatInt(time.Now().Add(exportLinkLifetime).Unix(), 36)
	sig := g.sess.sign([]byte("lounge-export:" + payload))[:18]
	tok := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig)
	return map[string]any{"url": "/ui/export/" + tok}, nil
}

var exporting sync.Map // user id -> true while their export runs

func (g *Gateway) handleExport(w http.ResponseWriter, r *http.Request, me *chat.User) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	payloadB64, sigB64, _ := strings.Cut(r.PathValue("token"), ".")
	payload, err1 := base64.RawURLEncoding.DecodeString(payloadB64)
	sig, err2 := base64.RawURLEncoding.DecodeString(sigB64)
	if err1 != nil || err2 != nil || !hmac.Equal(sig, g.sess.sign([]byte("lounge-export:" + string(payload)))[:18]) {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(string(payload), "|")
	if len(parts) != 3 {
		http.NotFound(w, r)
		return
	}
	exp, err := strconv.ParseInt(parts[2], 36, 64)
	if err != nil || time.Now().Unix() > exp || parts[1] != me.ID {
		http.Error(w, "This download link has run out; ask for another.", http.StatusGone)
		return
	}
	who := parts[0]
	if who != me.ID && !me.IsAdmin {
		http.NotFound(w, r)
		return
	}
	if _, busy := exporting.LoadOrStore(who, true); busy {
		http.Error(w, "An export of this account is already running.", http.StatusTooManyRequests)
		return
	}
	defer exporting.Delete(who)
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="lounge-data-`+safeAttachmentPart(who)+`-`+time.Now().Format("2006-01-02")+`.zip"`)
	g.note(r, me.ID, "exportData", who, true, "")
	if err := g.chat.Export(r.Context(), who, w); err != nil {
		g.log.Printf("web: export of %s: %v", who, err) // the zip is cut short; the browser shows a failed download
	}
}

func safeAttachmentPart(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}
