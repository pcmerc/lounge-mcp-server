package web

// Plugins from repositories (chat/plugins.go): looking at a repository,
// installing from it, updates, uninstalling, bot templates, and the admin
// settings.

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/plugins"
)

func init() {
	methods["pluginBrowse"] = (*Gateway).pluginBrowse
	methods["pluginInstall"] = (*Gateway).pluginInstall
	methods["pluginInstalls"] = (*Gateway).pluginInstalls
	methods["pluginCheckUpdate"] = (*Gateway).pluginCheckUpdate
	methods["pluginUpdate"] = (*Gateway).pluginUpdate
	methods["pluginUninstall"] = (*Gateway).pluginUninstall
	methods["botTemplates"] = (*Gateway).botTemplates
	methods["adminPluginConfig"] = adminMethod((*Gateway).adminPluginConfig)
	methods["adminSavePluginConfig"] = adminMethod((*Gateway).adminSavePluginConfig)
	methods["skill"] = (*Gateway).skill
	// Each look fetches a repository from the internet.
	setLimit("pluginBrowse", 20, 10*time.Minute)
	setLimit("pluginCheckUpdate", 30, 10*time.Minute)
	setLimit("pluginInstall", 30, 10*time.Minute)
}

func pluginErr(err error) *mcp.Error {
	if errors.Is(err, chat.ErrNotFound) {
		return mcp.NewError(mcp.CodeNotFound, "That plugin isn't installed.")
	}
	return inputOrInternal(err)
}

// The catalog as the page shows it: names, descriptions and counts, never
// file contents.
type skillRow struct {
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Files       int      `json:"files"`
	Scripts     []string `json:"scripts,omitempty"`
	Skipped     int      `json:"skipped,omitempty"`
}

type docRow struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Tools       string `json:"tools,omitempty"`
}

type mcpRow struct {
	plugins.MCPServer
	CanAdd bool   `json:"can_add"`
	Why    string `json:"why,omitempty"`
}

type pluginRow struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Version     string     `json:"version,omitempty"`
	Category    string     `json:"category,omitempty"`
	Path        string     `json:"path"`
	External    string     `json:"external,omitempty"`
	Hooks       bool       `json:"hooks,omitempty"`
	Skills      []skillRow `json:"skills"`
	Commands    []docRow   `json:"commands"`
	Agents      []docRow   `json:"agents"`
	MCP         []mcpRow   `json:"mcp"`
}

