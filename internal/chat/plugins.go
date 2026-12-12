package chat

// Plugins from repositories (internal/plugins reads them): an admin, or a
// person when admins allow it, points the Lounge at a repository of skills
// and plugins (the Claude Code layout, or folders of SKILL.md), picks what to
// install, and the Lounge turns it into its own things:
//
//	skills (SKILL.md folders)       → skills, with their files (scripts too)
//	commands (commands/*.md)        → skills: /name, with what follows as input
//	agents (agents/*.md)            → bot templates: a bot editor filled in
//	MCP servers (.mcp.json)         → MCP connections, switched off (admins)
//	hooks                           → left out (they're Claude Code's)
//
// Admins' installs are shared with everyone; people's are private (their own
// bots only), and sharing one still goes through an admin. Each install is
// pinned to the commit it was installed from; Check for updates fetches the
// newest, shows what changed, and applies it when asked. Uninstall removes
// everything it added.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mcpserver/internal/ids"
	"mcpserver/internal/plugins"
)

const (
	FeaturePlugins      = "plugins"       // admins may install from repositories
	FeaturePluginsUsers = "plugins_users" // people may too (private installs)

	pluginConfigKey  = "plugins.config"
	recPluginInstall = "plugininstall" // id → PluginInstall
	recBotTemplate   = "bottemplate"   // id → BotTemplate

	browseTTL        = 30 * time.Minute
	maxBrowseCached  = 4
	maxInstalls      = 500
	maxUserInstalls  = 50
	maxSkillsInstall = 500
)

// PluginConfig is set by admins.
type PluginConfig struct {
	// AllowPrivate lets admins' installs use repositories on the local
	// network (a self-hosted Git server). Off: internet addresses only.
	// People's installs never reach the local network, whatever this says:
	// a link may name any machine and port, and the errors that come back
	// would let them map the network.
	AllowPrivate bool `json:"allow_private"`
	// UserQuotaMB is how much text one person's private installs may hold
	// in all (skills and their files), in MB. Admins' installs don't count.
	UserQuotaMB int `json:"user_quota_mb,omitempty"` // default 100
}

const (
	defaultUserQuotaMB = 100
	maxUserQuotaMB     = 10000
)

func (s *Service) PluginConfig() PluginConfig {
	var c PluginConfig
	_ = json.Unmarshal([]byte(s.settingValues()[pluginConfigKey]), &c)
	if c.UserQuotaMB <= 0 {
		c.UserQuotaMB = defaultUserQuotaMB
	}
	return c
}

