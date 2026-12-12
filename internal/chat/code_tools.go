package chat

// The tools a bot with the Code skill gets in a conversation that has a
// code session: run commands, read, write and list files in the workspace,
// and keep the session report people follow along with.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/sandbox"
	"mcpserver/internal/tools"
)

// codeTools adds the code tools when the bot has the skill and the
// conversation has a session.
func (s *Service) codeTools(b Bot, conv *Conversation, turn *codeTurn, set map[string]tools.Tool, defs []llm.ToolDef) []llm.ToolDef {
	if turn == nil {
		return defs
	}
	base := codeTool{svc: s, bot: b, conv: conv.ID, turn: turn}
	for _, t := range []tools.Tool{&runCommandTool{base}, &workspaceReadTool{base}, &workspaceWriteTool{base}, &workspaceListTool{base}, &sessionReportTool{base},
		&workspaceEditTool{base}, &workspaceApplyTool{base}, &workspaceRenameTool{base}, &workspaceDeleteTool{base}, &workspaceSearchTool{base}, &workspaceFindTool{base},
		consoleOnly(conv, &workspaceRestoreTool{base})} {
		if t == nil {
			continue
		}
		desc, schema := tools.Describe(t)
		set[t.Name()] = t
		defs = append(defs, llm.ToolDef{Name: t.Name(), Description: desc, Parameters: schema})
	}
	return defs
}

// codeContext tells a bot about the session it can work in.
func (s *Service) codeContext(conv *Conversation, b Bot) string {
	if !b.Code || !s.CodeOn() {
		return ""
	}
	cs, ok := s.CodeSessionOf(conv.ID)
	if !ok {
		return ""
	}
	cfg := s.CodeConfig()
	var sb strings.Builder
	fmt.Fprintf(&sb, "This conversation has a code session: a Linux container (image %s) with the workspace at %s, which started from %s. ",
		cs.Image, sandbox.Workspace, describeSource(cs.Source))
	switch cs.Status {
	case "starting":
		sb.WriteString("It is still starting. ")
	case "stopped":
		sb.WriteString("It's paused and starts again when you use it. ")
	case "failed":
		sb.WriteString("It failed to start, so you can't use it; say so if asked. ")
		return sb.String()
	}
	sb.WriteString("When someone asks you to work on the code (look into it, fix, build, test, review, explain), use the tools: " +
		"run_command runs a shell command in the workspace (sh -c); workspace_list, workspace_read and workspace_write handle files " +
		"(write whole files; for small edits to big files, a command like sed or a patch is fine). ")
	if cfg.Network == "none" {
		sb.WriteString("The container has no network: installing packages or fetching anything won't work, so use what's in the image and the workspace. ")
	}
	fmt.Fprintf(&sb, "Each command may run up to %d seconds; don't start servers or anything that never ends. Commands run as an ordinary user. ", cfg.CommandSec)
	sb.WriteString("Work step by step: look first, then change, then check (run the tests or the program). " +
		"People follow along on the live session page: keep it useful with session_report, a short Markdown write-up of the goal, " +
		"what you found and changed, results, and what's left; update it as you go and at the end. " +
		"In your chat reply, summarize briefly; don't paste long outputs. Only run commands when the conversation is about the code.")
	return sb.String()
}

type codeTool struct {
	svc  *Service
	bot  Bot
	conv string
	turn *codeTurn // this reply: its checkpoint and mode (code_modes.go)
}

func (t codeTool) actor() codeActor {
	return codeActor{by: t.bot.Label(), byBot: true, cp: t.turn.id, turn: t.turn}
}

func decodeArgs(raw json.RawMessage, v any) error {
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = json.RawMessage("{}")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("arguments must be JSON: %v", err)
	}
	return nil
}

// forModel keeps a long output short enough for the model's context.
func forModel(out string, limit int) string {
	if len(out) <= limit {
		return out
	}
	head, tail := limit*2/3, limit/3
	return out[:head] + fmt.Sprintf("\n…[%d bytes not shown]…\n", len(out)-head-tail) + out[len(out)-tail:]
}

// ---------------------------------------------------------------- run_command

type runCommandTool struct{ codeTool }

