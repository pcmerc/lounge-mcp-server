package chat

// Permission modes for code sessions: how much a bot may do without asking.
//
//	ask    every command and every file change waits for a person's OK
//	edits  file changes go ahead; commands that might change things wait
//	       (read-only ones like ls, cat, grep, git diff don't)
//	plan   read-only: the bot looks around and writes a plan; nothing changes
//	auto   everything goes ahead (sessions from before modes existed)
//
// A message starting with /review or /refactor makes that one reply
// read-only (plan), whatever the session's mode. People's own commands in
// the terminal are never held up.
//
// Approvals are answered by anyone in the conversation who can use the
// session: Allow, Allow for this session (a command's program, or all file
// changes), or Deny (the bot is told, with the note).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Modes.
const (
	CodeAsk   = "ask"
	CodeEdits = "edits"
	CodePlan  = "plan"
	CodeAuto  = "auto"
)

// CodeModes lists them, for checks and the panel.
var CodeModes = []string{CodeAsk, CodeEdits, CodePlan, CodeAuto}

const approvalWait = 15 * time.Minute

func codeModeOf(cs CodeSession) string {
	for _, m := range CodeModes {
		if cs.Mode == m {
			return m
		}
	}
	return CodeAuto // sessions from before modes
}

// SetCodeMode changes a session's mode.
func (s *Service) SetCodeMode(ctx context.Context, convID, mode, by string) (CodeSession, error) {
	ok := false
	for _, m := range CodeModes {
		ok = ok || m == mode
	}
	if !ok {
		return CodeSession{}, inputErr("unknown mode %q", mode)
	}
	cs, found := s.CodeSessionOf(convID)
	if !found {
		return CodeSession{}, inputErr("this conversation has no code session")
	}
	if codeModeOf(cs) == mode {
		return cs, nil
	}
	cs, err := s.updateCodeSession(ctx, convID, func(c *CodeSession) { c.Mode = mode })
	if err != nil {
		return cs, err
	}
	s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: "Permission mode: " + codeModeLabel(mode) + "."})
	if mode == CodeAuto || mode == CodeEdits { // waiting changes go ahead now where the new mode allows them
		s.settleApprovals(convID, by)
	}
	return cs, nil
}

func codeModeLabel(m string) string {
	return map[string]string{CodeAsk: "ask every time", CodeEdits: "accept edits", CodePlan: "plan (read-only)", CodeAuto: "full auto"}[m]
}

// ---------------------------------------------------------------- a bot's turn

// codeTurn is one bot reply's work in a session: one checkpoint for undo.
type codeTurn struct {
	id     string // the checkpoint
	bot    Bot
	conv   string
	intent string // "review", "refactor" or ""
	plan   bool   // read-only for this reply (plan mode, or the intent)

	mu      sync.Mutex
	changed map[string]bool // paths it changed
}

var intentRe = regexp.MustCompile(`(?i)^\s*/(review|refactor)\b`)

func newCheckpointID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// newCodeTurn starts a turn, or nil when the bot doesn't work in sessions
// here.
func (s *Service) newCodeTurn(b Bot, conv *Conversation, history []Message) *codeTurn {
	if !b.Code || !s.CodeOn() {
		return nil
	}
	cs, ok := s.CodeSessionOf(conv.ID)
	if !ok || cs.Status == "failed" {
		return nil
	}
	t := &codeTurn{id: newCheckpointID(), bot: b, conv: conv.ID, changed: map[string]bool{}}
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Kind == MsgMessage && m.AuthorKind == KindUser {
			if mm := intentRe.FindStringSubmatch(m.Content); mm != nil {
				t.intent = strings.ToLower(mm[1])
			}
			break
		}
	}
	t.plan = t.intent != "" || codeModeOf(cs) == CodePlan
	return t
}

// mode is the turn's mode now (the session's can change mid-turn).
func (s *Service) turnMode(t *codeTurn) string {
	if t.plan {
		return CodePlan
	}
	cs, _ := s.CodeSessionOf(t.conv)
	m := codeModeOf(cs)
	if m == CodePlan { // switched to plan during the reply
		return CodePlan
	}
	return m
}

