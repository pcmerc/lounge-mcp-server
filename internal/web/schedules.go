package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Scheduled bot posts in a conversation (chat/schedules.go). Anyone in the
// conversation sees them; the person who set one up, or an admin, can
// change it. A schedule runs as the person who set it up.

func init() {
	methods["listSchedules"] = (*Gateway).listSchedules
	methods["saveSchedule"] = (*Gateway).saveSchedule
	methods["deleteSchedule"] = (*Gateway).deleteSchedule
	methods["runScheduleNow"] = (*Gateway).runScheduleNow
}

// scheduleGuard: may u have b post in c? The same rules as talking to it.
func (g *Gateway) scheduleGuard(ctx context.Context, u *chat.User, b *chat.Bot, c *chat.Conversation) (bool, error) {
	admin := u.IsAdmin || g.admins[u.ID]
	if admin {
		return true, nil
	}
	if b.HasRestrictedTools() {
		return false, fmt.Errorf("%s can run commands on the server, so only admins can schedule its posts", b.Label())
	}
	if !g.canUseBot(u, b) {
		return false, fmt.Errorf("%s isn't shared with %s any more", b.Label(), u.Label())
	}
	return false, nil
}

func scheduleView(sc chat.Schedule, me *chat.User, names func(string) string) map[string]any {
	return map[string]any{
		"schedule": sc, "when": sc.Describe(), "by_name": names(sc.CreatedBy),
		"can_edit": me.IsAdmin || sc.CreatedBy == me.ID,
	}
}

func (g *Gateway) nameOf(ctx context.Context) func(string) string {
	cache := map[string]string{}
	return func(id string) string {
		if n, ok := cache[id]; ok {
			return n
		}
		n := id
		if u, err := g.chat.Store().GetUser(ctx, id); err == nil {
			n = u.Label()
		}
		cache[id] = n
		return n
	}
}

func (g *Gateway) listSchedules(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	names := g.nameOf(ctx)
	out := []map[string]any{}
	for _, sc := range g.chat.Schedules(c.ID) {
		out = append(out, scheduleView(sc, me, names))
	}
	return map[string]any{"schedules": out}, nil
}

func (g *Gateway) saveSchedule(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var sc chat.Schedule
	if e := decode(raw, &sc); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, sc.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return nil, forbidden("Join this conversation first.")
	}
	if sc.ID != "" {
		old, ok := g.chat.ScheduleByID(sc.ID)
		if !ok || old.ConversationID != c.ID {
			return nil, mcp.NewError(mcp.CodeNotFound, "That scheduled post is gone.")
		}
		if !me.IsAdmin && old.CreatedBy != me.ID {
			return nil, forbidden("Only the person who set it up, or an admin, can change it.")
		}
	}
	out, err := g.chat.SaveSchedule(ctx, sc, me.ID)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That scheduled post is gone.")
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return scheduleView(out, me, g.nameOf(ctx)), nil
}

func (g *Gateway) mySchedule(ctx context.Context, me *chat.User, raw json.RawMessage) (chat.Schedule, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return chat.Schedule{}, e
	}
	sc, ok := g.chat.ScheduleByID(p.ID)
	if !ok {
		return chat.Schedule{}, mcp.NewError(mcp.CodeNotFound, "That scheduled post is gone.")
	}
	if _, e := g.readable(ctx, me, sc.ConversationID); e != nil {
		return chat.Schedule{}, e
	}
	if !me.IsAdmin && sc.CreatedBy != me.ID {
		return chat.Schedule{}, forbidden("Only the person who set it up, or an admin, can change it.")
	}
	return sc, nil
}

func (g *Gateway) deleteSchedule(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	sc, e := g.mySchedule(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	if err := g.chat.DeleteSchedule(ctx, sc.ID); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"deleted": sc.ID}, nil
}

func (g *Gateway) runScheduleNow(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	sc, e := g.mySchedule(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	if err := g.chat.RunScheduleNow(ctx, sc.ID); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"started": sc.ID}, nil
}