func (s *Service) SavePluginConfig(ctx context.Context, c PluginConfig) error {
	if c.UserQuotaMB < 0 || c.UserQuotaMB > maxUserQuotaMB {
		return inputErr("each person's allowance is 1–%d MB", maxUserQuotaMB)
	}
	b, _ := json.Marshal(c)
	if err := s.store.SetSetting(ctx, pluginConfigKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// CanInstallPlugins: admins (when plugins are on); others when admins allow.
func (s *Service) CanInstallPlugins(admin bool) bool {
	if !s.FeatureOn(FeaturePlugins) {
		return false
	}
	return admin || s.FeatureOn(FeaturePluginsUsers)
}

// SkillSource says where an installed skill came from.
type SkillSource struct {
	Install string `json:"install"` // PluginInstall id
	Plugin  string `json:"plugin"`
	Repo    string `json:"repo"` // the source, as shown
	Commit  string `json:"commit"`
	Path    string `json:"path"` // in the repository
	Kind    string `json:"kind"` // skill or command
}

// BotTemplate is a plugin's agent, ready to start a bot from.
type BotTemplate struct {
	ID          string   `json:"id"`
	Install     string   `json:"install"`
	Owner       string   `json:"owner"`
	Shared      bool     `json:"shared"`
	Plugin      string   `json:"plugin"`
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Description string   `json:"description"`
	Prompt      string   `json:"prompt"`
	ToolsHint   []string `json:"tools_hint,omitempty"` // the tools it names (Claude Code's: for reading only)
	ModelHint   string   `json:"model_hint,omitempty"`
}

// PluginItem is one thing an install added.
type PluginItem struct {
	Kind string `json:"kind"` // skill, command, agent, mcp
	Path string `json:"path"` // in the repository (mcp: its name there)
	ID   string `json:"id"`   // skill id, template id, MCP server name
	Name string `json:"name"` // as installed (/name, template name, server name)
	Hash string `json:"hash"` // of what was installed (to see what an update changes)
	Note string `json:"note,omitempty"`
}

// PluginInstall is one installed plugin.
type PluginInstall struct {
	ID          string         `json:"id"`
	Owner       string         `json:"owner"`
	Shared      bool           `json:"shared"` // installed by an admin, for everyone
	Source      plugins.Source `json:"source"`
	Commit      string         `json:"commit"`
	Plugin      string         `json:"plugin"`
	Description string         `json:"description,omitempty"`
	Version     string         `json:"version,omitempty"`
	Items       []PluginItem   `json:"items"`
	Left        []string       `json:"left,omitempty"` // what wasn't installed, and why
	Seen        []string       `json:"seen,omitempty"` // everything the plugin had (kind\x00path), to tell what's new
	InstalledAt time.Time      `json:"installed_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

func (s *Service) PluginInstalls() []PluginInstall {
	var out []PluginInstall
	for _, v := range s.recEntries(recPluginInstall, "") {
		var p PluginInstall
		if json.Unmarshal([]byte(v), &p) == nil && p.ID != "" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].InstalledAt.After(out[j].InstalledAt) })
	return out
}

func (s *Service) pluginInstall(id string) (PluginInstall, bool) {
	v, ok := s.recGet(recPluginInstall, id)
	if !ok {
		return PluginInstall{}, false
	}
	var p PluginInstall
	return p, json.Unmarshal([]byte(v), &p) == nil
}

// BotTemplates lists the templates someone may use.
func (s *Service) BotTemplates(userID string) []BotTemplate {
	out := []BotTemplate{}
	for _, v := range s.recEntries(recBotTemplate, "") {
		var t BotTemplate
		if json.Unmarshal([]byte(v), &t) == nil && (t.Shared || t.Owner == userID) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DisplayName < out[j].DisplayName })
	return out
}

// ---------------------------------------------------------------- browsing

// Browse is a repository fetched and read, waiting for a choice.
type Browse struct {
	ID      string          `json:"id"`
	Owner   string          `json:"-"`
	Source  plugins.Source  `json:"source"`
	Commit  string          `json:"commit"`
	Catalog plugins.Catalog `json:"-"`
	At      time.Time       `json:"-"`
	mu      sync.Mutex      `json:"-"`
}

type browseCache struct {
	mu sync.Mutex
	m  map[string]*Browse
}

func (s *Service) browses() *browseCache {
	s.pluginsOnce.Do(func() { s.pluginBrowse = &browseCache{m: map[string]*Browse{}} })
	return s.pluginBrowse
}

func (c *browseCache) put(b *Browse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, x := range c.m {
		if time.Since(x.At) > browseTTL {
			delete(c.m, id)
		}
	}
	for len(c.m) >= maxBrowseCached { // the oldest goes (they hold the files' text)
		var oldest *Browse
		for _, x := range c.m {
			if oldest == nil || x.At.Before(oldest.At) {
				oldest = x
			}
		}
		delete(c.m, oldest.ID)
	}
	c.m[b.ID] = b
}

func (c *browseCache) get(id, owner string) (*Browse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[id]
	if !ok || b.Owner != owner || time.Since(b.At) > browseTTL {
		return nil, false
	}
	return b, true
}

// fetcher: the local network only for admins, and only when allowed.
func (s *Service) fetcher(admin bool) *plugins.Fetcher {
	if s.testFetcher != nil {
		return s.testFetcher
	}
	return &plugins.Fetcher{AllowPrivate: admin && s.PluginConfig().AllowPrivate}
}

// One repository at a time per person (admins aside), so nobody holds all
// the download slots.
var (
	fetchingMu sync.Mutex
	fetching   = map[string]bool{}
)

func startFetch(by string) bool {
	fetchingMu.Lock()
	defer fetchingMu.Unlock()
	if fetching[by] {
		return false
	}
	fetching[by] = true
	return true
}

func endFetch(by string) {
	fetchingMu.Lock()
	delete(fetching, by)
	fetchingMu.Unlock()
}

func mb(n int) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

// skillBytes: how much text a skill holds (what counts towards an allowance).
func skillBytes(sk Skill) int {
	n := len(sk.Description) + len(sk.Instructions)
	for _, f := range sk.Files {
		n += len(f.Name) + len(f.Text)
	}
	return n
}

// installedBytes: the text someone's private installs hold.
func (s *Service) installedBytes(userID string) int {
	n := 0
	for _, sk := range s.Skills() {
		if sk.Owner == userID && sk.Source != nil && sk.Status != SkillShared {
			n += skillBytes(sk)
		}
	}
	return n
}

// InstallAllowance: what someone's private installs use and may use (bytes).
func (s *Service) InstallAllowance(userID string) (used, limit int) {
	return s.installedBytes(userID), s.PluginConfig().UserQuotaMB << 20
}

// BrowsePlugins fetches a repository (at its newest commit, or the pinned
// one) and lists what it offers.
func (s *Service) BrowsePlugins(ctx context.Context, by string, admin bool, raw string) (*Browse, error) {
	if !s.CanInstallPlugins(admin) {
		return nil, inputErr("installing from repositories isn't allowed here")
	}
	src, err := plugins.ParseSource(raw)
	if err != nil {
		return nil, inputErr("%s", err.Error())
	}
	return s.browseSource(ctx, by, admin, src, "")
}

func (s *Service) browseSource(ctx context.Context, by string, admin bool, src plugins.Source, pin string) (*Browse, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if !admin {
		if !startFetch(by) {
			return nil, inputErr("you're already fetching a repository: wait for it to finish")
		}
		defer endFetch(by)
	}
	select { // a few downloads at a time (each can be big)
	case fetchSlots <- struct{}{}:
		defer func() { <-fetchSlots }()
	case <-ctx.Done():
		return nil, inputErr("the server is busy fetching other repositories: try again in a minute")
	}
	f := s.fetcher(admin)
	commit, err := f.Resolve(ctx, &src)
	if err != nil {
		return nil, inputErr("%s", err.Error())
	}
	a, commit, err := f.Download(ctx, src, commit, pin)
	if err != nil {
		return nil, inputErr("%s", err.Error())
	}
	defer a.Close()
	b := &Browse{ID: ids.New(), Owner: by, Source: src, Commit: commit, Catalog: plugins.Read(a), At: time.Now()}
	if len(b.Catalog.Plugins) == 0 {
		return nil, inputErr("there are no skills or plugins in that repository (looked for .claude-plugin/marketplace.json, plugin.json and SKILL.md folders)")
	}
	s.browses().put(b)
	s.log.Printf("plugins: %s looked at %s @ %s (%d plugins)", by, src.Label(), short(commit), len(b.Catalog.Plugins))
	return b, nil
}

var fetchSlots = make(chan struct{}, 3)

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// BrowseOf returns a browse made earlier by the same person.
func (s *Service) BrowseOf(id, by string) (*Browse, bool) { return s.browses().get(id, by) }

// ---------------------------------------------------------------- turning things into the Lounge's

func hashText(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func skillHash(sd plugins.SkillDir) string {
	keys := make([]string, 0, len(sd.Files))
	for k := range sd.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		parts = append(parts, k, sd.Files[k])
	}
	return hashText(parts...)
}

var nonNameRe = regexp.MustCompile(`[^a-z0-9-]+`)

func skillNameFrom(s string) string {
	n := strings.Trim(nonNameRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	for strings.Contains(n, "--") {
		n = strings.ReplaceAll(n, "--", "-")
	}
	if len(n) > 41 {
		n = strings.Trim(n[:41], "-")
	}
	if len(n) < 2 {
		n = "skill-" + n
	}
	return n
}

// skillFromDir turns a SKILL.md folder into a skill (not saved).
func skillFromDir(sd plugins.SkillDir) (Skill, error) {
	md, ok := sd.Files["SKILL.md"]
	if !ok {
		return Skill{}, errors.New("its SKILL.md couldn't be read")
	}
	sk, err := ParseSkillMD(md)
	if err != nil {
		return Skill{}, err
	}
	if sk.Name == "" {
		sk.Name = path.Base(sd.Path)
	}
	sk.Name = skillNameFrom(sk.Name)
	if sk.Description == "" {
		return Skill{}, errors.New("its SKILL.md has no description")
	}
	sk.Description = clipRunes(sk.Description, 500)
	if utf8.RuneCountInString(sk.Instructions) > maxSkillInstructions { // the rest stays in SKILL.md, a file of the skill
		sk.Instructions = clipRunes(sk.Instructions, maxSkillInstructions-200) + "\n\n(These instructions continue in the file SKILL.md; read it for the rest.)"
		sk.Files = append(sk.Files, SkillFile{Name: "SKILL.md", Text: md})
	}
	names := make([]string, 0, len(sd.Files))
	for n := range sd.Files {
		if n != "SKILL.md" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		sk.Files = append(sk.Files, SkillFile{Name: n, Text: sd.Files[n]})
	}
	return sk, nil
}

// skillFromCommand turns a command (commands/x.md) into a skill.
func skillFromCommand(d plugins.Doc) (Skill, error) {
	fm, body := plugins.Front(d.Text)
	name := skillNameFrom(strings.TrimSuffix(path.Base(d.Path), ".md"))
	desc := fm["description"]
	if desc == "" {
		for _, line := range strings.Split(body, "\n") {
			if l := strings.TrimSpace(strings.TrimLeft(line, "# ")); l != "" {
				desc = l
				break
			}
		}
	}
	if desc == "" || body == "" {
		return Skill{}, errors.New("it has no description or instructions")
	}
	instr := "This is a command: the person runs it as /" + name
	if h := fm["argument-hint"]; h != "" {
		instr += " " + h
	}
	instr += ". What they wrote after the command is its input (written $ARGUMENTS below; $1, $2… are its words). " +
		"Lines that start with ! or mention tools you don't have describe steps from another app: do what you can with your own tools, and say what you couldn't.\n\n" + body
	return Skill{Name: name, Description: clipRunes(desc, 500), Instructions: clipRunes(instr, maxSkillInstructions)}, nil
}

var handleRe = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func templateFromAgent(d plugins.Doc) (BotTemplate, error) {
	fm, body := plugins.Front(d.Text)
	name := fm["name"]
	if name == "" {
		name = strings.TrimSuffix(path.Base(d.Path), ".md")
	}
	if body == "" {
		return BotTemplate{}, errors.New("it has no instructions")
	}
	handle := strings.Trim(handleRe.ReplaceAllString(name, "-"), "-")
	if handle == "" {
		handle = "agent"
	}
	if len(handle) > 40 {
		handle = handle[:40]
	}
	display := strings.Trim(strings.ReplaceAll(strings.TrimPrefix(handle, "cs-"), "-", " "), " _")
	if display == "" {
		display = handle
	}
	display = strings.ToUpper(display[:1]) + display[1:]
	t := BotTemplate{Name: handle, DisplayName: clipRunes(display, 60), Description: clipRunes(fm["description"], 500),
		Prompt: clipRunes(body, 30000), ModelHint: fm["model"]}
	for _, x := range strings.Split(strings.Trim(fm["tools"], "[]"), ",") {
		if x = strings.TrimSpace(strings.Trim(x, `"' `)); x != "" {
			t.ToolsHint = append(t.ToolsHint, x)
		}
	}
	return t, nil
}

