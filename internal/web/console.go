package web

// Code (chat/console.go): talking straight to a model, in chats of
// your own.

import (
	"context"
	"encoding/json"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["consoleNew"] = (*Gateway).consoleNew
	methods["consoleUpdate"] = (*Gateway).consoleUpdate
	methods["consoleDelete"] = (*Gateway).consoleDelete
	methods["consoleChats"] = (*Gateway).consoleChats
	methods["adminConsoleConfig"] = adminMethod((*Gateway).adminConsoleConfig)
	methods["adminSaveConsoleConfig"] = adminMethod((*Gateway).adminSaveConsoleConfig)
	setLimit("consoleNew", 120, time.Hour)
	setLimit("consoleUpdate", 120, time.Minute)
}

// consoleInfo goes to the page with the rest of the bootstrap.
func (g *Gateway) consoleInfo(me *chat.User) map[string]any {
	if !g.chat.CanUseConsole(me.ID, me.IsAdmin) {
		return map[string]any{"enabled": false}
	}
	_, web := g.chat.WebSearchConfig(context.Background())
	cfg := g.chat.ConsoleConfig()
	webWhy := "" // why there's no web search to offer
	switch {
	case !web:
		webWhy = "Web search isn't set up on this server (Admin → Web search)."
	case !g.chat.FeatureOn(chat.FeatureWebSearch):
		webWhy = "Web search is turned off (Admin → Settings)."
	}
	type skill struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Title       string `json:"title,omitempty"`
		Description string `json:"description"`
	}
	skills := []skill{} // mine and shared ones, as for a bot of mine
	for _, sk := range g.chat.Skills() {
		if chat.SkillUsableBy(sk, chat.Bot{Owner: me.ID}) {
			skills = append(skills, skill{sk.ID, sk.Name, sk.Title, sk.Description})
		}
	}
	return map[string]any{"enabled": true, "models": g.chat.ConsoleModels(), "default_system": orStr(cfg.System, chat.DefaultConsoleSystem),
		"workspace": g.chat.CanStartCode(me.ID, me.IsAdmin), "web": webWhy == "", "web_why": webWhy, "files": g.chat.FilesOn(), "skills": skills}
}

// consoleChat: one of my console chats.
func (g *Gateway) consoleChat(ctx context.Context, me *chat.User, id string) (chat.Conversation, chat.ConsoleChat, *mcp.Error) {
	c, e := g.membership(ctx, me, id)
	if e != nil {
		return c, chat.ConsoleChat{}, e
	}
	cc, ok := g.chat.ConsoleChatOf(c.ID)
	if !chat.IsConsole(&c) || !ok || cc.Owner != me.ID {
		return c, cc, mcp.NewError(mcp.CodeNotFound, "That console chat doesn't exist.")
	}
	return c, cc, nil
}

func (g *Gateway) consoleNew(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	if !g.chat.CanUseConsole(me.ID, me.IsAdmin) {
		return nil, forbidden("Code isn't available to you.")
	}
	var p struct {
		Backend string `json:"backend"`
		Model   string `json:"model"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	conv, cc, err := g.chat.NewConsoleChat(ctx, chat.Participant{ID: me.ID, Name: me.Label()}, p.Backend, p.Model)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"conversation": conv, "chat": cc}, nil
}

func (g *Gateway) consoleUpdate(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		chat.ConsoleUpdate
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, _, e := g.consoleChat(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	if (p.Backend != nil || p.Model != nil) && !g.chat.CanUseConsole(me.ID, me.IsAdmin) {
		return nil, forbidden("Code isn't available to you.")
	}
	cc, err := g.chat.UpdateConsoleChat(ctx, p.ConversationID, p.ConsoleUpdate)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"chat": cc}, nil
}

func (g *Gateway) consoleDelete(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.consoleChat(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if _, ok := g.chat.CodeSessionOf(c.ID); ok {
		if err := g.chat.DeleteCode(ctx, c.ID); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	return g.call(ctx, "deleteConversation", map[string]any{"conversation_id": c.ID})
}

func (g *Gateway) consoleChats(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"chats": g.chat.ConsoleChats(me.ID), "console": g.consoleInfo(me)}, nil
}

func (g *Gateway) adminConsoleConfig(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	groups, _ := g.chat.Groups(ctx)
	return map[string]any{"config": g.chat.ConsoleConfig(), "enabled": g.chat.FeatureOn(chat.FeatureConsole), "groups": groups,
		"backends": g.chat.Backends(), "default_system": chat.DefaultConsoleSystem}, nil
}

func (g *Gateway) adminSaveConsoleConfig(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Config  chat.ConsoleConfig `json:"config"`
		Enabled *bool              `json:"enabled"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	cfg, err := g.chat.SaveConsoleConfig(ctx, p.Config)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	if p.Enabled != nil {
		if _, err := g.chat.SetFeatures(ctx, map[string]bool{chat.FeatureConsole: *p.Enabled}); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	g.log.Printf("web: %s saved the Code settings (%d models, who %s)", me.ID, len(cfg.Models), cfg.Who)
	return map[string]any{"config": cfg, "enabled": g.chat.FeatureOn(chat.FeatureConsole)}, nil
}
