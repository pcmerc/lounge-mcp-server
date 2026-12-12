package chat

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mcpserver/internal/ids"
	"mcpserver/internal/llm"
	"mcpserver/internal/plugins"
	"mcpserver/internal/sandbox"
	"mcpserver/internal/tools"
)

const (
	FeatureSkillScripts = "skill_scripts"
	skillScriptsKey     = "skills.scripts"
)

// SkillScriptConfig is how skill scripts run (admins set it).
type SkillScriptConfig struct {
	Image      string `json:"image,omitempty"`       // default: the code sessions' image
	MemoryMB   int    `json:"memory_mb,omitempty"`   // default 512
	TimeoutSec int    `json:"timeout_sec,omitempty"` // default 60
}

func (c SkillScriptConfig) withDefaults() SkillScriptConfig {
	if c.MemoryMB <= 0 {
		c.MemoryMB = 512
	}
	if c.TimeoutSec <= 0 {
		c.TimeoutSec = 60
	}
	return c
}

func (s *Service) SkillScriptConfig() SkillScriptConfig {
	var c SkillScriptConfig
	_ = json.Unmarshal([]byte(s.settingValues()[skillScriptsKey]), &c)
	return c.withDefaults()
}

func (s *Service) SaveSkillScriptConfig(ctx context.Context, c SkillScriptConfig) error {
	if c.MemoryMB < 0 || c.MemoryMB > 8192 || c.TimeoutSec < 0 || c.TimeoutSec > 900 {
		return inputErr("memory is 64–8192 MB and the time limit 1–900 seconds")
	}
	if c.MemoryMB > 0 && c.MemoryMB < 64 {
		return inputErr("memory is 64–8192 MB")
	}
	if c.Image != "" && !imageRe.MatchString(c.Image) {
		return inputErr("that isn't an image name")
	}
	b, _ := json.Marshal(c)
	if err := s.store.SetSetting(ctx, skillScriptsKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// ---------------------------------------------------------------- running them
//
// A skill's scripts (.py, .sh among its files) run when a bot calls
// run_skill_script during a reply that uses the skill:
//
//   - in a throwaway container by default: the code sessions' image (or the
//     one set here), no network, a memory and process limit, the skill's
//     files read-only under /skill, an ordinary user, a time limit; the
//     container is removed afterwards, and small text files the script
//     wrote to /out come back with its output;
//   - in the chat's code session when it has one and the bot has the Code
//     skill (so the script can work on the code): the skill's files are put
//     at /opt/lounge-skills/<name> (read-only) and the command goes through
//     the session's permission mode like any other.

const (
	skillScriptsDir  = "/opt/lounge-skills"
	maxScriptArgs    = 30
	maxScriptArgLen  = 2000
	maxScriptStdin   = 256 << 10
	maxScriptRuns    = 12 // per reply
	maxOutFiles      = 8
	maxOutFileBytes  = 16 << 10
	scriptOutputKeep = 24 << 10
)

var scriptSlots = make(chan struct{}, 3) // throwaway containers at once

// skillScripts lists a skill's scripts.
func skillScripts(sk Skill) []string {
	var out []string
	for _, f := range sk.Files {
		if plugins.ScriptExt[strings.ToLower(path.Ext(f.Name))] {
			out = append(out, f.Name)
		}
	}
	return out
}

func (s *Service) skillScriptsOn() bool { return s.FeatureOn(FeatureSkillScripts) }

// turnSkills are the skills one reply uses: asked for or matched at the
// start, and any the bot loads with load_skill as it works (up to
// maxSkillsPerReply in all). Only the bot's own usable skills can be in it.
type turnSkills struct {
	mu     sync.Mutex
	active []*Skill
	how    []string // asked, matched, loaded
	own    []Skill  // the bot's usable skills (botSkills)
}

func newTurnSkills(use skillUse, own []Skill) *turnSkills {
	ts := &turnSkills{own: own}
	for i, sk := range use.all() {
		how := use.How
		if i > 0 {
			how = "asked"
		}
		ts.active, ts.how = append(ts.active, sk), append(ts.how, how)
	}
	return ts
}

// get: an active skill by name ("" = the first).
func (ts *turnSkills) get(name string) (*Skill, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.active) == 0 {
		return nil, errors.New("no skill is in use in this reply")
	}
	if name == "" {
		return ts.active[0], nil
	}
	name = strings.TrimPrefix(name, "/")
	for _, sk := range ts.active {
		if sk.Name == name {
			return sk, nil
		}
	}
	return nil, fmt.Errorf("/%s isn't in use in this reply (in use: %s)%s", name, ts.namesLocked(), map[bool]string{true: "; load it first with load_skill", false: ""}[ts.ownsLocked(name)])
}

func (ts *turnSkills) namesLocked() string {
	n := make([]string, len(ts.active))
	for i, sk := range ts.active {
		n[i] = "/" + sk.Name
	}
	return strings.Join(n, ", ")
}

func (ts *turnSkills) ownsLocked(name string) bool {
	for _, sk := range ts.own {
		if sk.Name == name {
			return true
		}
	}
	return false
}

// loadable: the bot's skills not in use yet.
func (ts *turnSkills) loadable() []Skill {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	var out []Skill
	for _, sk := range ts.own {
		used := false
		for _, a := range ts.active {
			used = used || a.ID == sk.ID
		}
		if !used {
			out = append(out, sk)
		}
	}
	return out
}

// data: what the reply's message records (the first as "skill", for older
// pages; all of them as "skills").
func (ts *turnSkills) data() (first map[string]any, all []map[string]any) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i, sk := range ts.active {
		d := map[string]any{"id": sk.ID, "name": sk.Name, "title": sk.Title, "how": ts.how[i]}
		if src := sk.Source; src != nil {
			d["plugin"], d["repo"] = src.Plugin, src.Repo
		}
		all = append(all, d)
	}
	if len(all) == 0 {
		return nil, nil
	}
	return all[0], all
}