// freeSkillName: the name, or the plugin's name before it, or a number after.
func (s *Service) freeSkillName(name, plugin, keepID string) string {
	taken := map[string]bool{}
	for _, sk := range s.Skills() {
		if sk.ID != keepID {
			taken[sk.Name] = true
		}
	}
	ok := func(n string) bool { return !taken[n] && !reservedSkills[n] && skillNameRe.MatchString(n) }
	if ok(name) {
		return name
	}
	prefix := skillNameFrom(strings.TrimSuffix(strings.TrimSuffix(plugin, "-skills"), "-skill"))
	if c := skillNameFrom(prefix + "-" + name); ok(c) {
		return c
	}
	for i := 2; i < 1000; i++ {
		base := name
		if len(base) > 36 {
			base = strings.Trim(base[:36], "-")
		}
		if c := fmt.Sprintf("%s-%d", base, i); ok(c) {
			return c
		}
	}
	return ""
}

// ---------------------------------------------------------------- installing

// PluginChoice is what to install from one plugin of a browse: paths as the
// browse listed them (nil = none of that kind).
type PluginChoice struct {
	Browse   string   `json:"browse"`
	Plugin   string   `json:"plugin"`
	Skills   []string `json:"skills"`
	Commands []string `json:"commands"`
	Agents   []string `json:"agents"`
	MCP      []string `json:"mcp"`
}

