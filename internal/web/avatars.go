package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/media"
)

// Profile pictures: the browser uploads the raw file to POST /ui/avatar,
// gets back a name, and saves that name as "picture" with the rest of the
// profile (updateMe or saveBot). Pictures are served at /ui/avatars/{name}
// to anyone signed in.

const pruneEvery = time.Hour

type avatarState struct {
	mu        sync.Mutex
	lastPrune time.Time
}

func (g *Gateway) handleAvatarUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	if g.media == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Profile pictures are off on this server (it was started without -media-dir)."})
		return
	}
	if g.uploads.blocked(me.ID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "That's a lot of uploads. Try again in a little while."})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, media.MaxAvatarVideo))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "That file is too big: pictures can be up to 8 MB and videos up to 20 MB."})
		return
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The upload didn't arrive in one piece. Try again."})
		return
	case len(data) == 0:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That file is empty."})
		return
	}
	record, err := g.chargeUpload(r.Context(), me, int64(len(data)))
	if err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": capitalize(err.Error()) + "."})
		return
	}
	defer record()
	if err := media.CheckAvatar(data); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error()) + "."})
		return
	}
	g.uploads.fail(me.ID) // counts uploads, not failures
	name, err := g.media.SaveAvatar(data)
	if err != nil {
		g.log.Printf("web: saving avatar for %s: %v", me.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't save the picture."})
		return
	}
	go g.maybePrune()
	writeJSON(w, http.StatusOK, map[string]any{"picture": name, "video": media.IsVideo(name)})
}

func (g *Gateway) handleAvatar(w http.ResponseWriter, r *http.Request, _ *chat.User) {
	if g.media == nil {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("file")
	path, err := g.media.AvatarPath(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", media.AvatarType(name))
	h.Set("Cache-Control", "private, max-age=31536000, immutable") // names never change
	http.ServeFile(w, r, path)                                     // supports Range, which video needs
}

// checkPicture makes sure a picture named in a profile was really uploaded.
func (g *Gateway) checkPicture(p string) *mcp.Error {
	if p == "" {
		return nil
	}
	if g.media == nil {
		return mcp.NewError(mcp.CodeInvalidParams, "Profile pictures are off on this server.")
	}
	if _, err := g.media.AvatarPath(p); err != nil {
		return mcp.NewError(mcp.CodeInvalidParams, "That picture is gone. Upload it again.")
	}
	return nil
}

// dropPicture deletes a replaced picture once no profile uses it.
func (g *Gateway) dropPicture(ctx context.Context, old string) {
	if g.media == nil || old == "" {
		return
	}
	if used, err := g.picturesInUse(ctx); err == nil && !used[old] {
		_ = g.media.DeleteAvatar(old)
	}
}

func (g *Gateway) picturesInUse(ctx context.Context) (map[string]bool, error) {
	used := map[string]bool{}
	users, err := g.chat.Store().ListUsers(ctx, 100000)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		used[u.Picture] = true
	}
	bots, err := g.chat.Store().ListBots(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range bots {
		used[b.Picture] = true
	}
	return used, nil
}

// maybePrune removes uploads that never made it into a profile (a closed
// dialog, a replaced picture), at most once an hour.
func (g *Gateway) maybePrune() {
	g.avatars.mu.Lock()
	if time.Since(g.avatars.lastPrune) < pruneEvery {
		g.avatars.mu.Unlock()
		return
	}
	g.avatars.lastPrune = time.Now()
	g.avatars.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	used, err := g.picturesInUse(ctx)
	if err != nil {
		return
	}
	if n, err := g.media.PruneAvatars(24*time.Hour, func(name string) bool { return used[name] }); err == nil && n > 0 {
		g.log.Printf("web: removed %d unused profile picture(s)", n)
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
