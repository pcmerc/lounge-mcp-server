package web

import (
	"context"
	"encoding/json"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Admin → Model providers → Search by meaning (chat/semantic.go).

func init() {
	for name, fn := range map[string]method{
		"adminSemantic":     (*Gateway).adminSemantic,
		"adminSaveSemantic": (*Gateway).adminSaveSemantic,
		"adminTestSemantic": (*Gateway).adminTestSemantic,
	} {
		methods[name] = adminMethod(fn)
	}
	sensitiveMethods["adminSaveSemantic"] = true // it decides where text is sent
}

func (g *Gateway) adminSemantic(context.Context, *chat.User, json.RawMessage) (any, *mcp.Error) {
	c, ok := g.chat.SemanticSettings()
	return map[string]any{"configured": ok, "settings": c, "on": g.chat.SemanticOn()}, nil
}

func (g *Gateway) adminSaveSemantic(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		chat.SemanticConfig
		Clear bool `json:"clear"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, err := g.chat.SaveSemanticSettings(ctx, p.SemanticConfig, p.Clear)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	if p.Clear {
		g.log.Printf("web: %s turned off search by meaning", me.ID)
	} else {
		g.log.Printf("web: %s set search by meaning to %s on %s", me.ID, c.Model, c.Provider)
	}
	return map[string]any{"configured": !p.Clear, "settings": c, "on": g.chat.SemanticOn()}, nil
}

func (g *Gateway) adminTestSemantic(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.SemanticConfig
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	n, err := g.chat.TestSemantic(ctx, p)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return map[string]any{"dimensions": n}, nil
}