// skillTools adds, for this reply: skill_file (the files of the skills in
// use), run_skill_script (when scripts may run and a skill has them), and
// load_skill (the bot's other skills, unless it's switched off).
func (s *Service) skillTools(b Bot, conv *Conversation, ts *turnSkills, turn *codeTurn, text string, set map[string]tools.Tool, defs []llm.ToolDef) []llm.ToolDef {
	add := func(t tools.Tool) {
		desc, schema := tools.Describe(t)
		set[t.Name()] = t
		defs = append(defs, llm.ToolDef{Name: t.Name(), Description: desc, Parameters: schema})
	}
	loadable := ts.loadable()
	canLoad := !b.NoSkillLoading && len(loadable) > 0 && len(ts.active) < maxSkillsPerReply
	files, scripts := false, false
	for _, sk := range ts.active {
		files = files || len(sk.Files) > 0 || len(sk.Instructions) > maxSkillPrompt/maxSkillsPerReply
		scripts = scripts || len(skillScripts(*sk)) > 0
	}
	if canLoad {
		for _, sk := range loadable {
			files = files || len(sk.Files) > 0
			scripts = scripts || len(skillScripts(sk)) > 0
		}
	}
	if files || canLoad {
		add(&skillFileTool{ts: ts})
	}
	if s.skillScriptsOn() && scripts {
		add(&skillScriptTool{svc: s, bot: b, conv: conv.ID, ts: ts, turn: turn})
	}
	if canLoad {
		add(&loadSkillTool{ts: ts, offer: shortlistSkills(loadable, text, loadOffer), total: len(loadable)})
	}
	return defs
}

// loadOffer: how many of the bot's other skills load_skill describes (the
// ones closest to the message); the rest it can still load by name.
const loadOffer = 25