// instructions: what the bot is told about the mode and the task.
func (s *Service) codeTurnInstructions(t *codeTurn) string {
	var sb strings.Builder
	sb.WriteString("\n\nFile tools: workspace_edit changes part of a file (exact text, found once), workspace_apply makes several changes across files " +
		"all at once (all or none: use it for refactors), workspace_write writes a whole file, workspace_rename and workspace_delete move and remove files, " +
		"workspace_search and workspace_find look things up. Prefer them to shell commands for changing files: their changes can be undone, and people see the diff. ")
	switch s.turnMode(t) {
	case CodePlan:
		sb.WriteString("This reply is read-only (plan mode): look around with reads, searches and read-only commands (ls, cat, grep, find, git status/diff/log/show), " +
			"but don't change files or run anything else; those are refused. ")
	case CodeAsk:
		sb.WriteString("The session is in ask-every-time mode: each command and file change waits until a person allows it, so group changes (workspace_apply) " +
			"and don't run commands you don't need. If one is denied, take the note into account and don't just try again. ")
	case CodeEdits:
		sb.WriteString("The session accepts file changes as you make them; commands that might change something (builds, installs, tests that write, git commit) " +
			"wait for a person's OK, read-only ones don't. If one is denied, take the note into account. ")
	}
	switch t.intent {
	case "review":
		sb.WriteString("You've been asked for a code review (the message starts with /review). Read the changes or files it names (by default the uncommitted " +
			"changes, git diff, or the last commit if there are none), the tests and the configuration around them. Look for bugs, edge cases that aren't handled, " +
			"security problems, missing tests and unclear code. Write the review with session_report: findings ranked by severity (critical, major, minor, nit), " +
			"each with file:line, what's wrong, why it matters and a suggested fix; then test cases worth adding (inputs and the expected result). " +
			"In your chat reply, give the gist and the most serious findings. Don't change any files. ")
	case "refactor":
		sb.WriteString("You've been asked to plan a refactor (the message starts with /refactor). Find every place the change touches (search, don't guess), " +
			"and write the plan with session_report: the goal, each file with the exact changes, the order, risks, and how you'll check it (tests to run). " +
			"Don't change files yet: when people press Go ahead, you'll be asked to carry it out, and then make the changes in one workspace_apply so they " +
			"can be undone in one step, and run the tests. ")
	default:
		if t.plan {
			sb.WriteString("Write your plan with session_report: what you found, each change you'd make (files and exact edits), and how you'd check it. " +
				"People press Go ahead to let you carry it out. ")
		}
	}
	return sb.String()
}

func (t *codeTurn) noteChange(paths ...string) {
	t.mu.Lock()
	for _, p := range paths {
		if p != "" {
			t.changed[p] = true
		}
	}
	t.mu.Unlock()
}

// data is what the reply keeps about the turn (data["code"]).
func (t *codeTurn) data() map[string]any {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	n := len(t.changed)
	t.mu.Unlock()
	if n == 0 && !t.plan {
		return nil
	}
	out := map[string]any{"checkpoint": t.id, "files": n}
	if t.plan {
		out["plan"] = true
	}
	if t.intent != "" {
		out["intent"] = t.intent
	}
	return out
}

// ---------------------------------------------------------------- read-only commands

var (
	readOnlyPrograms = map[string]bool{
		"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "grep": true, "egrep": true, "fgrep": true, "rg": true,
		"tree": true, "pwd": true, "echo": true, "printf": true, "stat": true, "file": true, "du": true, "df": true, "diff": true,
		"cmp": true, "sort": true, "uniq": true, "cut": true, "tr": true, "nl": true, "date": true, "whoami": true, "id": true,
		"uname": true, "realpath": true, "basename": true, "dirname": true, "jq": true, "true": true, "md5sum": true, "sha256sum": true,
		"find": true, "git": true, "which": true, "less": true, "more": true, "column": true, "test": true, "[": true,
	}
	readOnlyGit = map[string]bool{"status": true, "diff": true, "log": true, "show": true, "branch": true, "grep": true, "ls-files": true,
		"blame": true, "rev-parse": true, "describe": true, "shortlog": true, "tag": true, "remote": true, "ls-tree": true, "cat-file": true}
	findWrites = regexp.MustCompile(`(^|\s)-(delete|exec|execdir|ok|okdir|fprint|fprint0|fprintf|fls)\b`)
	// Shell features that can hide a command or write a file.
	shellRisky = regexp.MustCompile("[`]|\\$\\(|<\\(|>\\(|(^|[^0-9&>])>{1,2}|\\b[0-9]?>{1,2}[^&]")
)

// unquoted: the command as the shell sees its special characters: text in
// single quotes is inert (dropped); in double quotes, $( and backticks still
// run (kept), but > and < are only text (dropped).
func unquoted(cmd string) string {
	var sb strings.Builder
	var quote rune
	for _, c := range cmd {
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if c != '>' && c != '<' {
				sb.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote = c
		default:
			sb.WriteRune(c)
		}
	}
	return sb.String()
}

// splitShell splits a command line at ; && || | & and newlines (outside
// quotes).
func splitShell(cmd string) []string {
	var parts []string
	var cur strings.Builder
	var quote rune
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' && i+1 < len(rs) {
				cur.WriteRune(c)
				i++
				c = rs[i]
			}
			cur.WriteRune(c)
			continue
		case c == '\'' || c == '"':
			quote = c
			cur.WriteRune(c)
			continue
		case c == ';' || c == '\n' || c == '|' || c == '&':
			parts = append(parts, cur.String())
			cur.Reset()
			if i+1 < len(rs) && (rs[i+1] == '&' || rs[i+1] == '|') && rs[i+1] == c {
				i++
			}
			continue
		}
		cur.WriteRune(c)
	}
	return append(parts, cur.String())
}

