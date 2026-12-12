package web

import (
	"context"
	"encoding/json"
	"errors"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["createPoll"] = (*Gateway).createPoll
	methods["votePoll"] = (*Gateway).votePoll
	methods["closePoll"] = (*Gateway).closePoll
}

func (g *Gateway) createPoll(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string   `json:"conversation_id"`
		Question       string   `json:"question"`
		Options        []string `json:"options"`
		Multi          bool     `json:"multi"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return nil, forbidden("Join this conversation first.")
	}
	if g.chat.EncryptedConversation(c.ID) {
		return nil, badParams("Polls aren't available in encrypted chats (the server would see the question).")
	}
	m, err := g.chat.CreatePoll(ctx, c.ID, chat.Participant{Kind: chat.KindUser, ID: me.ID}, p.Question, p.Options, p.Multi)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"message": m}, nil
}

type pollParams struct {
	ConversationID string   `json:"conversation_id"`
	MessageID      string   `json:"message_id"`
	Options        []string `json:"options"`
	Closed         bool     `json:"closed"`
}

func (g *Gateway) votePoll(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p pollParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	poll, err := g.chat.Vote(ctx, c.ID, p.MessageID, me.ID, p.Options)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That poll is gone.")
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"poll": poll}, nil
}

// closePoll: the person who started it, the room's creator, or an admin.
func (g *Gateway) closePoll(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p pollParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	m, err := g.chat.Store().GetMessage(ctx, c.ID, p.MessageID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That poll is gone.")
	}
	mine := m.AuthorKind == chat.KindUser && m.AuthorID == me.ID
	if !mine && !me.IsAdmin && !g.chat.IsModerator(&c, me.ID) {
		return nil, forbidden("Only the person who started the poll, the room's creator or moderators, or an admin can close it.")
	}
	poll, err := g.chat.ClosePoll(ctx, c.ID, p.MessageID, p.Closed)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"poll": poll}, nil
}
