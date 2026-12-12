package web

// Document readers (chat/docreaders.go): admins list the servers and vision
// models that read scans and other formats.

import (
	"context"
	"encoding/json"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/docreader"
	"mcpserver/internal/mcp"
)

func init() {
	methods["adminDocReaders"] = adminMethod((*Gateway).adminDocReaders)
	methods["adminSaveDocReaders"] = adminMethod((*Gateway).adminSaveDocReaders)
	methods["adminProbeDocReader"] = adminMethod((*Gateway).adminProbeDocReader)
	sensitiveMethods["adminSaveDocReaders"] = true // documents go to these readers; one may hold an API key
	setLimit("adminProbeDocReader", 120, time.Hour)
}

func (g *Gateway) adminDocReaders(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{
		"readers":    g.chat.DocReaders(),
		"can_render": docreader.CanRender(),
		"cloud_ok":   g.chat.FeatureOn(chat.FeatureDocReaderCloud),
	}, nil
}

func (g *Gateway) adminSaveDocReaders(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Readers []chat.DocReader `json:"readers"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SaveDocReaders(ctx, p.Readers); err != nil {
		return nil, inputOrInternal(err)
	}
	names := make([]string, 0, len(p.Readers))
	for _, r := range p.Readers {
		names = append(names, r.Name+"("+r.Kind+")")
	}
	g.log.Printf("web: %s saved document readers: %v", me.ID, names)
	return map[string]any{"readers": g.chat.DocReaders()}, nil
}

func (g *Gateway) adminProbeDocReader(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.DocReader
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	msg, err := g.chat.ProbeDocReader(ctx, p)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "message": msg}, nil
}
