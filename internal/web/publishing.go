package web

// Published artifacts in the browser. The lasting link is /share/<id> on the
// Lounge's own address; opening it checks who may see it and then sends the
// browser to a fresh, short-lived preview link on the preview address, so
// the published page runs in the same sandbox as every other preview and
// never as the Lounge.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"

	"net/http"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["publishArtifact"] = (*Gateway).publishArtifact
	methods["listPublished"] = (*Gateway).listPublished
	methods["updatePublished"] = (*Gateway).updatePublished
	methods["unpublish"] = (*Gateway).unpublish
}

// pubView is a published link as people see it in the Lounge.
func (g *Gateway) pubView(ctx context.Context, me *chat.User, p chat.Publication) map[string]any {
	out := map[string]any{"id": p.ID, "url": "/share/" + p.ID, "title": p.Title, "project": p.Project, "path": p.Path,
		"visibility": p.Visibility, "conversation_id": p.ConversationID, "message_id": p.MessageID,
		"created_at": p.CreatedAt, "updated_at": p.UpdatedAt, "mine": p.UserID == me.ID}
	if u, err := g.chat.Store().GetUser(ctx, p.UserID); err == nil {
		out["publisher"] = orStr(u.DisplayName, u.ID)
	}
	if p.Kind == chat.PublishCode {
		out["kind"] = p.Kind
		if _, ok := g.chat.CodeSessionOf(p.ConversationID); !ok {
			out["gone"] = true
		}
		if p.Visibility == chat.VisibilityPublic && !g.chat.FeatureOn(chat.FeaturePublicLinks) {
			out["paused"] = true
		}
		return out
	}
	proj, hist, err := g.chat.ProjectAt(ctx, p.ConversationID, p.MessageID)
	if err != nil {
		out["gone"] = true
		return out
	}
	out["version"] = proj.Version
	if n := len(hist); n > 0 {
		out["latest_version"] = hist[n-1].Version
		out["latest_message_id"] = hist[n-1].MessageID
	}
	if p.Visibility == chat.VisibilityPublic && !g.chat.FeatureOn(chat.FeaturePublicLinks) {
		out["paused"] = true // public links are off: this one waits until they're back
	}
	return out
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (g *Gateway) publishArtifact(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
		Path           string `json:"path"`
		Visibility     string `json:"visibility"`
		Title          string `json:"title"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, _, e := g.projectAt(ctx, me, p.ConversationID, p.MessageID); e != nil {
		return nil, e
	}
	pub, err := g.chat.Publish(ctx, chat.PublishParams{UserID: me.ID, ConversationID: p.ConversationID, MessageID: p.MessageID,
		Path: p.Path, Visibility: p.Visibility, Title: p.Title})
	if e := g.publishErr(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s published %s/%s as %s (%s)", me.ID, p.ConversationID, pub.Project, pub.ID, pub.Visibility)
	return g.pubView(ctx, me, pub), nil
}

func (g *Gateway) publishErr(err error) *mcp.Error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, chat.ErrPublicLinksOff):
		return forbidden("An admin has turned off public links on this server; publish it for people signed in here instead.")
	case errors.Is(err, chat.ErrNotFound):
		return mcp.NewError(mcp.CodeNotFound, "That isn't published, or those files aren't there any more.")
	}
	return inputOrInternal(err)
}

// listPublished: my links (all of them for an admin who asks), optionally
// only those from one conversation.
func (g *Gateway) listPublished(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		All            bool   `json:"all"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.All && !me.IsAdmin {
		return nil, forbidden("Only admins can see everyone's published links.")
	}
	out := []map[string]any{}
	for _, pub := range g.chat.Publications() {
		if !p.All && pub.UserID != me.ID || p.ConversationID != "" && pub.ConversationID != p.ConversationID {
			continue
		}
		out = append(out, g.pubView(ctx, me, pub))
	}
	return map[string]any{"published": out, "public_links": g.chat.FeatureOn(chat.FeaturePublicLinks)}, nil
}

// ownPublication: the publisher or an admin may change or remove a link.
func (g *Gateway) ownPublication(me *chat.User, id string) (chat.Publication, *mcp.Error) {
	pub, ok := g.chat.Publication(id)
	if !ok || pub.UserID != me.ID && !me.IsAdmin {
		return pub, mcp.NewError(mcp.CodeNotFound, "That link isn't published (any more).")
	}
	return pub, nil
}

func (g *Gateway) updatePublished(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID         string `json:"id"`
		MessageID  string `json:"message_id"`
		Latest     bool   `json:"latest"` // show the newest version
		Visibility string `json:"visibility"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	pub, e := g.ownPublication(me, p.ID)
	if e != nil {
		return nil, e
	}
	if p.Latest {
		v, ok := g.chat.LatestVersion(ctx, pub)
		if !ok {
			return nil, mcp.NewError(mcp.CodeNotFound, "Those files aren't there any more.")
		}
		p.MessageID = v.MessageID
	}
	if p.MessageID != "" && pub.UserID == me.ID { // the version must be one they can still read
		if _, _, e := g.projectAt(ctx, me, pub.ConversationID, p.MessageID); e != nil {
			return nil, e
		}
	}
	pub, err := g.chat.UpdatePublication(ctx, p.ID, p.MessageID, p.Visibility)
	if e := g.publishErr(err); e != nil {
		return nil, e
	}
	return g.pubView(ctx, me, pub), nil
}

func (g *Gateway) unpublish(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	pub, e := g.ownPublication(me, p.ID)
	if e != nil {
		return nil, e
	}
	if e := g.publishErr(g.chat.Unpublish(ctx, p.ID)); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s took down published link %s (%s, by %s)", me.ID, pub.ID, pub.Project, pub.UserID)
	return map[string]any{"unpublished": p.ID}, nil
}

// handleShare opens a published link: /share/<id>.
func (g *Gateway) handleShare(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	id := r.PathValue("id")
	gone := func(msg string) {
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Not available</title>
<style>body{font:16px/1.6 system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 20px;color:#223}</style><h1>Not available</h1><p>%s</p>`, html.EscapeString(msg))
	}
	pub, ok := g.chat.Publication(id)
	if !ok || (pub.Kind != chat.PublishCode && !g.chat.FilesOn()) {
		gone("This link doesn't exist, or it was taken down.")
		return
	}
	ctx := r.Context()
	if pub.Visibility == chat.VisibilityPublic && !g.chat.FeatureOn(chat.FeaturePublicLinks) {
		gone("Public links are turned off on this server for now.")
		return
	}
	if pub.Visibility != chat.VisibilityPublic {
		u, _, err := g.sessionOf(r)
		if err != nil || g.needsVerify(u) { // sign in first, then come back here
			http.Redirect(w, r, "/#share="+id, http.StatusFound)
			return
		}
	}
	// It shows what its publisher can (still) see.
	publisher, err := g.chat.Store().GetUser(ctx, pub.UserID)
	if err != nil {
		gone("This link doesn't work any more: whoever published it no longer has an account here.")
		return
	}
	msgMark := pub.MessageID
	if pub.Kind == chat.PublishCode {
		if _, ok := g.chat.CodeSessionOf(pub.ConversationID); !ok || !g.chat.CodeOn() {
			gone("This link doesn't work any more: its code session was deleted.")
			return
		}
		if _, e := g.membership(ctx, g.decorate(&publisher), pub.ConversationID); e != nil {
			gone("This link doesn't work any more: whoever published it left the conversation.")
			return
		}
		msgMark = "code:" + pub.ID
	} else if _, _, e := g.projectAt(ctx, g.decorate(&publisher), pub.ConversationID, pub.MessageID); e != nil {
		gone("This link doesn't work any more: what it showed has been deleted.")
		return
	}
	tok := g.previewToken(pub.ConversationID, msgMark, publisher.ID, time.Now().Add(previewLifetime))
	var target string
	switch {
	case g.preview.URL != "":
		target = strings.TrimRight(g.preview.URL, "/") + "/p/" + tok + "/"
	case g.preview.Port != 0:
		target = g.previewOrigin(r) + "/p/" + tok + "/"
	default:
		target = "/ui/preview/" + tok + "/"
	}
	if pub.Kind == chat.PublishCode {
		target += "_lounge/session"
	} else if pub.Path != "" {
		if artifactKind(pub.Path) == kindPage {
			target += escapePath(pub.Path)
		} else {
			target += "_lounge/view/" + escapePath(pub.Path)
		}
	}
	http.Redirect(w, r, target, http.StatusFound)
}
