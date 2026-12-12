package web

// Trying again (chat/redo.go): another answer, editing your message, and
// continuing a reply that was cut short.

import (
	"context"
	"encoding/json"
	"errors"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["regenerate"] = (*Gateway).regenerate
	methods["continueReply"] = (*Gateway).continueReply
	methods["editMessage"] = (*Gateway).editMessage
	methods["react"] = (*Gateway).react
}

type redoParams struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	Content        string `json:"content"`
	Reask          bool   `json:"reask"`
}

// redoTarget: the conversation (they're in it) and the message.
func (g *Gateway) redoTarget(ctx context.Context, me *chat.User, raw json.RawMessage) (redoParams, chat.Conversation, chat.Message, *mcp.Error) {
	var p redoParams
	if e := decode(raw, &p); e != nil {
		return p, chat.Conversation{}, chat.Message{}, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return p, c, chat.Message{}, e
	}
	m, err := g.chat.Store().GetMessage(ctx, c.ID, p.MessageID)
	if errors.Is(err, chat.ErrNotFound) {
		return p, c, m, mcp.NewError(mcp.CodeNotFound, "That message is gone.")
	} else if err != nil {
		return p, c, m, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return p, c, m, nil
}

// regenerate: whoever may delete a reply may ask for another.
func (g *Gateway) regenerate(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	_, c, m, e := g.redoTarget(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	if !g.canDelete(ctx, me, &c, &m) {
		return nil, forbidden("You can ask for another answer from bots you made or talk to directly.")
	}
	b, err := g.chat.Regenerate(ctx, c.ID, m.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"bot": b.Name}, nil
}

func (g *Gateway) continueReply(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	_, c, m, e := g.redoTarget(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	b, err := g.chat.ContinueReply(ctx, c.ID, m.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"bot": b.Name}, nil
}

func (g *Gateway) editMessage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	p, c, m, e := g.redoTarget(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	updated, bots, err := g.chat.EditMessage(ctx, c.ID, m.ID, me.ID, p.Content, p.Reask)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	names := []string{}
	for _, b := range bots {
		names = append(names, b.Name)
	}
	return map[string]any{"message": updated, "asked": names}, nil
}

// react puts an emoji on a message, or takes it off: anyone in the
// conversation may.
func (g *Gateway) react(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
		Emoji          string `json:"emoji"`
		On             bool   `json:"on"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	list, err := g.chat.React(ctx, c.ID, p.MessageID, me.ID, p.Emoji, p.On)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That message is gone.")
	}
	if err != nil {
		return nil, inputOrInternal(err)
	}
	if list == nil {
		list = []chat.Reaction{}
	}
	return map[string]any{"reactions": list}, nil
}
