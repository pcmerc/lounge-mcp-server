package web

// Muting conversations, read receipts, who's online and threads.

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// onlineFor: a page of theirs checked in this recently (open pages refresh
// the sidebar every few seconds while they're on screen).
const onlineFor = 45 * time.Second

func init() {
	methods["setMute"] = (*Gateway).setMute
	methods["markRead"] = (*Gateway).markRead
	methods["getReads"] = (*Gateway).getReads
	methods["setPrivacy"] = (*Gateway).setPrivacy
	methods["getThread"] = (*Gateway).getThread
	methods["myActivity"] = (*Gateway).myActivity
	methods["markActivitySeen"] = (*Gateway).markActivitySeen
}

// myActivity: my mentions, replies in my threads and reactions to my
// messages, in conversations I'm still in.
func (g *Gateway) myActivity(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	list, unread := g.chat.Activities(me.ID)
	in := map[string]bool{}
	out := []chat.Activity{}
	for _, a := range list {
		if a.Kind == chat.ActAgent && a.ConversationID == "" { // about an agent they manage (agents.go)
			out = append(out, a)
			continue
		}
		ok, seen := in[a.ConversationID]
		if !seen {
			c, e := g.membership(ctx, me, a.ConversationID)
			ok = e == nil && c.ID != ""
			in[a.ConversationID] = ok
		}
		if ok {
			out = append(out, a)
		}
	}
	return map[string]any{"items": out, "unread": unread}, nil
}

func (g *Gateway) markActivitySeen(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if e := inputOrInternal(g.chat.MarkActivitySeen(ctx, me.ID)); e != nil {
		return nil, e
	}
	return map[string]any{"unread": 0}, nil
}

// setMute: minutes > 0 mutes for that long, 0 until unmuted; on=false unmutes.
func (g *Gateway) setMute(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		On             bool   `json:"on"`
		Minutes        int    `json:"minutes"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if e := inputOrInternal(g.chat.SetMute(ctx, me.ID, c.ID, p.On, time.Duration(p.Minutes)*time.Minute)); e != nil {
		return nil, e
	}
	return map[string]any{"muted": g.chat.Mutes(me.ID)}, nil
}

// online lists who, of the people in my conversations, is here now, unless
// they (or I) keep that private.
func (g *Gateway) online(me *chat.User, convs []chat.Conversation) []string {
	out := []string{}
	if g.chat.Private(me.ID) {
		return out
	}
	seen := map[string]bool{me.ID: true}
	for _, c := range convs {
		for _, p := range c.Participants {
			if p.Kind != chat.KindUser || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			if g.notify.seenWithin(p.ID, onlineFor) && !g.chat.Private(p.ID) {
				out = append(out, p.ID)
			}
		}
	}
	return out
}

// markRead: I've seen this conversation up to seq (members only; a look
// into a public room isn't a read receipt).
func (g *Gateway) markRead(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Seq            int64  `json:"seq"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return map[string]any{"ok": false}, nil
	}
	if e := inputOrInternal(g.chat.MarkRead(ctx, c.ID, me.ID, p.Seq)); e != nil {
		return nil, e
	}
	return map[string]any{"ok": true}, nil
}

// getReads: how far each member has read, and who's here; nothing for
// someone who keeps their own private.
func (g *Gateway) getReads(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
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
	reads := map[string]chat.ReadMark{}
	if !g.chat.Private(me.ID) {
		for u, r := range g.chat.Reads(c.ID) {
			if u != me.ID && c.IsMember(chat.KindUser, u) {
				reads[u] = r
			}
		}
	}
	return map[string]any{"reads": reads, "online": g.online(me, []chat.Conversation{c}), "private": g.chat.Private(me.ID)}, nil
}

func (g *Gateway) setPrivacy(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Private bool `json:"private"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := inputOrInternal(g.chat.SetPrivate(ctx, me.ID, p.Private)); e != nil {
		return nil, e
	}
	return map[string]any{"private": p.Private}, nil
}

// getThread: a thread's root and replies.
func (g *Gateway) getThread(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	root, replies, err := g.chat.Thread(ctx, c.ID, p.MessageID)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That thread is gone.")
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	if replies == nil {
		replies = []chat.Message{}
	}
	return map[string]any{"root": root, "messages": replies}, nil
}
