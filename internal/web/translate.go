package web

// Translation (chat/translate.go) and people's language settings.

import (
	"context"
	"encoding/json"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["translateMessage"] = (*Gateway).translateMessage
	methods["translateText"] = (*Gateway).translateText
	methods["savePrefs"] = (*Gateway).savePrefs
	methods["adminTranslation"] = adminMethod((*Gateway).adminTranslation)
	methods["adminSaveTranslation"] = adminMethod((*Gateway).adminSaveTranslation)
	sensitiveMethods["adminSaveTranslation"] = true // every translated message goes to that model
	setLimit("translateMessage", 600, time.Hour)
	setLimit("translateText", 200, time.Hour)
}

func (g *Gateway) translateMessage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
		Lang           string `json:"lang"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	t, err := g.chat.TranslateMessage(ctx, me.ID, c.ID, p.MessageID, p.Lang)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return t, nil
}

func (g *Gateway) translateText(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Text string `json:"text"`
		Lang string `json:"lang"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	t, err := g.chat.TranslateText(ctx, me.ID, p.Text, p.Lang)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return t, nil
}

func (g *Gateway) savePrefs(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.UIPrefs
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	out, err := g.chat.SavePrefs(ctx, me.ID, p)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return out, nil
}

func (g *Gateway) adminTranslation(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"config": g.chat.Translator(), "on": g.chat.TranslateOn(), "cloud": g.chat.TranslatorCloud(), "feature": g.chat.FeatureOn(chat.FeatureTranslation)}, nil
}

func (g *Gateway) adminSaveTranslation(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.TranslateConfig
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SaveTranslator(ctx, p); err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s set the translation model: %s %s", me.ID, p.Backend, p.Model)
	return g.adminTranslation(ctx, me, nil)
}