// skillScriptNote tells the bot how the scripts of the skills in use run.
func (s *Service) skillScriptNote(ts *turnSkills, turn *codeTurn) string {
	if !s.skillScriptsOn() {
		return ""
	}
	var scripts []string
	for _, sk := range ts.active {
		for _, sc := range skillScripts(*sk) {
			scripts = append(scripts, "/"+sk.Name+" "+sc)
		}
	}
	if len(scripts) == 0 {
		return ""
	}
	where := "in a throwaway container with no network (it can't install packages or fetch anything); files it writes to /out come back to you"
	if turn != nil {
		where = "in this chat's code session, with the workspace at /workspace as its working folder"
	}
	return fmt.Sprintf("\n\nSkills in use have scripts you can run with run_skill_script (%s): %s. Run one when the instructions call for it, "+
		"rather than working out by hand what it computes. Read a script with skill_file first if you need to know its arguments.", where, strings.Join(scripts, ", "))
}

// loadSkillTool brings another of the bot's skills into this reply.
type loadSkillTool struct {
	ts    *turnSkills
	offer []Skill
	total int
}

func (t *loadSkillTool) Name() string { return "load_skill" }
func (t *loadSkillTool) Description() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Bring in another of your skills (a set of instructions for a kind of task) when this request needs it too, as in a write-up in a set format, or a check a skill describes. "+
		"Up to %d skills per reply. Load one only when it clearly applies; you get its instructions to follow. Your other skills:", maxSkillsPerReply)
	for _, sk := range t.offer {
		fmt.Fprintf(&b, "\n- %s: %s", sk.Name, clipRunes(sk.Description, 160))
	}
	if more := t.total - len(t.offer); more > 0 {
		fmt.Fprintf(&b, "\n(and %d more: load one by its name if the person names it)", more)
	}
	return b.String()
}
func (t *loadSkillTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"name": map[string]any{"type": "string", "description": "The skill's name, as listed"},
	}, "required": []string{"name"}}
}
func (t *loadSkillTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *loadSkillTool) RunJSON(_ context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Name string `json:"name"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	name := strings.TrimPrefix(strings.TrimSpace(a.Name), "/")
	ts := t.ts
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, sk := range ts.active {
		if sk.Name == name {
			return tools.Result{Output: "/" + name + " is already in use in this reply: follow its instructions."}, nil
		}
	}
	if len(ts.active) >= maxSkillsPerReply {
		return tools.Result{}, fmt.Errorf("this reply already uses %d skills (%s), as many as one reply may", len(ts.active), ts.namesLocked())
	}
	var sk *Skill
	for i := range ts.own { // only the bot's own (usable) skills
		if ts.own[i].Name == name {
			sk = &ts.own[i]
		}
	}
	if sk == nil {
		return tools.Result{}, fmt.Errorf("you have no skill called %q", name)
	}
	ts.active, ts.how = append(ts.active, sk), append(ts.how, "loaded")
	var b strings.Builder
	fmt.Fprintf(&b, "Loaded /%s (%s). Follow these instructions too, alongside the skills already in use (where they disagree, the earlier skills and the person's words win):", sk.Name, sk.Title)
	writeSkill(&b, sk, maxSkillPrompt/maxSkillsPerReply)
	return tools.Result{Output: b.String()}, nil
}

// skillFileTool reads the files of the skills in use (and SKILL.md, a
// skill's whole instructions, when they were cut short).
type skillFileTool struct{ ts *turnSkills }

func (t *skillFileTool) Name() string { return "skill_file" }
func (t *skillFileTool) Description() string {
	t.ts.mu.Lock()
	defer t.ts.mu.Unlock()
	var parts []string
	for _, sk := range t.ts.active {
		names := []string{"SKILL.md"}
		for _, f := range sk.Files {
			if f.Name != "SKILL.md" {
				names = append(names, f.Name)
			}
		}
		if len(names) > 40 {
			names = append(names[:40], fmt.Sprintf("and %d more", len(names)-40))
		}
		parts = append(parts, "/"+sk.Name+": "+strings.Join(names, ", "))
	}
	d := "Read a file of a skill in use (references, templates, scripts, or SKILL.md for its whole instructions), with line numbers."
	if len(parts) > 0 {
		d += " Files: " + strings.Join(parts, "; ")
	}
	return d
}
func (t *skillFileTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"skill":     map[string]any{"type": "string", "description": "The skill's name (default: the first in use)"},
		"name":      map[string]any{"type": "string", "description": "The file's name, as listed"},
		"from_line": map[string]any{"type": "integer", "description": "First line (default 1)"},
	}, "required": []string{"name"}}
}
func (t *skillFileTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *skillFileTool) RunJSON(_ context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Skill string `json:"skill"`
		Name  string `json:"name"`
		From  int    `json:"from_line"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	sk, err := t.ts.get(a.Skill)
	if err != nil {
		return tools.Result{}, err
	}
	text, found := "", false
	for _, f := range sk.Files {
		if f.Name == a.Name {
			text, found = f.Text, true
		}
	}
	if !found && a.Name == "SKILL.md" {
		text, found = sk.Instructions, true
	}
	if !found {
		return tools.Result{}, fmt.Errorf("/%s has no file %q", sk.Name, a.Name)
	}
	lines := strings.Split(text, "\n")
	from := max(a.From, 1)
	if from > len(lines) {
		return tools.Result{}, fmt.Errorf("%s has %d lines", a.Name, len(lines))
	}
	to := min(len(lines), from+499)
	var sb strings.Builder
	fmt.Fprintf(&sb, "/%s %s: lines %d-%d of %d\n", sk.Name, a.Name, from, to, len(lines))
	for i := from; i <= to; i++ {
		fmt.Fprintf(&sb, "%5d  %s\n", i, lines[i-1])
	}
	if to < len(lines) {
		fmt.Fprintf(&sb, "… %d more lines (from_line %d)\n", len(lines)-to, to+1)
	}
	return tools.Result{Output: forModel(sb.String(), 48<<10)}, nil
}

