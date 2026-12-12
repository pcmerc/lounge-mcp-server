package web

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Bot access (see chat/access.go): what each person can see and use, and
// the admin's groups.

func init() {
	for name, fn := range map[string]method{
		"adminGroups":      (*Gateway).adminGroups,
		"adminSaveGroup":   (*Gateway).adminSaveGroup,
		"adminDeleteGroup": (*Gateway).adminDeleteGroup,
	} {
		methods[name] = adminMethod(fn)
	}
	sensitiveMethods["adminSaveGroup"] = true
	sensitiveMethods["adminDeleteGroup"] = true
}

func (g *Gateway) canUseBot(me *chat.User, b *chat.Bot) bool {
	return g.chat.CanUseBot(me.ID, me.IsAdmin, b)
}

// botsInMyConversations: bots someone meets in their rooms and chats, so a
// bot they can't use still shows its name and picture there.
func (g *Gateway) botsInMyConversations(ctx context.Context, me *chat.User) map[string]bool {
	out := map[string]bool{}
	convs, err := g.chat.Store().ListConversations(ctx, chat.ConversationFilter{ParticipantKind: chat.KindUser, ParticipantID: me.ID, Limit: 1000})
	if err != nil {
		return out
	}
	for _, c := range convs {
		for _, p := range c.Participants {
			if p.Kind == chat.KindBot {
				out[p.ID] = true
			}
		}
	}
	return out
}

// withBotFilter: only bots the sender can use reply to them.
func (g *Gateway) withBotFilter(ctx context.Context, me *chat.User) context.Context {
	return chat.WithBotFilter(ctx, func(b *chat.Bot) bool { return g.canUseBot(me, b) })
}

// directBotHidden: a direct chat with a bot the person can no longer use.
func (g *Gateway) directBotHidden(ctx context.Context, me *chat.User, c *chat.Conversation) (string, bool) {
	if c.Kind != chat.ConvDirect || me.IsAdmin {
		return "", false
	}
	for _, p := range c.Participants {
		if p.Kind == chat.KindBot {
			b, err := g.chat.Store().GetBot(ctx, p.ID)
			if err == nil && !g.canUseBot(me, &b) {
				return b.Label(), true
			}
		}
	}
	return "", false
}

// checkAccessEdit: everyone can share their bot with everyone, nobody or
// named people; groups are for admins (who manage them).
func (g *Gateway) checkAccessEdit(ctx context.Context, me *chat.User, b, old *chat.Bot) *mcp.Error {
	a := b.Access
	if a == nil || !a.Restricted {
		return nil
	}
	if len(a.Users) > 1000 {
		return badParams("That's too many people.")
	}
	if !me.IsAdmin {
		var oldGroups []string
		if old != nil && old.Access != nil {
			oldGroups = old.Access.Groups
		}
		for _, grp := range a.Groups {
			if !slices.Contains(oldGroups, grp) {
				return forbidden("Only admins can share bots with groups.")
			}
		}
		for _, id := range a.Users {
			if _, err := g.chat.Store().GetUser(ctx, id); err != nil {
				return badParams("There's no one called " + id + ".")
			}
		}
	}
	return nil
}

func (g *Gateway) adminGroups(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	gs, err := g.chat.Groups(ctx)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	// Which bots each group opens, for the list.
	bots, _ := g.chat.Store().ListBots(ctx)
	out := []map[string]any{}
	for _, grp := range gs {
		var names []string
		for _, b := range bots {
			if b.IsRestricted() && slices.Contains(b.Access.Groups, grp.ID) {
				names = append(names, b.Name)
			}
		}
		out = append(out, map[string]any{"id": grp.ID, "name": grp.Name, "members": grp.Members, "bots": names})
	}
	return map[string]any{"groups": out}, nil
}

func (g *Gateway) adminSaveGroup(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var grp chat.Group
	if e := decode(raw, &grp); e != nil {
		return nil, e
	}
	out, err := g.chat.SaveGroup(ctx, grp)
	if err != nil {
		return nil, accessErr(err)
	}
	g.log.Printf("web: %s saved group %s (%d people)", me.ID, out.ID, len(out.Members))
	return out, nil
}

func (g *Gateway) adminDeleteGroup(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.DeleteGroup(ctx, p.ID); err != nil {
		return nil, accessErr(err)
	}
	g.log.Printf("web: %s deleted group %s", me.ID, p.ID)
	return map[string]any{"deleted": p.ID}, nil
}

func accessErr(err error) *mcp.Error {
	var ie *chat.InputError
	switch {
	case errors.As(err, &ie):
		return badParams(sentence(ie.Msg) + ".")
	case errors.Is(err, chat.ErrNotFound):
		return mcp.NewError(mcp.CodeNotFound, "That group doesn't exist.")
	}
	return mcp.NewError(mcp.CodeInternal, "%v", err)
}