func (t *runCommandTool) Name() string { return "run_command" }
func (t *runCommandTool) Description() string {
	return "Run a shell command (sh -c) in the code session's workspace, /workspace, and get its output and exit code. " +
		"For example: ls, cat -n file, grep -rn pattern ., git log --oneline -5, git diff, npm test, python3 -m pytest -q, go build ./... " +
		"Depending on the session's permission mode, commands that might change things can wait for a person's OK or be refused."
}
func (t *runCommandTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"command":         map[string]any{"type": "string", "description": "The shell command"},
		"timeout_seconds": map[string]any{"type": "integer", "description": "Optional, shorter than the server's limit"},
	}, "required": []string{"command"}}
}
func (t *runCommandTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *runCommandTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout_seconds"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	if err := t.svc.gateCommand(ctx, t.turn, a.Command); err != nil {
		return tools.Result{}, err
	}
	ev, err := t.svc.CodeRun(ctx, t.conv, t.bot.Label(), true, a.Command, time.Duration(a.Timeout)*time.Second)
	if err != nil {
		return tools.Result{}, err
	}
	head := fmt.Sprintf("exit %d (%.1fs)", *ev.Exit, float64(ev.DurationMS)/1000)
	if ev.TimedOut {
		head = fmt.Sprintf("killed: it ran past the time limit (%.0fs)", float64(ev.DurationMS)/1000)
	}
	out := ev.Output
	if strings.TrimSpace(out) == "" {
		out = "(no output)"
	}
	return tools.Result{Output: head + "\n" + forModel(out, 24<<10)}, nil
}

// ---------------------------------------------------------------- files

type workspaceReadTool struct{ codeTool }

func (t *workspaceReadTool) Name() string { return "workspace_read" }
func (t *workspaceReadTool) Description() string {
	return "Read a text file from the code session (paths are relative to /workspace), with line numbers. For big files, ask for a range of lines."
}
func (t *workspaceReadTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path":      map[string]any{"type": "string", "description": "Like src/main.py"},
		"from_line": map[string]any{"type": "integer", "description": "First line (default 1)"},
		"to_line":   map[string]any{"type": "integer", "description": "Last line (default: up to 400 lines)"},
	}, "required": []string{"path"}}
}
func (t *workspaceReadTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceReadTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Path string `json:"path"`
		From int    `json:"from_line"`
		To   int    `json:"to_line"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	data, full, err := t.svc.CodeReadFile(ctx, t.conv, a.Path)
	if err != nil {
		return tools.Result{}, err
	}
	if looksBinary(data) {
		return tools.Result{Output: fmt.Sprintf("%s is a binary file (%d bytes).", full, len(data))}, nil
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	from, to := max(a.From, 1), a.To
	if to <= 0 || to > len(lines) {
		to = min(len(lines), from+399)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s: lines %d-%d of %d\n", full, from, to, len(lines))
	for i := from; i <= to && i <= len(lines); i++ {
		fmt.Fprintf(&sb, "%5d  %s\n", i, lines[i-1])
	}
	if to < len(lines) {
		fmt.Fprintf(&sb, "… %d more lines (read from_line %d)\n", len(lines)-to, to+1)
	}
	return tools.Result{Output: forModel(sb.String(), 48<<10)}, nil
}

func looksBinary(b []byte) bool {
	n := min(len(b), 8000)
	for _, c := range b[:n] {
		if c == 0 {
			return true
		}
	}
	return false
}

type workspaceWriteTool struct{ codeTool }

func (t *workspaceWriteTool) Name() string { return "workspace_write" }
func (t *workspaceWriteTool) Description() string {
	return "Create or replace a file in the code session's workspace with its complete contents (paths relative to /workspace; folders are made as needed)."
}
func (t *workspaceWriteTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path":    map[string]any{"type": "string", "description": "Like src/app.js"},
		"content": map[string]any{"type": "string", "description": "The whole file"},
	}, "required": []string{"path", "content"}}
}
func (t *workspaceWriteTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceWriteTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	res, err := t.svc.applyCodeChanges(ctx, t.conv, t.actor(), []codeOp{{Kind: "write", Path: a.Path, Content: &a.Content}})
	if err != nil {
		return tools.Result{}, err
	}
	if len(res.Files) == 0 {
		return tools.Result{Output: res.Summary}, nil
	}
	return tools.Result{Output: fmt.Sprintf("Wrote %s (%d bytes).", res.Files[0], len(a.Content))}, nil
}

type workspaceListTool struct{ codeTool }

func (t *workspaceListTool) Name() string { return "workspace_list" }
func (t *workspaceListTool) Description() string {
	return "List files and folders in the code session's workspace (skips .git and node_modules contents)."
}
func (t *workspaceListTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path":  map[string]any{"type": "string", "description": "Folder, relative to /workspace (default: the whole workspace)"},
		"depth": map[string]any{"type": "integer", "description": "How many levels down (default 3)"},
	}}
}
func (t *workspaceListTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceListTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Path  string `json:"path"`
		Depth int    `json:"depth"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Depth == 0 {
		a.Depth = 3
	}
	list, more, err := t.svc.CodeList(ctx, t.conv, a.Path, a.Depth)
	if err != nil {
		return tools.Result{}, err
	}
	if len(list) == 0 {
		return tools.Result{Output: "(empty)"}, nil
	}
	var sb strings.Builder
	for _, e := range list {
		if e.Dir {
			sb.WriteString(e.Path + "/\n")
		} else {
			fmt.Fprintf(&sb, "%s  (%s)\n", e.Path, sizeText(e.Size))
		}
	}
	if more {
		sb.WriteString("… more not shown; list a folder.\n")
	}
	return tools.Result{Output: forModel(sb.String(), 32<<10)}, nil
}

