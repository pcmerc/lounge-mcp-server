package web

import (
	"context"
	"encoding/json"
	"errors"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/websearch"
)

// Admin → Web search: the search service bots use.

func init() {
	for name, fn := range map[string]method{
		"adminWebSearch":     (*Gateway).adminWebSearch,
		"adminSaveWebSearch": (*Gateway).adminSaveWebSearch,
		"adminTestWebSearch": (*Gateway).adminTestWebSearch,
	} {
		methods[name] = adminMethod(fn)
	}
}

func (g *Gateway) adminWebSearch(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	c, ok := g.chat.WebSearchConfig(ctx)
	if !ok {
		return map[string]any{"configured": false}, nil
	}
	return map[string]any{"configured": true, "settings": c.Redacted()}, nil
}

func (g *Gateway) adminSaveWebSearch(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		websearch.Config
		Clear bool `json:"clear"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, err := g.chat.SaveWebSearchConfig(ctx, p.Config, p.Clear)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s %s web search (%s)", me.ID, map[bool]string{true: "turned off", false: "saved"}[p.Clear], c.Provider)
	if p.Clear {
		return map[string]any{"configured": false}, nil
	}
	return map[string]any{"configured": true, "settings": c.Redacted()}, nil
}

func (g *Gateway) adminTestWebSearch(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		websearch.Config
		Query string `json:"query"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Query == "" {
		p.Query = "weather today"
	}
	res, err := g.chat.TestWebSearch(ctx, p.Config, p.Query)
	var ie *chat.InputError
	if errors.As(err, &ie) {
		return nil, badParams(sentence(ie.Msg))
	} else if err != nil {
		return map[string]any{"ok": false, "error": sentence(err.Error())}, nil
	}
	return map[string]any{"ok": true, "results": res}, nil
}

func inputOrInternal(err error) *mcp.Error {
	var ie *chat.InputError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ie):
		return badParams(sentence(ie.Msg))
	}
	return mcp.NewError(mcp.CodeInternal, "%v", err)
}