func (b *Browse) plugin(name string) (plugins.Plugin, bool) {
	for _, p := range b.Catalog.Plugins {
		if p.Name == name {
			return p, true
		}
	}
	return plugins.Plugin{}, false
}

// InstallPlugin installs what was chosen from a browse.
func (s *Service) InstallPlugin(ctx context.Context, by string, admin bool, ch PluginChoice) (PluginInstall, error) {
	if !s.CanInstallPlugins(admin) {
		return PluginInstall{}, inputErr("installing from repositories isn't allowed here")
	}
	b, ok := s.BrowseOf(ch.Browse, by)
	if !ok {
		return PluginInstall{}, inputErr("that list is out of date: look at the repository again")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.plugin(ch.Plugin)
	if !ok {
		return PluginInstall{}, inputErr("there's no plugin %q in that repository", ch.Plugin)
	}
	if p.External != "" {
		return PluginInstall{}, inputErr("%s lives in another repository (%s): install it from there", p.Name, p.External)
	}
	mine := 0
	all := s.PluginInstalls()
	for _, x := range all {
		if x.Owner == by {
			mine++
		}
	}
	if len(all) >= maxInstalls || (!admin && mine >= maxUserInstalls) {
		return PluginInstall{}, inputErr("that's as many plugins as can be installed; uninstall some first")
	}
	if len(ch.Skills)+len(ch.Commands) > maxSkillsInstall {
		return PluginInstall{}, inputErr("that's more than %d skills at once", maxSkillsInstall)
	}
	inst := PluginInstall{ID: ids.New(), Owner: by, Shared: admin, Source: b.Source, Commit: b.Commit, Plugin: p.Name,
		Description: clipRunes(p.Description, 500), Version: p.Version, InstalledAt: time.Now().UTC()}
	if err := s.applyPlugin(ctx, &inst, p, ch, admin); err != nil {
		s.removeItems(ctx, inst.Items) // nothing half-installed
		return PluginInstall{}, err
	}
	if len(inst.Items) == 0 {
		return PluginInstall{}, inputErr("nothing was installed: %s", strings.Join(inst.Left, "; "))
	}
	if err := s.putInstall(ctx, inst); err != nil {
		s.removeItems(ctx, inst.Items)
		return PluginInstall{}, err
	}
	s.log.Printf("plugins: %s installed %s from %s @ %s (%d items, shared=%v)", by, p.Name, b.Source.Label(), short(b.Commit), len(inst.Items), inst.Shared)
	return inst, nil
}

func (s *Service) putInstall(ctx context.Context, inst PluginInstall) error {
	inst.UpdatedAt = time.Now().UTC()
	b, _ := json.Marshal(inst)
	return s.recPut(ctx, recPluginInstall, inst.ID, string(b))
}

// applyPlugin installs (or, with inst.Items set, updates) the chosen items.
// Items already installed keep their ids and names; ones not chosen any
// more are removed.
func (s *Service) applyPlugin(ctx context.Context, inst *PluginInstall, p plugins.Plugin, ch PluginChoice, admin bool) error {
	prev := map[string]PluginItem{}
	for _, it := range inst.Items {
		prev[it.Kind+"\x00"+it.Path] = it
	}
	var items []PluginItem
	inst.Left = nil
	src := SkillSource{Install: inst.ID, Plugin: p.Name, Repo: inst.Source.Label(), Commit: inst.Commit}
	want := func(list []string) map[string]bool {
		m := map[string]bool{}
		for _, x := range list {
			m[x] = true
		}
		return m
	}
	// A person's private installs count against their allowance.
	quota := !admin
	used, limit := 0, 0
	if quota {
		used, limit = s.InstallAllowance(inst.Owner)
	}
	saveSkill := func(kind, pth string, sk Skill, hash string) {
		old, had := prev[kind+"\x00"+pth]
		if had && old.Hash == hash {
			if _, ok := s.SkillByID(old.ID); ok {
				items = append(items, old)
				return
			}
		}
		sk.Name = s.freeSkillName(sk.Name, p.Name, old.ID)
		if sk.Name == "" {
			inst.Left = append(inst.Left, pth+": no free name")
			return
		}
		ss := src
		ss.Path, ss.Kind = pth, kind
		oldBytes, existing := 0, false
		if had {
			if cur, ok := s.SkillByID(old.ID); ok {
				sk.ID, sk.Name = cur.ID, cur.Name
				oldBytes, existing = skillBytes(cur), true
			}
		}
		grow := skillBytes(sk) - oldBytes
		if quota && grow > 0 && used+grow > limit {
			inst.Left = append(inst.Left, fmt.Sprintf("%s: over your allowance for installed skills (%s of %s used; an admin can raise it, or uninstall something)", pth, mb(used), mb(limit)))
			return
		}
		saved, err := s.saveSkill(ctx, inst.Owner, admin, sk, &ss)
		if err != nil {
			inst.Left = append(inst.Left, pth+": "+err.Error())
			return
		}
		used += grow
		// An admin's install is for everyone: new skills are shared. One
		// already installed keeps what was chosen for it (an admin may have
		// stopped sharing it; an update doesn't share it again).
		if admin && !existing && saved.Status != SkillShared {
			saved.Status, saved.ReviewedBy = SkillShared, inst.Owner
			if err := s.recPut(ctx, recSkill, saved.ID, jsonString(saved)); err != nil {
				inst.Left = append(inst.Left, pth+": "+err.Error())
				return
			}
		}
		items = append(items, PluginItem{Kind: kind, Path: pth, ID: saved.ID, Name: saved.Name, Hash: hash})
	}
	wantSkills := want(ch.Skills)
	for _, sd := range p.Skills {
		if !wantSkills[sd.Path] {
			continue
		}
		sk, err := skillFromDir(sd)
		if err != nil {
			inst.Left = append(inst.Left, sd.Path+": "+err.Error())
			continue
		}
		if len(sd.Skipped) > 0 {
			list := sd.Skipped
			if len(list) > 8 {
				list = append(list[:8:8], fmt.Sprintf("and %d more", len(sd.Skipped)-8))
			}
			inst.Left = append(inst.Left, fmt.Sprintf("%s: %d file(s) left out: %s", sd.Path, len(sd.Skipped), strings.Join(list, ", ")))
		}
		saveSkill("skill", sd.Path, sk, skillHash(sd))
	}
	wantCmds := want(ch.Commands)
	for _, d := range p.Commands {
		if !wantCmds[d.Path] {
			continue
		}
		sk, err := skillFromCommand(d)
		if err != nil {
			inst.Left = append(inst.Left, d.Path+": "+err.Error())
			continue
		}
		saveSkill("command", d.Path, sk, hashText(d.Text))
	}
	wantAgents := want(ch.Agents)
	for _, d := range p.Agents {
		if !wantAgents[d.Path] {
			continue
		}
		t, err := templateFromAgent(d)
		if err != nil {
			inst.Left = append(inst.Left, d.Path+": "+err.Error())
			continue
		}
		old, had := prev["agent\x00"+d.Path]
		t.ID = ids.New()
		if had {
			t.ID = old.ID
		}
		t.Install, t.Owner, t.Shared, t.Plugin, t.Path = inst.ID, inst.Owner, inst.Shared, p.Name, d.Path
		b, _ := json.Marshal(t)
		if err := s.recPut(ctx, recBotTemplate, t.ID, string(b)); err != nil {
			return err
		}
		items = append(items, PluginItem{Kind: "agent", Path: d.Path, ID: t.ID, Name: t.DisplayName, Hash: hashText(d.Text)})
	}
	wantMCP := want(ch.MCP)
	for _, m := range p.MCP {
		if !wantMCP[m.Name] {
			continue
		}
		if !admin {
			inst.Left = append(inst.Left, "MCP server "+m.Name+": only admins add MCP servers")
			continue
		}
		if m.Transport == "stdio" && !s.MCPStdioAllowed() {
			inst.Left = append(inst.Left, fmt.Sprintf("MCP server %s: it's a program to start (%s), which this server doesn't allow (start it with -mcp-stdio, then add it under Admin → MCP servers)", m.Name, m.Command))
			continue
		}
		old, had := prev["mcp\x00"+m.Name]
		name := old.ID
		if !had {
			name = s.freeMCPName(m.Name)
		}
		if name == "" {
			inst.Left = append(inst.Left, "MCP server "+m.Name+": no free name")
			continue
		}
		srv := MCPServer{Name: name, Label: p.Name + ": " + m.Name, Transport: m.Transport, URL: m.URL, Command: m.Command, Args: m.Args,
			Enabled: false, Access: ""} // off, admins only: an admin checks it and switches it on
		if cur, ok := s.MCPServerByName(name); ok && had {
			srv.Enabled, srv.Access, srv.Headers, srv.Env, srv.Tools, srv.TimeoutSec = cur.Enabled, cur.Access, cur.Headers, cur.Env, cur.Tools, cur.TimeoutSec
		} else {
			for k := range m.Headers { // names only: the values are for an admin to fill in
				if srv.Headers == nil {
					srv.Headers = map[string]string{}
				}
				srv.Headers[k] = ""
			}
			for _, k := range m.EnvKeys {
				if srv.Env == nil {
					srv.Env = map[string]string{}
				}
				srv.Env[k] = ""
			}
		}
		if _, err := s.SaveMCPServer(ctx, srv); err != nil {
			inst.Left = append(inst.Left, "MCP server "+m.Name+": "+err.Error())
			continue
		}
		items = append(items, PluginItem{Kind: "mcp", Path: m.Name, ID: name, Name: name, Hash: hashText(m.Transport, m.URL, m.Command, strings.Join(m.Args, " ")),
			Note: "added switched off: check it under Admin → MCP servers"})
	}
	if p.Hooks {
		inst.Left = append(inst.Left, "hooks: left out. They're commands Claude Code runs on its own events (often to suggest a skill); the Lounge picks skills by their descriptions instead, and doesn't run a repository's commands on its own")
	}
	inst.Seen = sortedKeys(pluginHashes(p))
	// What was installed before and isn't chosen (or there) any more goes.
	kept := map[string]bool{}
	for _, it := range items {
		kept[it.Kind+"\x00"+it.ID] = true
	}
	var gone []PluginItem
	for _, it := range inst.Items {
		if !kept[it.Kind+"\x00"+it.ID] {
			gone = append(gone, it)
		}
	}
	s.removeItems(ctx, gone)
	inst.Items = items
	return nil
}

var mcpNameBad = regexp.MustCompile(`[^a-z0-9_-]+`)

func (s *Service) freeMCPName(n string) string {
	base := strings.Trim(mcpNameBad.ReplaceAllString(strings.ToLower(n), "-"), "-_")
	if base == "" {
		base = "plugin"
	}
	if len(base) > 20 {
		base = base[:20]
	}
	for i := 1; i < 100; i++ {
		c := base
		if i > 1 {
			c = fmt.Sprintf("%s-%d", base, i)
		}
		if _, taken := s.MCPServerByName(c); !taken && mcpNameRe.MatchString(c) {
			return c
		}
	}
	return ""
}

// removeItems deletes what an install added.
func (s *Service) removeItems(ctx context.Context, items []PluginItem) {
	for _, it := range items {
		switch it.Kind {
		case "skill", "command":
			if sk, ok := s.SkillByID(it.ID); ok && sk.Source != nil && sk.Source.Path == it.Path {
				_ = s.recDel(ctx, recSkill, sk.ID)
			}
		case "agent":
			_ = s.recDel(ctx, recBotTemplate, it.ID)
		case "mcp":
			_ = s.DeleteMCPServer(ctx, it.ID)
		}
	}
}

func (s *Service) ownInstall(id, by string, admin bool) (PluginInstall, error) {
	inst, ok := s.pluginInstall(id)
	if !ok {
		return PluginInstall{}, ErrNotFound
	}
	if (inst.Owner != by || inst.Shared) && !admin {
		return PluginInstall{}, inputErr("only whoever installed it, or an admin, can change it")
	}
	return inst, nil
}

// UninstallPlugin removes an install and everything it added.
func (s *Service) UninstallPlugin(ctx context.Context, id, by string, admin bool) error {
	inst, err := s.ownInstall(id, by, admin)
	if err != nil {
		return err
	}
	s.removeItems(ctx, inst.Items)
	if err := s.recDel(ctx, recPluginInstall, id); err != nil {
		return err
	}
	s.log.Printf("plugins: %s uninstalled %s (%s)", by, inst.Plugin, inst.Source.Label())
	return nil
}

// ---------------------------------------------------------------- updates

// PluginChange is how one installed item differs in the newest version.
type PluginChange struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Name   string `json:"name"`
	Change string `json:"change"` // changed, removed, new (not installed)
}