// ---------------------------------------------------------------- session_report

type sessionReportTool struct{ codeTool }

func (t *sessionReportTool) Name() string { return "session_report" }
func (t *sessionReportTool) Description() string {
	return "Write the report shown at the top of the live session page that people follow: Markdown with the goal, findings, " +
		"changes, test results and next steps (tables, code blocks and ```mermaid diagrams work). It replaces the previous report."
}
func (t *sessionReportTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"title":    map[string]any{"type": "string", "description": "Short title, like Fixing the login timeout"},
		"markdown": map[string]any{"type": "string", "description": "The whole report"},
	}, "required": []string{"title", "markdown"}}
}
func (t *sessionReportTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *sessionReportTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Title    string `json:"title"`
		Markdown string `json:"markdown"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	if _, err := t.svc.SetCodeReport(ctx, t.conv, t.bot.Label(), a.Title, a.Markdown); err != nil {
		return tools.Result{}, err
	}
	return tools.Result{Output: "The session page shows the new report."}, nil
}

// ---------------------------------------------------------------- editing (code_changes.go)

func changed(res CodeChangeResult) tools.Result {
	if len(res.Files) == 0 {
		return tools.Result{Output: res.Summary}
	}
	return tools.Result{Output: "Done: " + res.Summary + ". (It can be undone from the Code panel.)"}
}

type workspaceEditTool struct{ codeTool }

func (t *workspaceEditTool) Name() string { return "workspace_edit" }
func (t *workspaceEditTool) Description() string {
	return "Change part of a file in the code session: old_text (copied exactly from the file, with its spaces and line breaks, and found exactly once) " +
		"becomes new_text. Include enough lines around the change to make old_text unique, or set replace_all to change every occurrence. " +
		"Read the file first. Better than rewriting a whole file for small changes."
}
func (t *workspaceEditTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path":        map[string]any{"type": "string", "description": "Like src/app.js"},
		"old_text":    map[string]any{"type": "string", "description": "The exact text to replace"},
		"new_text":    map[string]any{"type": "string", "description": "What it becomes (empty deletes it)"},
		"replace_all": map[string]any{"type": "boolean", "description": "Replace every occurrence (default: it must occur once)"},
	}, "required": []string{"path", "old_text", "new_text"}}
}
func (t *workspaceEditTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceEditTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a codeOp
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	a.Kind = "edit"
	res, err := t.svc.applyCodeChanges(ctx, t.conv, t.actor(), []codeOp{a})
	if err != nil {
		return tools.Result{}, err
	}
	return changed(res), nil
}

type workspaceApplyTool struct{ codeTool }

func (t *workspaceApplyTool) Name() string { return "workspace_apply" }
func (t *workspaceApplyTool) Description() string {
	return "Make several changes across files at once, all or none: if any one can't be made (say an old_text isn't found), nothing changes. " +
		"Use it for refactors and anything that spans files, so it's one step to review and undo. Each change is " +
		`{"kind":"edit","path":…,"old_text":…,"new_text":…,"replace_all":false}, {"kind":"write","path":…,"content":…}, ` +
		`{"kind":"delete","path":…} or {"kind":"rename","path":…,"to":…}. Edits to the same file apply in order.`
}
func (t *workspaceApplyTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"changes": map[string]any{"type": "array", "description": "The changes, in order (up to 50)", "items": map[string]any{
			"type": "object", "properties": map[string]any{
				"kind":        map[string]any{"type": "string", "enum": []string{"edit", "write", "delete", "rename"}},
				"path":        map[string]any{"type": "string"},
				"old_text":    map[string]any{"type": "string"},
				"new_text":    map[string]any{"type": "string"},
				"replace_all": map[string]any{"type": "boolean"},
				"content":     map[string]any{"type": "string"},
				"to":          map[string]any{"type": "string"},
			}, "required": []string{"kind", "path"}}},
	}, "required": []string{"changes"}}
}
func (t *workspaceApplyTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceApplyTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Changes []codeOp `json:"changes"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	res, err := t.svc.applyCodeChanges(ctx, t.conv, t.actor(), a.Changes)
	if err != nil {
		return tools.Result{}, fmt.Errorf("%v (none of the changes were made)", err)
	}
	return changed(res), nil
}

type workspaceRenameTool struct{ codeTool }

