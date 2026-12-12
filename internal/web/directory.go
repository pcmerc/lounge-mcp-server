package web

import (
	"context"
	"encoding/json"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// What people see of bots and each other (audit L5). A bot's owner and admins
// see all of its settings; everyone else sees its public profile, not its
// system prompt, tools or recall settings. Who is an admin is for admins.

var publicBotFields = map[string]bool{
	"name": true, "display_name": true, "avatar": true, "picture": true, "color": true, "avatar_size": true,
	"bio": true, "persona": true, "traits": true, "voice_backend": true, "voice_speaker": true, "owner": true,
	"backend": true, "model": true, "image_backend": true, "image_mode": true, "video_backend": true, "video_mode": true,
	"vision": true, "web_search": true, "files": true, "created_at": true, "updated_at": true,
	"learning": true, "learn_direct": true, // so pages offer 👍/👎 on its replies
}

func (g *Gateway) visibleBots(ctx context.Context, me *chat.User) (any, *mcp.Error) {
	bots, err := g.chat.Store().ListBots(ctx)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	out := make([]any, 0, len(bots))
	var met map[string]bool // bots in their conversations, looked up when needed
	for i := range bots {
		b := &bots[i]
		if g.canManageBot(me, b) {
			raw, _ := json.Marshal(b)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			if n := g.chat.PendingLessons(b.Name); n > 0 {
				m["lessons_pending"] = n // lessons waiting for their review
			}
			out = append(out, m)
			continue
		}
		locked := !g.canUseBot(me, b)
		if locked {
			// Not shared with them: only bots they meet in their rooms, to show
			// who's talking there, marked so the page doesn't offer them.
			if met == nil {
				met = g.botsInMyConversations(ctx, me)
			}
			if !met[b.Name] {
				continue
			}
		}
		raw, _ := json.Marshal(b)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		for k := range m {
			if !publicBotFields[k] {
				delete(m, k)
			}
		}
		if locked {
			m["locked"] = true
		}
		out = append(out, m)
	}
	return map[string]any{"bots": out}, nil
}

func (g *Gateway) visibleUsers(ctx context.Context, me *chat.User) (any, *mcp.Error) {
	users, err := g.chat.Store().ListUsers(ctx, 1000)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	for i := range users {
		if users[i].ID != me.ID {
			users[i].Theme, users[i].Palette, users[i].Notify = "", "", nil // their own settings
			if !me.IsAdmin {
				users[i].IsAdmin = false
			}
		}
	}
	agents := []string{}
	for _, a := range g.chat.Agents() {
		agents = append(agents, a.User)
	}
	return map[string]any{"users": users, "agents": agents}, nil
}

// setMyTheme saves how the Lounge looks for you (any device you sign in on).
func (g *Gateway) setMyTheme(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Theme   string `json:"theme"`
		Palette string `json:"palette"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	u := *me
	u.Theme, u.Palette = p.Theme, p.Palette
	return g.call(ctx, "updateUser", chat.User{ID: me.ID, DisplayName: me.DisplayName, Profile: u.Profile})
}

func init() {
	methods["setMyTheme"] = (*Gateway).setMyTheme
	methods["listBots"] = func(g *Gateway, ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
		return g.visibleBots(ctx, me)
	}
	methods["listUsers"] = func(g *Gateway, ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
		return g.visibleUsers(ctx, me)
	}
}
