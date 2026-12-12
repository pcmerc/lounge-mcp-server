package web

import (
	"context"
	"encoding/json"
	"errors"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Admin → MCP servers: other MCP servers whose tools bots can use.

func init() {
	for name, fn := range map[string]method{
		"adminMCPServers":      (*Gateway).adminMCPServers,
		"adminSaveMCPServer":   (*Gateway).adminSaveMCPServer,
		"adminDeleteMCPServer": (*Gateway).adminDeleteMCPServer,
		"adminCheckMCPServer":  (*Gateway).adminCheckMCPServer,
	} {
		methods[name] = adminMethod(fn)
	}
	sensitiveMethods["adminSaveMCPServer"] = true
	sensitiveMethods["adminDeleteMCPServer"] = true
	sensitiveMethods["adminCheckMCPServer"] = true // can start a program
	methods["mcpServerChoices"] = (*Gateway).mcpServerChoices
}

func (g *Gateway) adminMCPServers(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	list := []map[string]any{}
	for _, m := range g.chat.MCPServers() {
		list = append(list, m.Redacted())
	}
	bots, _ := g.chat.Store().ListBots(ctx)
	uses := map[string][]string{}
	for _, b := range bots {
		for _, n := range b.MCPServers {
			uses[n] = append(uses[n], b.Label())
		}
	}
	return map[string]any{"servers": list, "bots": uses, "stdio": g.chat.MCPStdioAllowed()}, nil
}

func (g *Gateway) adminSaveMCPServer(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var m chat.MCPServer
	if e := decode(raw, &m); e != nil {
		return nil, e
	}
	out, err := g.chat.SaveMCPServer(ctx, m)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s saved MCP server %s (%s)", me.ID, out.Name, out.Transport)
	return out.Redacted(), nil
}

func (g *Gateway) adminDeleteMCPServer(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	err := g.chat.DeleteMCPServer(ctx, p.Name)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "There's no MCP server called %q.", p.Name)
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s deleted MCP server %s", me.ID, p.Name)
	return map[string]any{"deleted": p.Name}, nil
}

// adminCheckMCPServer connects with the settings on screen and lists the tools.
func (g *Gateway) adminCheckMCPServer(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var m chat.MCPServer
	if e := decode(raw, &m); e != nil {
		return nil, e
	}
	info, list, err := g.chat.CheckMCPServer(ctx, m)
	var ie *chat.InputError
	if errors.As(err, &ie) {
		return nil, badParams(sentence(ie.Msg))
	} else if err != nil {
		return map[string]any{"ok": false, "error": sentence(err.Error())}, nil
	}
	return map[string]any{"ok": true, "server": info, "tools": list}, nil
}

// mcpServerChoices: the servers someone may switch on for a bot in the editor.
func (g *Gateway) mcpServerChoices(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	out := []map[string]any{}
	for _, m := range g.chat.MCPServers() {
		if !m.Enabled && !me.IsAdmin {
			continue
		}
		out = append(out, map[string]any{
			"name": m.Name, "label": m.DisplayName(), "enabled": m.Enabled,
			"admins_only": m.AdminsOnly(), "allowed": me.IsAdmin || !m.AdminsOnly(),
		})
	}
	return map[string]any{"servers": out}, nil
}
