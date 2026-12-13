package web

// Conversation summaries (chat/summaries.go): members can read what each bot
// keeps of the earlier messages; those who may set auto-delete can clear it.

import (
	"context"
	"encoding/json"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["conversationSummaries"] = (*Gateway).conversationSummaries
	methods["clearConversationSummary"] = (*Gateway).clearConversationSummary
	methods["compactConversation"] = (*Gateway).compactConversation
}

// canClearSummary: in rooms its moderators (and admins); elsewhere the
// people in it.
func (g *Gateway) canClearSummary(me *chat.User, c *chat.Conversation) bool {
	if c.Kind == chat.ConvRoom {
		return g.canModerate(me, c)
	}
	return me.IsAdmin || c.IsMember(chat.KindUser, me.ID)
}

type summaryView struct {
	Bot       string    `json:"bot"`
	Name      string    `json:"name"`
	Text      string    `json:"text"`
	Messages  int       `json:"messages"`
	Skipped   bool      `json:"skipped,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (g *Gateway) conversationSummaries(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID) // the same people who can read its messages
	if e != nil {
		return nil, e
	}
	out := []summaryView{}
	if g.chat.FeatureOn(chat.FeatureSummaries) {
		for _, s := range g.chat.Summaries(c.ID) {
			name := s.Bot
			if b, err := g.chat.Store().GetBot(ctx, s.Bot); err == nil {
				name = b.Label()
			}
			out = append(out, summaryView{Bot: s.Bot, Name: name, Text: s.Text, Messages: s.Messages, Skipped: s.Skipped, UpdatedAt: s.UpdatedAt})
		}
	}
	return map[string]any{"summaries": out, "can_clear": g.canClearSummary(me, &c)}, nil
}

func (g *Gateway) clearConversationSummary(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !g.canClearSummary(me, &c) {
		return nil, forbidden("Only the room's moderators or an admin can clear its summaries.")
	}
	if e := inputOrInternal(g.chat.ClearSummaries(ctx, c.ID, p.Bot)); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s cleared the summaries in %s (bot %q)", me.ID, c.ID, p.Bot)
	return map[string]any{"ok": true}, nil
}

// compactConversation: /compact, for anyone in the conversation (chat/compact.go).
func (g *Gateway) compactConversation(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Bot            string `json:"bot"`
		Focus          string `json:"focus"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return nil, forbidden("Only people in the conversation can compact it.")
	}
	res, err := g.chat.Compact(ctx, c.ID, chat.Participant{Kind: chat.KindUser, ID: me.ID}, p.Bot, p.Focus)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s compacted %s (%d bots)", me.ID, c.ID, len(res.Bots))
	return res, nil
}
