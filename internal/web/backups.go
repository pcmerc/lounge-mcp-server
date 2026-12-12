package web

// Admin → Backups: the backups in -backup-dir, making one now, downloading
// and deleting them. Restoring is done from the command line (-restore),
// with the server stopped, since it replaces everything.
//
// A download is a backup of every account and conversation, so getting one
// needs the password from the last 15 minutes (like other sensitive
// changes): the admin asks for a link, which works for 2 minutes, for them
// only.

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/backup"
	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["listBackups"] = adminMethod((*Gateway).listBackups)
	methods["makeBackup"] = adminMethod((*Gateway).makeBackup)
	methods["deleteBackup"] = adminMethod((*Gateway).deleteBackup)
	methods["backupDownloadLink"] = adminMethod((*Gateway).backupDownloadLink)
	sensitiveMethods["deleteBackup"] = true
	sensitiveMethods["backupDownloadLink"] = true
}

func (g *Gateway) backupsOff() *mcp.Error {
	if g.backups == nil {
		return mcp.NewError(mcp.CodeInvalidRequest, "Backups aren't set up on this server.")
	}
	return nil
}

func (g *Gateway) listBackups(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if e := g.backupsOff(); e != nil {
		return nil, e
	}
	list, err := g.backups.List()
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "Couldn't read the backup folder: %v", err)
	}
	running, lastAt, lastErr := g.backups.Status()
	out := map[string]any{"backups": orEmpty(list), "dir": g.backups.Dir, "every": g.backups.Every.String(), "keep": g.backups.Keep,
		"running": running, "store": g.storeKind}
	if g.backups.Every <= 0 {
		out["every"] = ""
	}
	if lastErr != nil {
		out["last_error"] = lastErr.Error()
		out["last_error_at"] = lastAt
	}
	return out, nil
}

func orEmpty[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func (g *Gateway) makeBackup(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if e := g.backupsOff(); e != nil {
		return nil, e
	}
	// It may take a while (media): it carries on if the page is closed.
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Hour)
	defer cancel()
	info, err := g.backups.Now(bctx)
	if errors.Is(err, backup.ErrBusy) {
		return nil, mcp.NewError(mcp.CodeInvalidRequest, "%s", "A backup is being made right now; wait for it to finish.")
	}
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "The backup failed: %v", err)
	}
	g.log.Printf("web: %s made a backup (%s)", me.ID, info.Name)
	return info, nil
}

func (g *Gateway) deleteBackup(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	if e := g.backupsOff(); e != nil {
		return nil, e
	}
	var p struct {
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.backups.Delete(p.Name); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That backup isn't there.")
	}
	g.log.Printf("web: %s deleted backup %s", me.ID, p.Name)
	return map[string]any{"deleted": p.Name}, nil
}

const backupLinkLifetime = 2 * time.Minute

func (g *Gateway) backupDownloadLink(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	if e := g.backupsOff(); e != nil {
		return nil, e
	}
	var p struct {
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, err := g.backups.Path(p.Name); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That backup isn't there.")
	}
	payload := p.Name + "|" + me.ID + "|" + strconv.FormatInt(time.Now().Add(backupLinkLifetime).Unix(), 36)
	sig := g.sess.sign([]byte("lounge-backup:" + payload))[:18]
	tok := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig)
	return map[string]any{"url": "/ui/backup/" + tok}, nil
}

// handleBackupDownload serves a backup: GET /ui/backup/<token>, for the
// admin the link was made for, still signed in and still an admin.
func (g *Gateway) handleBackupDownload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if g.backups == nil || !me.IsAdmin {
		http.NotFound(w, r)
		return
	}
	payloadB64, sigB64, _ := strings.Cut(r.PathValue("token"), ".")
	payload, err1 := base64.RawURLEncoding.DecodeString(payloadB64)
	sig, err2 := base64.RawURLEncoding.DecodeString(sigB64)
	if err1 != nil || err2 != nil || !hmac.Equal(sig, g.sess.sign([]byte("lounge-backup:" + string(payload)))[:18]) {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(string(payload), "|")
	exp, err := strconv.ParseInt(parts[len(parts)-1], 36, 64)
	if len(parts) != 3 || err != nil || time.Now().Unix() > exp || parts[1] != me.ID {
		http.Error(w, "This download link has run out; ask for another.", http.StatusGone)
		return
	}
	path, err := g.backups.Path(parts[0])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	g.log.Printf("web: %s downloaded backup %s", me.ID, parts[0])
	h.Set("Content-Type", "application/gzip")
	h.Set("Content-Disposition", `attachment; filename="`+parts[0]+`"`)
	http.ServeContent(w, r, parts[0], st.ModTime(), f)
}
