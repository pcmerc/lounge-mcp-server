package web

import (
	"context"
	"encoding/json"
	"errors"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Learning (chat/learning.go): ratings from people who can use a bot, and
// lesson review for its owner and admins.

func init() {
	methods["rateReply"] = (*Gateway).rateReply
	methods["botLessons"] = (*Gateway).botLessons
	methods["saveLesson"] = (*Gateway).saveLesson
	methods["deleteLesson"] = (*Gateway).deleteLesson
	methods["learnNow"] = (*Gateway).learnNow
}

func (g *Gateway) rateReply(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.RateParams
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
	if g.ratings.blocked(me.ID) {
		return nil, badParams("That's a lot of ratings for one hour; try again later.")
	}
	g.ratings.fail(me.ID)
	p.ConversationID, p.UserID = c.ID, me.ID
	if err := g.chat.RateReply(ctx, p); err != nil {
		return nil, learnErr(err)
	}
	return map[string]any{"rated": p.Rating}, nil
}

// managedBot loads a bot the caller may manage.
func (g *Gateway) managedBot(ctx context.Context, me *chat.User, name string) (*chat.Bot, *mcp.Error) {
	b, err := g.chat.Store().GetBot(ctx, name)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That bot doesn't exist.")
	}
	if !g.canManageBot(me, &b) {
		return nil, forbidden("Only this bot's creator or an admin can see and change what it learned.")
	}
	return &b, nil
}

func (g *Gateway) botLessons(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, e := g.managedBot(ctx, me, p.Bot)
	if e != nil {
		return nil, e
	}
	l, err := g.chat.LessonsFor(ctx, b.Name)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return map[string]any{"bot": b.Name, "learning": b.Learning, "learn_direct": b.LearnDirect, "lessons": l.Lessons, "up": l.Up, "down": l.Down}, nil
}

func (g *Gateway) saveLesson(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
		chat.Lesson
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, e := g.managedBot(ctx, me, p.Bot)
	if e != nil {
		return nil, e
	}
	out, err := g.chat.SaveLesson(ctx, b.Name, p.Lesson)
	if err != nil {
		return nil, learnErr(err)
	}
	return out, nil
}

func (g *Gateway) deleteLesson(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
		ID  string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, e := g.managedBot(ctx, me, p.Bot)
	if e != nil {
		return nil, e
	}
	if err := g.chat.DeleteLesson(ctx, b.Name, p.ID); err != nil {
		return nil, learnErr(err)
	}
	return map[string]any{"deleted": p.ID}, nil
}

func (g *Gateway) learnNow(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, e := g.managedBot(ctx, me, p.Bot)
	if e != nil {
		return nil, e
	}
	if g.learns.blocked(me.ID) {
		return nil, badParams("That's a lot of learning for one hour; try again later.")
	}
	g.learns.fail(me.ID)
	n, err := g.chat.LearnNow(ctx, b.Name)
	if err != nil {
		return nil, learnErr(err)
	}
	return map[string]any{"suggested": n}, nil
}

func learnErr(err error) *mcp.Error {
	var ie *chat.InputError
	switch {
	case errors.As(err, &ie):
		return badParams(sentence(ie.Msg) + ".")
	case errors.Is(err, chat.ErrNotFound):
		return mcp.NewError(mcp.CodeNotFound, "That's gone already.")
	}
	return mcp.NewError(mcp.CodeInternal, "%v", err)
}