func clip(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func (g *Gateway) browseView(b *chat.Browse, admin bool) map[string]any {
	rows := []pluginRow{}
	for _, p := range b.Catalog.Plugins {
		r := pluginRow{Name: p.Name, Description: clip(p.Description, 400), Version: p.Version, Category: p.Category, Path: p.Path, External: p.External,
			Hooks: p.Hooks, Skills: []skillRow{}, Commands: []docRow{}, Agents: []docRow{}, MCP: []mcpRow{}}
		for _, sd := range p.Skills {
			fm, _ := plugins.Front(sd.Files["SKILL.md"])
			r.Skills = append(r.Skills, skillRow{Path: sd.Path, Name: firstOf(fm["name"], path.Base(sd.Path)), Description: clip(fm["description"], 300),
				Files: len(sd.Files), Scripts: sd.Scripts, Skipped: len(sd.Skipped)})
		}
		for _, list := range []struct {
			docs []plugins.Doc
			out  *[]docRow
		}{{p.Commands, &r.Commands}, {p.Agents, &r.Agents}} {
			for _, d := range list.docs {
				fm, _ := plugins.Front(d.Text)
				*list.out = append(*list.out, docRow{Path: d.Path, Name: firstOf(fm["name"], trimExt(path.Base(d.Path))), Description: clip(fm["description"], 300), Tools: fm["tools"]})
			}
		}
		for _, m := range p.MCP {
			row := mcpRow{MCPServer: m, CanAdd: admin}
			switch {
			case !admin:
				row.Why = "only admins add MCP servers"
			case m.Transport == "stdio" && !g.chat.MCPStdioAllowed():
				row.CanAdd, row.Why = false, "a program to start: this server doesn't allow those (-mcp-stdio)"
			}
			r.MCP = append(r.MCP, row)
		}
		rows = append(rows, r)
	}
	return map[string]any{"browse": b.ID, "source": b.Source, "label": b.Source.Label(), "commit": b.Commit,
		"name": b.Catalog.Name, "description": clip(b.Catalog.Description, 600), "notes": b.Catalog.Notes, "plugins": rows}
}

func trimExt(n string) string { return n[:len(n)-len(path.Ext(n))] }

func (g *Gateway) pluginBrowse(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Source string `json:"source"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, err := g.chat.BrowsePlugins(ctx, me.ID, me.IsAdmin, p.Source)
	if err != nil {
		return nil, pluginErr(err)
	}
	return g.browseView(b, me.IsAdmin), nil
}

func (g *Gateway) pluginInstall(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.PluginChoice
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	inst, err := g.chat.InstallPlugin(ctx, me.ID, me.IsAdmin, p)
	if err != nil {
		return nil, pluginErr(err)
	}
	g.log.Printf("web: %s installed plugin %s from %s", me.ID, inst.Plugin, inst.Source.Label())
	return inst, nil
}

// pluginInstalls: mine, and the shared ones (admins: all).
func (g *Gateway) pluginInstalls(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	out := []chat.PluginInstall{}
	for _, inst := range g.chat.PluginInstalls() {
		if me.IsAdmin || inst.Shared || inst.Owner == me.ID {
			out = append(out, inst)
		}
	}
	used, limit := g.chat.InstallAllowance(me.ID)
	return map[string]any{"installs": out, "can_install": g.chat.CanInstallPlugins(me.IsAdmin), "allowance": map[string]int{"used": used, "limit": limit}}, nil
}

type installID struct {
	ID     string   `json:"id"`
	Browse string   `json:"browse,omitempty"`
	Add    []string `json:"add,omitempty"`
}

func (g *Gateway) pluginCheckUpdate(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p installID
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	up, err := g.chat.CheckPluginUpdate(ctx, p.ID, me.ID, me.IsAdmin)
	if err != nil {
		return nil, pluginErr(err)
	}
	return up, nil
}

func (g *Gateway) pluginUpdate(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p installID
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	inst, err := g.chat.UpdatePlugin(ctx, p.ID, me.ID, me.IsAdmin, p.Browse, p.Add)
	if err != nil {
		return nil, pluginErr(err)
	}
	return inst, nil
}

func (g *Gateway) pluginUninstall(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p installID
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.UninstallPlugin(ctx, p.ID, me.ID, me.IsAdmin); err != nil {
		return nil, pluginErr(err)
	}
	return map[string]bool{"ok": true}, nil
}

func (g *Gateway) botTemplates(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"templates": g.chat.BotTemplates(me.ID)}, nil
}

func (g *Gateway) adminPluginConfig(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"config": g.chat.PluginConfig(), "enabled": g.chat.FeatureOn(chat.FeaturePlugins),
		"users": g.chat.FeatureOn(chat.FeaturePluginsUsers), "scripts": g.chat.FeatureOn(chat.FeatureSkillScripts),
		"scripts_config": g.chat.SkillScriptConfig(), "stdio": g.chat.MCPStdioAllowed(), "limits": g.chat.SkillLimits()}, nil
}

func (g *Gateway) adminSavePluginConfig(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Config        chat.PluginConfig      `json:"config"`
		ScriptsConfig chat.SkillScriptConfig `json:"scripts_config"`
		Limits        *chat.SkillLimits      `json:"limits"`
		Enabled       *bool                  `json:"enabled"`
		Users         *bool                  `json:"users"`
		Scripts       *bool                  `json:"scripts"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SavePluginConfig(ctx, p.Config); err != nil {
		return nil, inputOrInternal(err)
	}
	if err := g.chat.SaveSkillScriptConfig(ctx, p.ScriptsConfig); err != nil {
		return nil, inputOrInternal(err)
	}
	if p.Limits != nil {
		if err := g.chat.SaveSkillLimits(ctx, *p.Limits); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	set := map[string]bool{}
	if p.Enabled != nil {
		set[chat.FeaturePlugins] = *p.Enabled
	}
	if p.Users != nil {
		set[chat.FeaturePluginsUsers] = *p.Users
	}
	if p.Scripts != nil {
		set[chat.FeatureSkillScripts] = *p.Scripts
	}
	if len(set) > 0 {
		if _, err := g.chat.SetFeatures(ctx, set); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	g.log.Printf("web: %s saved the skill settings (local network %v)", me.ID, p.Config.AllowPrivate)
	return g.adminPluginConfig(ctx, me, nil)
}

// skill: one skill in full (the list leaves files' text out).
func (g *Gateway) skill(_ context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	sk, ok := g.chat.SkillByID(p.ID)
	if !ok || !chat.VisibleSkill(sk, me.ID, me.IsAdmin) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That skill is gone.")
	}
	return sk, nil
}
