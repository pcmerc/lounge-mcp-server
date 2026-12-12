package web

import (
	"context"
	"encoding/json"
	"errors"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["listPins"] = (*Gateway).listPins
	methods["pinMessage"] = (*Gateway).pinMessage
	methods["listSaved"] = (*Gateway).listSaved
	methods["saveMessage"] = (*Gateway).saveMessage
}

type pinParams struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	On             bool   `json:"on"`
}

func nonNilPins(l []chat.Pin) []chat.Pin {
	if l == nil {
		return []chat.Pin{}
	}
	return l
}

func (g *Gateway) listPins(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p pinParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	return map[string]any{"pins": nonNilPins(g.chat.Pins(c.ID))}, nil
}

// pinMessage: anyone in the conversation can pin or unpin.
func (g *Gateway) pinMessage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p pinParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	list, err := g.chat.SetPinned(ctx, c.ID, p.MessageID, me.ID, p.On)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That message is gone.")
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"pins": nonNilPins(list)}, nil
}

// listSaved: my saved messages, in conversations I can still read.
func (g *Gateway) listSaved(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	ok := map[string]*chat.Conversation{}
	out := []map[string]any{}
	for _, p := range g.chat.Saved(me.ID) {
		c, seen := ok[p.ConversationID]
		if !seen {
			if conv, e := g.readable(ctx, me, p.ConversationID); e == nil {
				c = &conv
			}
			ok[p.ConversationID] = c
		}
		if c == nil {
			continue
		}
		out = append(out, map[string]any{"pin": p, "conversation": c.Title, "kind": c.Kind})
	}
	return map[string]any{"saved": out}, nil
}

func (g *Gateway) saveMessage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p pinParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	_, err := g.chat.SetSaved(ctx, me.ID, c.ID, p.MessageID, p.On)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That message is gone.")
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"saved": p.On}, nil
}