// programOf: a segment's program and its first argument.
func programOf(seg string) (string, string) {
	f := strings.Fields(strings.TrimSpace(seg))
	if len(f) == 0 {
		return "", ""
	}
	if strings.Contains(f[0], "=") { // VAR=x prog: not simple
		return "=", ""
	}
	prog := f[0]
	if i := strings.LastIndex(prog, "/"); i >= 0 {
		prog = prog[i+1:]
	}
	arg := ""
	for _, a := range f[1:] {
		if !strings.HasPrefix(a, "-") {
			arg = a
			break
		}
	}
	return prog, arg
}

// readOnlyCommand: every part of the command only reads.
func readOnlyCommand(cmd string) bool {
	clean := strings.NewReplacer("2>&1", "", ">/dev/null", "", "> /dev/null", "", "2>/dev/null", "", "2> /dev/null", "").Replace(cmd)
	if shellRisky.MatchString(unquoted(clean)) {
		return false
	}
	for _, seg := range splitShell(clean) {
		if strings.TrimSpace(seg) == "" {
			continue
		}
		prog, arg := programOf(seg)
		if !readOnlyPrograms[prog] {
			return false
		}
		switch prog {
		case "git":
			if !readOnlyGit[arg] || strings.Contains(seg, "--output") {
				return false
			}
			if (arg == "branch" || arg == "tag" || arg == "remote") && len(strings.Fields(seg)) > 2 && !strings.Contains(seg, " -") {
				return false // git branch NAME makes one
			}
		case "find":
			if findWrites.MatchString(seg) {
				return false
			}
		}
	}
	return true
}