// PluginUpdate says what an update would change.
type PluginUpdate struct {
	Install  string         `json:"install"`
	Current  string         `json:"current"`
	Newest   string         `json:"newest"`
	UpToDate bool           `json:"up_to_date"`
	Browse   string         `json:"browse,omitempty"`
	Changes  []PluginChange `json:"changes,omitempty"`
}

// CheckPluginUpdate fetches the newest commit of an install's source and
// says what changed (nothing is changed yet).
func (s *Service) CheckPluginUpdate(ctx context.Context, id, by string, admin bool) (PluginUpdate, error) {
	inst, err := s.ownInstall(id, by, admin)
	if err != nil {
		return PluginUpdate{}, err
	}
	if !s.CanInstallPlugins(admin) {
		return PluginUpdate{}, inputErr("installing from repositories isn't allowed here")
	}
	up := PluginUpdate{Install: id, Current: inst.Commit}
	src := inst.Source
	if src.Kind != "zip" {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		newest, err := s.fetcher(admin).Resolve(cctx, &src)
		cancel()
		if err != nil {
			return up, inputErr("%s", err.Error())
		}
		if newest == inst.Commit {
			up.Newest, up.UpToDate = newest, true
			return up, nil
		}
	}
	b, err := s.browseSource(ctx, by, admin, src, "")
	if err != nil {
		return up, err
	}
	up.Newest, up.Browse = b.Commit, b.ID
	if b.Commit == inst.Commit {
		up.UpToDate = true
		return up, nil
	}
	p, ok := b.plugin(inst.Plugin)
	if !ok {
		up.Changes = append(up.Changes, PluginChange{Kind: "plugin", Path: inst.Plugin, Name: inst.Plugin, Change: "removed"})
		return up, nil
	}
	now := pluginHashes(p)
	had := map[string]bool{}
	for _, k := range inst.Seen {
		had[k] = true
	}
	for _, it := range inst.Items {
		k := it.Kind + "\x00" + it.Path
		had[k] = true
		switch h, ok := now[k]; {
		case !ok:
			up.Changes = append(up.Changes, PluginChange{it.Kind, it.Path, it.Name, "removed"})
		case h != it.Hash:
			up.Changes = append(up.Changes, PluginChange{it.Kind, it.Path, it.Name, "changed"})
		}
	}
	for k := range now {
		if !had[k] {
			kind, pth, _ := strings.Cut(k, "\x00")
			up.Changes = append(up.Changes, PluginChange{kind, pth, path.Base(pth), "new"})
		}
	}
	sort.Slice(up.Changes, func(i, j int) bool { return up.Changes[i].Path < up.Changes[j].Path })
	return up, nil
}