func (t *workspaceRenameTool) Name() string { return "workspace_rename" }
func (t *workspaceRenameTool) Description() string {
	return "Rename or move a file in the code session (folders are made as needed; it won't replace an existing file)."
}
func (t *workspaceRenameTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path": map[string]any{"type": "string", "description": "The file now"},
		"to":   map[string]any{"type": "string", "description": "Its new path"},
	}, "required": []string{"path", "to"}}
}
func (t *workspaceRenameTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceRenameTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a codeOp
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	a.Kind = "rename"
	res, err := t.svc.applyCodeChanges(ctx, t.conv, t.actor(), []codeOp{a})
	if err != nil {
		return tools.Result{}, err
	}
	return changed(res), nil
}

type workspaceDeleteTool struct{ codeTool }

func (t *workspaceDeleteTool) Name() string { return "workspace_delete" }
func (t *workspaceDeleteTool) Description() string {
	return "Delete a file in the code session (files only; it can be undone from the Code panel)."
}
func (t *workspaceDeleteTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path": map[string]any{"type": "string", "description": "The file"},
	}, "required": []string{"path"}}
}
func (t *workspaceDeleteTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceDeleteTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a codeOp
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	a.Kind = "delete"
	res, err := t.svc.applyCodeChanges(ctx, t.conv, t.actor(), []codeOp{a})
	if err != nil {
		return tools.Result{}, err
	}
	return changed(res), nil
}

// ---------------------------------------------------------------- searching

type workspaceSearchTool struct{ codeTool }

func (t *workspaceSearchTool) Name() string { return "workspace_search" }
func (t *workspaceSearchTool) Description() string {
	return "Search the files in the code session for text (like grep -rn): every matching line with its file and line number. " +
		"Skips .git, node_modules and binary files. Set regex for a regular expression (extended), glob to limit files (like *.go)."
}
func (t *workspaceSearchTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"pattern":     map[string]any{"type": "string", "description": "Text to find"},
		"path":        map[string]any{"type": "string", "description": "Folder or file (default: the whole workspace)"},
		"regex":       map[string]any{"type": "boolean", "description": "pattern is a regular expression"},
		"ignore_case": map[string]any{"type": "boolean"},
		"glob":        map[string]any{"type": "string", "description": "Only files like this, e.g. *.py"},
	}, "required": []string{"pattern"}}
}
func (t *workspaceSearchTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceSearchTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		Regex      bool   `json:"regex"`
		IgnoreCase bool   `json:"ignore_case"`
		Glob       string `json:"glob"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Pattern == "" {
		return tools.Result{}, fmt.Errorf("no pattern")
	}
	args := []string{"grep", "-rnI", "--exclude-dir=.git", "--exclude-dir=node_modules", "--exclude-dir=__pycache__", "--exclude-dir=.venv", "-m", "50"}
	if a.Regex {
		args = append(args, "-E")
	} else {
		args = append(args, "-F")
	}
	if a.IgnoreCase {
		args = append(args, "-i")
	}
	if a.Glob != "" {
		args = append(args, "--include="+a.Glob)
	}
	out, err := t.svc.codeLook(ctx, t.conv, a.Path, append(args, "-e", a.Pattern, "--"))
	if err != nil {
		return tools.Result{}, err
	}
	if strings.TrimSpace(out) == "" {
		return tools.Result{Output: "No matches."}, nil
	}
	return tools.Result{Output: forModel(out, 32<<10)}, nil
}

type workspaceFindTool struct{ codeTool }

func (t *workspaceFindTool) Name() string { return "workspace_find" }
func (t *workspaceFindTool) Description() string {
	return "Find files in the code session by name (like find -name): a pattern such as *.test.js or Makefile. Skips .git and node_modules."
}
func (t *workspaceFindTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"name": map[string]any{"type": "string", "description": "Name pattern (* and ? work)"},
		"path": map[string]any{"type": "string", "description": "Folder to look in (default: the whole workspace)"},
	}, "required": []string{"name"}}
}
func (t *workspaceFindTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *workspaceFindTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Name == "" {
		return tools.Result{}, fmt.Errorf("no name")
	}
	out, err := t.svc.codeLook(ctx, t.conv, a.Path, nil, "(", "-name", ".git", "-o", "-name", "node_modules", "-o", "-name", "__pycache__", ")", "-prune", "-o", "-name", a.Name, "-print")
	if err != nil {
		return tools.Result{}, err
	}
	out = strings.ReplaceAll(out, "/workspace/", "")
	if strings.TrimSpace(out) == "" {
		return tools.Result{Output: "Nothing by that name."}, nil
	}
	return tools.Result{Output: forModel(out, 24<<10)}, nil
}

// consoleOnly: a tool only Code chats have.
func consoleOnly(conv *Conversation, t tools.Tool) tools.Tool {
	if conv.Kind != ConvConsole {
		return nil
	}
	return t
}
