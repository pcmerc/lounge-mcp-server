package web

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"mcpserver/internal/chat"
	"mcpserver/internal/llm"
	"mcpserver/internal/mcp"
)

// Admin → Model providers: where bots' models run, with limits and usage.

func init() {
	for name, fn := range map[string]method{
		"adminProviders":      (*Gateway).adminProviders,
		"adminSaveProvider":   (*Gateway).adminSaveProvider,
		"adminDeleteProvider": (*Gateway).adminDeleteProvider,
		"adminCheckProvider":  (*Gateway).adminCheckProvider,
		"adminUsage":          (*Gateway).adminUsage,
		"adminClearUsage":     (*Gateway).adminClearUsage,
		"adminCheckModels":    (*Gateway).adminCheckModels,
		"adminFixModel":       (*Gateway).adminFixModel,
	} {
		methods[name] = adminMethod(fn)
	}
}

// adminProviders lists providers added here (without keys) and the backends
// set at startup.
func (g *Gateway) adminProviders(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	managed := []map[string]any{}
	for _, p := range g.chat.Providers() {
		managed = append(managed, p.Redacted())
	}
	var startup []chat.Backend
	for _, b := range g.chat.Backends() {
		if !b.Managed && b.Kind != "test" {
			startup = append(startup, b)
		}
	}
	bots, _ := g.chat.Store().ListBots(ctx)
	uses := map[string]int{}
	for _, b := range bots {
		uses[b.Backend]++
	}
	// Bots on a provider that's gone (the startup "ollama" when OLLAMA_HOST
	// is no longer set, say).
	exists := map[string]bool{}
	for _, b := range g.chat.Backends() {
		exists[b.Name] = true
	}
	missing := map[string]int{}
	for name, n := range uses {
		if name != "" && !exists[name] {
			missing[name] = n
		}
	}
	return map[string]any{"providers": managed, "startup": startup, "bots_per_backend": uses, "missing": missing,
		"ran_on": g.chat.RanOnNotes(), "chat_formats": llm.ChatFormats()}, nil
}

// adminCheckModels: what's wrong with an Ollama backend's models, and which
// bots use each.
func (g *Gateway) adminCheckModels(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Backend string `json:"backend"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	checks, err := g.chat.CheckModels(ctx, p.Backend)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	bots, _ := g.chat.Store().ListBots(ctx)
	users := map[string][]string{}
	for _, b := range bots {
		if b.Backend == p.Backend {
			users[b.Model] = append(users[b.Model], b.Label())
		}
	}
	return map[string]any{"models": checks, "bots": users}, nil
}

// adminFixModel makes a chat version of a model (llm.FixOllamaModel).
func (g *Gateway) adminFixModel(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Backend  string `json:"backend"`
		From     string `json:"from"`
		Name     string `json:"name"`
		Format   string `json:"format"`
		MoveBots bool   `json:"move_bots"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	moved, err := g.chat.FixModel(ctx, p.Backend, p.From, p.Name, p.Format, p.MoveBots)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s made %s (%s format) from %s on %s; bots moved: %v", me.ID, p.Name, p.Format, p.From, p.Backend, moved)
	return map[string]any{"name": p.Name, "moved": moved}, nil
}

func (g *Gateway) adminSaveProvider(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.Provider
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	out, err := g.chat.SaveProvider(ctx, p)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s saved model provider %s (%s)", me.ID, out.Name, out.Kind)
	return out.Redacted(), nil
}

func (g *Gateway) adminDeleteProvider(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	err := g.chat.DeleteProvider(ctx, p.Name)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "There's no provider called %q.", p.Name)
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s deleted model provider %s", me.ID, p.Name)
	return map[string]any{"deleted": p.Name}, nil
}

// adminCheckProvider tests the settings on screen by listing the models.
func (g *Gateway) adminCheckProvider(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.Provider
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	models, err := g.chat.CheckProvider(ctx, p)
	var ie *chat.InputError
	if errors.As(err, &ie) {
		return nil, badParams(sentence(ie.Msg))
	} else if err != nil {
		return map[string]any{"ok": false, "error": sentence(err.Error())}, nil
	}
	return map[string]any{"ok": true, "models": models, "cloud_guess": chat.LooksCloud(p.Kind, p.BaseURL)}, nil
}

func (g *Gateway) adminUsage(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	// Bots and people deleted since (or before deletions cleaned up after
	// themselves) drop out of the report.
	if gone, err := g.chat.PruneUsage(ctx); err == nil && len(gone) > 0 {
		g.log.Printf("web: removed token counts for %s (no longer exist)", strings.Join(gone, ", "))
	}
	rep, err := g.chat.Usage(ctx)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return rep, nil
}

// adminClearUsage resets token counts: a provider's (which restarts its
// daily and monthly limits), a bot's or a person's, or with no scope, all.
func (g *Gateway) adminClearUsage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Scope string `json:"scope"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Scope != "" {
		kind, id, ok := strings.Cut(p.Scope, ":")
		if !ok || id == "" || (kind != "provider" && kind != "bot" && kind != "user") {
			return nil, badParams("Say which counts to clear: provider:NAME, bot:NAME or user:NAME.")
		}
	}
	if err := g.chat.ClearUsage(ctx, p.Scope); err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	what := p.Scope
	if what == "" {
		what = "all"
	}
	g.log.Printf("web: %s cleared token counts (%s)", me.ID, what)
	return map[string]any{"cleared": what}, nil
}