type skillScriptTool struct {
	svc  *Service
	bot  Bot
	conv string
	ts   *turnSkills
	turn *codeTurn
	mu   sync.Mutex
	runs int
}

func (t *skillScriptTool) Name() string { return "run_skill_script" }
func (t *skillScriptTool) Description() string {
	return "Run one of the scripts that come with a skill in use (a skill loaded with load_skill counts) and get its output. " +
		"Arguments are passed as they are (no shell). The script finds the skill's other files next to it (its folder is in SKILL_DIR)."
}
func (t *skillScriptTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"skill":  map[string]any{"type": "string", "description": "The skill's name (default: the first in use)"},
		"script": map[string]any{"type": "string", "description": "The script, as listed (like scripts/analyze.py)"},
		"args":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Its command-line arguments"},
		"stdin":  map[string]any{"type": "string", "description": "Optional text to give it on standard input"},
	}, "required": []string{"script"}}
}
func (t *skillScriptTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}

type scriptRun struct {
	Script string
	Args   []string
	Stdin  string
}

func (t *skillScriptTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Skill  string   `json:"skill"`
		Script string   `json:"script"`
		Args   []string `json:"args"`
		Stdin  string   `json:"stdin"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	if !t.svc.skillScriptsOn() {
		return tools.Result{}, errors.New("running skill scripts has been turned off")
	}
	sk, err := t.ts.get(a.Skill)
	if err != nil {
		return tools.Result{}, err
	}
	known := false
	for _, n := range skillScripts(*sk) {
		known = known || n == a.Script
	}
	if !known {
		return tools.Result{}, fmt.Errorf("/%s has no script %q (its scripts: %s)", sk.Name, a.Script, strings.Join(skillScripts(*sk), ", "))
	}
	if len(a.Args) > maxScriptArgs || len(a.Stdin) > maxScriptStdin {
		return tools.Result{}, fmt.Errorf("up to %d arguments and %d KB of input", maxScriptArgs, maxScriptStdin>>10)
	}
	for _, x := range a.Args {
		if len(x) > maxScriptArgLen || strings.ContainsRune(x, 0) {
			return tools.Result{}, fmt.Errorf("each argument is up to %d characters", maxScriptArgLen)
		}
	}
	t.mu.Lock()
	t.runs++
	n := t.runs
	t.mu.Unlock()
	if n > maxScriptRuns {
		return tools.Result{}, fmt.Errorf("that's %d script runs in this reply: answer with what you have", maxScriptRuns)
	}
	run := scriptRun{a.Script, a.Args, a.Stdin}
	s := t.svc
	s.log.Printf("skills: %s runs %s/%s (%d args) in %s", t.bot.Name, sk.Name, a.Script, len(a.Args), map[bool]string{true: "the code session", false: "a throwaway container"}[t.turn != nil])
	if t.turn != nil {
		return s.runScriptInSession(ctx, t.conv, t.bot, t.turn, *sk, run)
	}
	return s.runScriptThrowaway(ctx, *sk, run)
}

func interpreter(script string) string {
	if strings.ToLower(path.Ext(script)) == ".py" {
		return "python3"
	}
	return "sh"
}

// skillFiles: the skill's files for a container, read-only (scripts may be
// run, nothing may be changed).
func skillFiles(sk Skill, prefix string) []sandbox.File {
	var out []sandbox.File
	md := sk.Instructions
	for _, f := range sk.Files {
		if f.Name == "SKILL.md" { // the whole text, when the instructions were cut short
			md = f.Text
			continue
		}
		if !safeSkillFileName(f.Name) {
			continue
		}
		mode := int64(0o444)
		if plugins.ScriptExt[strings.ToLower(path.Ext(f.Name))] {
			mode = 0o555
		}
		out = append(out, sandbox.File{Path: prefix + "/" + f.Name, Data: []byte(f.Text), Mode: mode})
	}
	out = append(out, sandbox.File{Path: prefix + "/SKILL.md", Data: []byte(md), Mode: 0o444})
	return out
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (s *Service) runScriptInSession(ctx context.Context, convID string, b Bot, turn *codeTurn, sk Skill, r scriptRun) (tools.Result, error) {
	cl, _, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return tools.Result{}, err
	}
	dir := skillScriptsDir + "/" + sk.Name
	if err := cl.WriteFiles(ctx, cs.ContainerID, "/", skillFiles(sk, strings.TrimPrefix(dir, "/")), 0, 0); err != nil {
		return tools.Result{}, fmt.Errorf("couldn't put the skill's files in the session: %v", err)
	}
	cmd := "SKILL_DIR=" + shQuote(dir) + " " + interpreter(r.Script) + " " + shQuote(dir+"/"+r.Script)
	for _, x := range r.Args {
		cmd += " " + shQuote(x)
	}
	if r.Stdin != "" {
		cmd += " <<'LOUNGE_STDIN_EOF'\n" + strings.ReplaceAll(r.Stdin, "\nLOUNGE_STDIN_EOF", "\n LOUNGE_STDIN_EOF") + "\nLOUNGE_STDIN_EOF"
	}
	if err := s.gateCommand(ctx, turn, cmd); err != nil {
		return tools.Result{}, err
	}
	ev, err := s.CodeRun(ctx, convID, b.Label(), true, cmd, 0)
	if err != nil {
		return tools.Result{}, err
	}
	head := fmt.Sprintf("exit %d (%.1fs)", *ev.Exit, float64(ev.DurationMS)/1000)
	if ev.TimedOut {
		head = "killed: it ran past the time limit"
	}
	out := ev.Output
	if strings.TrimSpace(out) == "" {
		out = "(no output)"
	}
	return tools.Result{Output: head + "\n" + forModel(out, scriptOutputKeep)}, nil
}

func (s *Service) runScriptThrowaway(ctx context.Context, sk Skill, r scriptRun) (tools.Result, error) {
	cl, ccfg, err := s.docker()
	if err != nil {
		return tools.Result{}, fmt.Errorf("scripts can't run: Docker isn't reachable (%v)", err)
	}
	if err := ccfg.Normalize(); err != nil {
		return tools.Result{}, fmt.Errorf("scripts can't run: Admin → Code sessions isn't set up (%v)", err)
	}
	cfg := s.SkillScriptConfig()
	image := cfg.Image
	if image == "" {
		image = ccfg.Image
	}
	timeout := time.Duration(cfg.TimeoutSec) * time.Second
	select {
	case scriptSlots <- struct{}{}:
		defer func() { <-scriptSlots }()
	case <-ctx.Done():
		return tools.Result{}, ctx.Err()
	case <-time.After(time.Minute):
		return tools.Result{}, errors.New("other scripts are running: try again shortly")
	}
	spec := sandbox.Spec{Name: "lounge-skill-" + ids.New(), Image: image, User: ccfg.User, Network: "none", Runtime: ccfg.Runtime,
		Limits: sandbox.Limits{MemoryMB: cfg.MemoryMB, CPUs: 1, Pids: 128}, Labels: map[string]string{"lounge.kind": "skill-script", "lounge.skill": sk.Name},
		Env: []string{"HOME=/tmp", "SKILL_DIR=/skill", "OUTPUT_DIR=/out", "PYTHONDONTWRITEBYTECODE=1", "TERM=dumb"}}
	bg := context.WithoutCancel(ctx)
	id, err := cl.Create(ctx, spec)
	if err != nil {
		return tools.Result{}, fmt.Errorf("couldn't make the container: %v", err)
	}
	defer func() {
		if err := cl.Remove(bg, id); err != nil {
			s.log.Printf("skills: removing container %s: %v", id, err)
		}
	}()
	uid, gid := ccfg.uidGid()
	if err := cl.WriteFiles(ctx, id, "/", skillFiles(sk, "skill"), 0, 0); err != nil {
		return tools.Result{}, err
	}
	if err := cl.WriteFiles(ctx, id, "/", []sandbox.File{{Path: "out/.keep", Data: nil, Mode: 0o644}}, uid, gid); err != nil {
		return tools.Result{}, err
	}
	if err := cl.Start(ctx, id); err != nil {
		return tools.Result{}, err
	}
	cmd := append([]string{interpreter(r.Script), "/skill/" + r.Script}, r.Args...)
	if r.Stdin != "" { // through a file: Exec has no stdin
		if err := cl.WriteFiles(ctx, id, "/", []sandbox.File{{Path: "skill-input/stdin.txt", Data: []byte(r.Stdin), Mode: 0o444}}, 0, 0); err != nil {
			return tools.Result{}, err
		}
		cmd = append([]string{"sh", "-c", `exec "$@" < /skill-input/stdin.txt`, "sh"}, cmd...)
	}
	res, err := cl.Exec(ctx, id, sandbox.ExecSpec{Cmd: cmd, WorkDir: "/out", Timeout: timeout, Limit: 64 << 10})
	if err != nil {
		return tools.Result{}, err
	}
	head := fmt.Sprintf("exit %d (%.1fs)", res.ExitCode, res.Duration.Seconds())
	if res.TimedOut {
		head = fmt.Sprintf("killed: it ran past the time limit (%ds)", cfg.TimeoutSec)
	}
	out := res.Output
	if strings.TrimSpace(out) == "" {
		out = "(no output)"
	}
	text := head + "\n" + forModel(out, scriptOutputKeep)
	if files := outFiles(ctx, cl, id); files != "" {
		text += "\n\nFiles it wrote to /out:" + files
	}
	return tools.Result{Output: text}, nil
}

// outFiles reads what a script left in /out: small text files whole, the
// rest by name and size.
func outFiles(ctx context.Context, cl *sandbox.Client, id string) string {
	rc, err := cl.Archive(ctx, id, "/out")
	if err != nil {
		return ""
	}
	defer rc.Close()
	tr := tar.NewReader(io.LimitReader(rc, 64<<20))
	var sb strings.Builder
	n := 0
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		name := strings.TrimPrefix(h.Name, "out/")
		if h.Typeflag != tar.TypeReg || name == ".keep" {
			continue
		}
		if n++; n > maxOutFiles {
			sb.WriteString("\n(and more)")
			break
		}
		if h.Size <= maxOutFileBytes {
			data, _ := io.ReadAll(io.LimitReader(tr, maxOutFileBytes))
			if utf8.Valid(data) && !looksBinary(data) {
				fmt.Fprintf(&sb, "\n\n=== %s ===\n%s", name, data)
				continue
			}
		}
		fmt.Fprintf(&sb, "\n- %s (%d bytes, not shown)", name, h.Size)
	}
	return sb.String()
}
