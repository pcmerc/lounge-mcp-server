package web

// Double-checking a bot's reply against the web (chat/factcheck.go).

import (
	"context"
	"encoding/json"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["checkFacts"] = (*Gateway).checkFacts
}

func (g *Gateway) checkFacts(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	m, err := g.chat.Store().GetMessage(ctx, c.ID, p.MessageID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That message is gone.")
	}
	if m.AuthorKind == chat.KindBot {
		if e := g.usableBot(ctx, me, m.AuthorID); e != nil {
			return nil, e
		}
	}
	if err := g.chat.CheckFacts(ctx, c.ID, m.ID, me.ID); err != nil {
		return nil, learnErr(err)
	}
	return map[string]any{"started": true}, nil
}