// commandPrograms: the programs a command runs (for "Allow for this session").
func commandPrograms(cmd string) []string {
	var out []string
	seen := map[string]bool{}
	for _, seg := range splitShell(cmd) {
		if p, _ := programOf(seg); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// ---------------------------------------------------------------- approvals

// CodeApproval is something a bot is waiting to be allowed to do.
type CodeApproval struct {
	ID       string    `json:"id"`
	Bot      string    `json:"bot"`
	BotName  string    `json:"bot_name"`
	Kind     string    `json:"kind"` // "command" or "change"
	Command  string    `json:"command,omitempty"`
	Programs []string  `json:"programs,omitempty"` // what "Allow for this session" covers
	Summary  string    `json:"summary"`
	Diff     string    `json:"diff,omitempty"`
	At       time.Time `json:"at"`
}

type approvalAnswer struct {
	allow bool
	by    string
	note  string
}

type pendingApproval struct {
	CodeApproval
	conv string
	ch   chan approvalAnswer
}

type approvalSet struct {
	mu   sync.Mutex
	list map[string][]*pendingApproval // by conversation
}

// CodeApprovals lists what's waiting in a conversation.
func (s *Service) CodeApprovals(convID string) []CodeApproval {
	s.code.approvals.mu.Lock()
	defer s.code.approvals.mu.Unlock()
	out := []CodeApproval{}
	for _, p := range s.code.approvals.list[convID] {
		out = append(out, p.CodeApproval)
	}
	return out
}

// waitForApproval holds the bot until someone answers (or the reply is
// stopped, or nobody answers in time). nil: allowed.
func (s *Service) waitForApproval(ctx context.Context, t *codeTurn, a CodeApproval) error {
	a.ID, a.At, a.Bot, a.BotName = newCheckpointID(), time.Now().UTC(), t.bot.Name, t.bot.Label()
	p := &pendingApproval{CodeApproval: a, conv: t.conv, ch: make(chan approvalAnswer, 1)}
	set := &s.code.approvals
	set.mu.Lock()
	if set.list == nil {
		set.list = map[string][]*pendingApproval{}
	}
	set.list[t.conv] = append(set.list[t.conv], p)
	set.mu.Unlock()
	defer s.dropApproval(t.conv, a.ID)
	s.hub.Publish(Event{Type: CodeEventType, ConversationID: t.conv, Activity: "approval", Active: true, Name: t.bot.Label()})
	s.activity(t.conv, KindBot, t.bot.Name, t.bot.Label(), "waiting", true)
	defer s.activity(t.conv, KindBot, t.bot.Name, t.bot.Label(), "waiting", false)
	timer := time.NewTimer(approvalWait)
	defer timer.Stop()
	select {
	case ans := <-p.ch:
		if ans.allow {
			return nil
		}
		msg := "Denied by " + ans.by + "."
		if ans.note != "" {
			msg += " They said: " + ans.note
		}
		return fmt.Errorf("%s Don't do it; take that into account, or ask in your reply.", msg) //nolint:staticcheck // ST1005: the bot reads this as a sentence
	case <-timer.C:
		return fmt.Errorf("nobody allowed it within %d minutes; say in your reply what you wanted to do and why", int(approvalWait.Minutes()))
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) dropApproval(conv, id string) {
	set := &s.code.approvals
	set.mu.Lock()
	list := set.list[conv]
	for i, p := range list {
		if p.ID == id {
			set.list[conv] = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(set.list[conv]) == 0 {
		delete(set.list, conv)
	}
	set.mu.Unlock()
	s.hub.Publish(Event{Type: CodeEventType, ConversationID: conv, Activity: "approval", Active: false})
}

// DecideCode answers an approval. always: allow the command's programs (or,
// for changes, every file change: accept edits) for the rest of the session.
func (s *Service) DecideCode(ctx context.Context, convID, id, by string, allow, always bool, note string) error {
	set := &s.code.approvals
	set.mu.Lock()
	var p *pendingApproval
	for _, x := range set.list[convID] {
		if x.ID == id {
			p = x
		}
	}
	set.mu.Unlock()
	if p == nil {
		return inputErr("that's already been answered")
	}
	note = strings.TrimSpace(note)
	if len(note) > 500 {
		note = note[:500]
	}
	cs, _ := s.CodeSessionOf(convID)
	what := p.Summary
	switch {
	case allow && always && p.Kind == "command":
		cs, _ = s.updateCodeSession(ctx, convID, func(c *CodeSession) {
			for _, prog := range p.Programs {
				if !containsStr(c.Allowed, prog) && prog != "=" {
					c.Allowed = append(c.Allowed, prog)
				}
			}
		})
		s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: "Allowed for this session: " + strings.Join(p.Programs, ", ") + " commands."})
	case allow && always:
		if codeModeOf(cs) == CodeAsk {
			if _, err := s.SetCodeMode(ctx, convID, CodeEdits, by); err != nil {
				s.log.Printf("code: conversation %s: switching to accept edits: %v", convID, err) // this request is still allowed
			}
		}
	}
	verb := "Allowed"
	if !allow {
		verb = "Denied"
	}
	text := verb + ": " + what
	if note != "" {
		text += " (" + note + ")"
	}
	s.codeEvent(cs, CodeEvent{Kind: "note", By: by, Text: text})
	select {
	case p.ch <- approvalAnswer{allow: allow, by: by, note: note}:
	default:
	}
	return nil
}

// settleApprovals lets waiting requests go ahead after the mode changed to
// one that allows them.
func (s *Service) settleApprovals(convID, by string) {
	cs, _ := s.CodeSessionOf(convID)
	mode := codeModeOf(cs)
	set := &s.code.approvals
	set.mu.Lock()
	list := append([]*pendingApproval(nil), set.list[convID]...)
	set.mu.Unlock()
	for _, p := range list {
		if mode == CodeAuto || (mode == CodeEdits && p.Kind == "change") {
			select {
			case p.ch <- approvalAnswer{allow: true, by: by}:
			default:
			}
		}
	}
}

// gateCommand: may the bot run this command now?
func (s *Service) gateCommand(ctx context.Context, t *codeTurn, command string) error {
	if t == nil {
		return nil
	}
	mode := s.turnMode(t)
	ro := readOnlyCommand(command)
	switch mode {
	case CodeAuto:
		return nil
	case CodePlan:
		if ro {
			return nil
		}
		return fmt.Errorf("this reply is read-only (plan mode), so only read-only commands run (ls, cat, grep, find, git status/diff/log/show…); put %q in your plan instead", command)
	}
	cs, _ := s.CodeSessionOf(t.conv)
	progs := commandPrograms(command)
	allowed := len(progs) > 0
	for _, p := range progs {
		allowed = allowed && (containsStr(cs.Allowed, p) || (mode == CodeEdits && readOnlyPrograms[p] && ro))
	}
	if (mode == CodeEdits && ro) || allowed {
		return nil
	}
	return s.waitForApproval(ctx, t, CodeApproval{Kind: "command", Command: command, Programs: progs, Summary: "run " + command})
}

// gateChange: may the bot make these changes now?
func (s *Service) gateChange(ctx context.Context, t *codeTurn, summary, diff string) error {
	if t == nil {
		return nil
	}
	switch s.turnMode(t) {
	case CodePlan:
		return fmt.Errorf("this reply is read-only (plan mode), so files can't be changed; describe the change in your plan instead")
	case CodeAsk:
		return s.waitForApproval(ctx, t, CodeApproval{Kind: "change", Summary: summary, Diff: diff})
	}
	return nil
}
