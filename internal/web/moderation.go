package web

// Room moderators, removing people, and auto-delete (chat/moderation.go).

import (
	"context"
	"encoding/json"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["roomSettings"] = (*Gateway).roomSettings
	methods["setModerator"] = (*Gateway).setModerator
	methods["removeMember"] = (*Gateway).removeMember
	methods["setKeepDays"] = (*Gateway).setKeepDays
}

func (g *Gateway) canModerate(me *chat.User, c *chat.Conversation) bool {
	return me.IsAdmin || g.chat.IsModerator(c, me.ID)
}

// canSetKeep: in a direct chat either person; in a room its moderators.
func (g *Gateway) canSetKeep(me *chat.User, c *chat.Conversation) bool {
	if c.Kind == chat.ConvDirect {
		return c.IsMember(chat.KindUser, me.ID)
	}
	return g.canModerate(me, c)
}

// roomSettings: who moderates, how long messages are kept, and what I may change.
func (g *Gateway) roomSettings(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	mods := g.chat.Moderators(&c)
	if mods == nil {
		mods = []string{}
	}
	return map[string]any{
		"creator": c.CreatedBy, "moderators": mods, "keep_days": g.chat.KeepDays(c.ID), "keep_choices": chat.KeepChoices,
		"can_moderate": c.Kind == chat.ConvRoom && g.canModerate(me, &c),
		"can_appoint":  c.Kind == chat.ConvRoom && (me.IsAdmin || (c.CreatedBy == me.ID && c.IsMember(chat.KindUser, me.ID))),
		"can_keep":     g.canSetKeep(me, &c),
	}, nil
}

func (g *Gateway) setModerator(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		UserID         string `json:"user_id"`
		On             bool   `json:"on"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !me.IsAdmin && c.CreatedBy != me.ID {
		return nil, forbidden("Only the room's creator or an admin chooses its moderators.")
	}
	if e := inputOrInternal(g.chat.SetModerator(ctx, c.ID, me.ID, p.UserID, p.On)); e != nil {
		return nil, e
	}
	c, _ = g.chat.Store().GetConversation(ctx, c.ID)
	return map[string]any{"moderators": g.chat.Moderators(&c)}, nil
}

// removeMember takes someone out of a room (moderators). The creator and
// admins can only be removed by an admin; leaving yourself is "leave".
func (g *Gateway) removeMember(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if c.Kind != chat.ConvRoom {
		return nil, forbidden("You can't remove someone from a direct conversation.")
	}
	if !g.canModerate(me, &c) {
		return nil, forbidden("Only the room's creator, its moderators or an admin can remove people.")
	}
	if p.UserID == me.ID {
		return nil, badParams("To leave the room yourself, use Leave room.")
	}
	if !c.IsMember(chat.KindUser, p.UserID) {
		return nil, mcp.NewError(mcp.CodeNotFound, "They're not in this room.")
	}
	if !me.IsAdmin {
		if p.UserID == c.CreatedBy {
			return nil, forbidden("The room's creator can only be removed by an admin.")
		}
		if u, err := g.chat.Store().GetUser(ctx, p.UserID); err == nil && u.IsAdmin {
			return nil, forbidden("Admins can only be removed by another admin.")
		}
		if g.chat.IsModerator(&c, p.UserID) && c.CreatedBy != me.ID {
			return nil, forbidden("Only the room's creator can remove a moderator.")
		}
	}
	err := g.chat.RemoveMember(ctx, c.ID, p.UserID, me.ID)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"removed": p.UserID}, nil
}

func (g *Gateway) setKeepDays(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Days           int    `json:"days"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !g.canSetKeep(me, &c) {
		return nil, forbidden("Only the room's creator, its moderators or an admin can set auto-delete.")
	}
	if e := inputOrInternal(g.chat.SetKeepDays(ctx, c.ID, me.ID, p.Days)); e != nil {
		return nil, e
	}
	return map[string]any{"keep_days": p.Days}, nil
}