// pluginHashes: kind\x00path → hash of each thing a plugin has.
func pluginHashes(p plugins.Plugin) map[string]string {
	now := map[string]string{}
	for _, sd := range p.Skills {
		now["skill\x00"+sd.Path] = skillHash(sd)
	}
	for _, d := range p.Commands {
		now["command\x00"+d.Path] = hashText(d.Text)
	}
	for _, d := range p.Agents {
		now["agent\x00"+d.Path] = hashText(d.Text)
	}
	for _, m := range p.MCP {
		now["mcp\x00"+m.Name] = hashText(m.Transport, m.URL, m.Command, strings.Join(m.Args, " "))
	}
	return now
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// UpdatePlugin applies the newest version (from CheckPluginUpdate's
// browse): changed items are replaced, removed ones go, and new ones are
// added only if listed in add (paths).
func (s *Service) UpdatePlugin(ctx context.Context, id, by string, admin bool, browse string, add []string) (PluginInstall, error) {
	inst, err := s.ownInstall(id, by, admin)
	if err != nil {
		return PluginInstall{}, err
	}
	if !s.CanInstallPlugins(admin) {
		return PluginInstall{}, inputErr("installing from repositories isn't allowed here")
	}
	b, ok := s.BrowseOf(browse, by)
	if !ok || b.Source.Label() != inst.Source.Label() {
		return PluginInstall{}, inputErr("that check is out of date: check for updates again")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.plugin(inst.Plugin)
	if !ok {
		return PluginInstall{}, inputErr("the repository doesn't have %s any more: uninstall it instead", inst.Plugin)
	}
	ch := PluginChoice{Browse: browse, Plugin: inst.Plugin}
	for _, it := range inst.Items {
		switch it.Kind {
		case "skill":
			ch.Skills = append(ch.Skills, it.Path)
		case "command":
			ch.Commands = append(ch.Commands, it.Path)
		case "agent":
			ch.Agents = append(ch.Agents, it.Path)
		case "mcp":
			ch.MCP = append(ch.MCP, it.Path)
		}
	}
	for _, a := range add {
		for _, sd := range p.Skills {
			if sd.Path == a {
				ch.Skills = append(ch.Skills, a)
			}
		}
		for _, d := range p.Commands {
			if d.Path == a {
				ch.Commands = append(ch.Commands, a)
			}
		}
		for _, d := range p.Agents {
			if d.Path == a {
				ch.Agents = append(ch.Agents, a)
			}
		}
		for _, m := range p.MCP {
			if m.Name == a {
				ch.MCP = append(ch.MCP, a)
			}
		}
	}
	inst.Commit, inst.Version, inst.Description = b.Commit, p.Version, clipRunes(p.Description, 500)
	if err := s.applyPlugin(ctx, &inst, p, ch, inst.Shared && admin); err != nil {
		return PluginInstall{}, err
	}
	if err := s.putInstall(ctx, inst); err != nil {
		return PluginInstall{}, err
	}
	s.log.Printf("plugins: %s updated %s to %s", by, inst.Plugin, short(inst.Commit))
	return inst, nil
}

// dropFromInstall: a skill an install added was deleted on its own. The
// install forgets it, so updates don't bring it back (they list it as new in
// the repository, to add again if wanted); an install with nothing left goes.
func (s *Service) dropFromInstall(ctx context.Context, installID, skillID string) {
	inst, ok := s.pluginInstall(installID)
	if !ok {
		return
	}
	var keep []PluginItem
	var gone *PluginItem
	for _, it := range inst.Items {
		if (it.Kind == "skill" || it.Kind == "command") && it.ID == skillID {
			g := it
			gone = &g
			continue
		}
		keep = append(keep, it)
	}
	if gone == nil {
		return
	}
	if len(keep) == 0 {
		_ = s.recDel(ctx, recPluginInstall, inst.ID)
		s.log.Printf("plugins: %s has nothing left installed; forgotten", inst.Plugin)
		return
	}
	inst.Items = keep
	var seen []string
	for _, k := range inst.Seen {
		if k != gone.Kind+"\x00"+gone.Path {
			seen = append(seen, k)
		}
	}
	inst.Seen = seen
	_ = s.putInstall(ctx, inst)
}

// forgetUserPlugins: an account goes, its private installs too.
func (s *Service) forgetUserPlugins(ctx context.Context, userID string) {
	for _, inst := range s.PluginInstalls() {
		if inst.Owner == userID && !inst.Shared {
			s.removeItems(ctx, inst.Items)
			_ = s.recDel(ctx, recPluginInstall, inst.ID)
		}
	}
}
