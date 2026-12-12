package web

// Feeds, watched pages (chat/watchers.go) and keyword alerts (chat/alerts.go).

import (
	"context"
	"encoding/json"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["watches"] = (*Gateway).watches
	methods["saveWatch"] = (*Gateway).saveWatch
	methods["deleteWatch"] = (*Gateway).deleteWatch
	methods["checkWatchNow"] = (*Gateway).checkWatchNow
	methods["myAlerts"] = (*Gateway).myAlerts
	methods["saveAlerts"] = (*Gateway).saveAlerts
	setLimit("saveWatch", 60, time.Hour)
	setLimit("checkWatchNow", 30, time.Hour)
	setLimit("saveAlerts", 60, time.Hour)
}

func (g *Gateway) watches(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	out := []chat.Watch{}
	for _, w := range g.chat.Watches(c.ID) {
		out = append(out, w.Brief())
	}
	return map[string]any{"watches": out, "can_edit": g.canEditWatches(me, &c), "on": g.chat.FeatureOn(chat.FeatureFeeds), "every": chat.WatchEvery}, nil
}

func (g *Gateway) canEditWatches(me *chat.User, c *chat.Conversation) bool {
	return c.Kind == chat.ConvRoom && (me.IsAdmin || g.chat.IsModerator(c, me.ID))
}

// watchRoom: the room, if I may change its feeds.
func (g *Gateway) watchRoom(ctx context.Context, me *chat.User, convID string) (chat.Conversation, *mcp.Error) {
	c, e := g.readable(ctx, me, convID)
	if e != nil {
		return c, e
	}
	if !g.canEditWatches(me, &c) {
		return c, forbidden("Only the room's moderators or an admin can change its feeds.")
	}
	return c, nil
}

func (g *Gateway) saveWatch(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Watch chat.Watch `json:"watch"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if !g.chat.FeatureOn(chat.FeatureFeeds) {
		return nil, forbidden("Feeds and watchers are switched off on this server.")
	}
	if p.Watch.ID != "" {
		old, err := g.chat.WatchByID(p.Watch.ID)
		if err != nil {
			return nil, mcp.NewError(mcp.CodeNotFound, "That feed doesn't exist.")
		}
		p.Watch.ConvID = old.ConvID
	}
	if _, e := g.watchRoom(ctx, me, p.Watch.ConvID); e != nil {
		return nil, e
	}
	if e := g.usableBot(ctx, me, p.Watch.Bot); e != nil { // (bots that run commands: admins only)
		return nil, e
	}
	w, err := g.chat.SaveWatch(ctx, p.Watch, me.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"watch": w.Brief()}, nil
}

func (g *Gateway) watchFor(ctx context.Context, me *chat.User, id string) (chat.Watch, *mcp.Error) {
	w, err := g.chat.WatchByID(id)
	if err != nil {
		return w, mcp.NewError(mcp.CodeNotFound, "That feed doesn't exist.")
	}
	if _, e := g.watchRoom(ctx, me, w.ConvID); e != nil {
		return w, e
	}
	return w, nil
}

func (g *Gateway) deleteWatch(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.watchFor(ctx, me, p.ID); e != nil {
		return nil, e
	}
	if err := g.chat.DeleteWatch(ctx, p.ID); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"ok": true}, nil
}

func (g *Gateway) checkWatchNow(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.watchFor(ctx, me, p.ID); e != nil {
		return nil, e
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	err := g.chat.CheckWatch(cctx, p.ID)
	w, _ := g.chat.WatchByID(p.ID)
	res := map[string]any{"watch": w.Brief()}
	if err != nil {
		res["error"] = sentence(err.Error())
	}
	return res, nil
}

func (g *Gateway) myAlerts(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"words": g.chat.Alerts(me.ID)}, nil
}

func (g *Gateway) saveAlerts(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Words []string `json:"words"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	words, err := g.chat.SaveAlerts(ctx, me.ID, p.Words)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"words": words}, nil
}
