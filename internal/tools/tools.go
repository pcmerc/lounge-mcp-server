// Package tools defines the Tool interface, a registry, shell- and
// function-backed tools, and an in-memory store for async tool jobs.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/ids"
)

type Result struct {
	Output string `json:"output"`
}

// Tool is the core abstraction from the article.
type Tool interface {
	Name() string
	Run(ctx context.Context, args []string) (Result, error)
}

// Optional interfaces a tool can implement to describe itself to MCP clients.
type Describer interface{ Description() string }
type Schemer interface{ InputSchema() map[string]any }

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ArgsSchema is the input schema for tools that take positional string args.
func ArgsSchema(help string) map[string]any {
	if help == "" {
		help = "Positional arguments passed to the tool"
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"args": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": help,
			},
		},
	}
}

// NoArgsSchema is the input schema for tools that take no arguments.
func NoArgsSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

// ---------------------------------------------------------------- registry

type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }

func (r *Registry) Register(t Tool) error {
	name := t.Name()
	if !nameRe.MatchString(name) {
		return fmt.Errorf("invalid tool name %q", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.tools[name]; dup {
		return fmt.Errorf("tool %q already registered", name)
	}
	r.tools[name] = t
	return nil
}

func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

func (r *Registry) List() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// Describe returns the description and input schema for any tool.
func Describe(t Tool) (string, map[string]any) {
	desc, schema := "", ArgsSchema("")
	if d, ok := t.(Describer); ok {
		desc = d.Description()
	}
	if s, ok := t.(Schemer); ok {
		schema = s.InputSchema()
	}
	return desc, schema
}

// RunSafe runs a tool and converts a panic into an error.
func RunSafe(ctx context.Context, t Tool, args []string) (res Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("tool %s panicked: %v", t.Name(), r)
		}
	}()
	return t.Run(ctx, args)
}

// ---------------------------------------------------------------- func tool

// FuncTool wraps an in-process Go function.
type FuncTool struct {
	ToolName string
	Desc     string
	ArgsHelp string // empty + NoArgs=false → generic args schema
	NoArgs   bool
	Fn       func(ctx context.Context, args []string) (string, error)
}

func (f *FuncTool) Name() string        { return f.ToolName }
func (f *FuncTool) Description() string { return f.Desc }
func (f *FuncTool) InputSchema() map[string]any {
	if f.NoArgs {
		return NoArgsSchema()
	}
	return ArgsSchema(f.ArgsHelp)
}
func (f *FuncTool) Run(ctx context.Context, args []string) (Result, error) {
	out, err := f.Fn(ctx, args)
	return Result{Output: out}, err
}

// ---------------------------------------------------------------- shell tool

// ShellTool runs one fixed executable. The command is executed directly (no
// shell), so arguments are never interpreted by sh. Caller-supplied args are
// rejected unless AllowArgs is set.
type ShellTool struct {
	ToolName   string   `json:"name"`
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	Desc       string   `json:"description,omitempty"`
	AllowArgs  bool     `json:"allow_args,omitempty"`
	TimeoutSec int      `json:"timeout_seconds,omitempty"`
	Dir        string   `json:"dir,omitempty"`
	// Arguments from a model (allow_args) must match ArgPattern (a regular
	// expression for the whole argument; default: letters, digits and
	// . _ / : @ = + , - up to 200 characters) and may not start with "-"
	// unless AllowOptions, so they can't switch on a command's options
	// (--output=/etc/..., -e ...).
	ArgPattern   string `json:"arg_pattern,omitempty"`
	AllowOptions bool   `json:"allow_options,omitempty"`
	// Env lists environment variables passed through (NAME) or set
	// (NAME=value). Nothing else from the server's environment is passed,
	// so tools never see its API keys or secrets.
	Env []string `json:"env,omitempty"`

	argRe *regexp.Regexp
}

var defaultArgRe = regexp.MustCompile(`^[\p{L}\p{N}._/:@=+,\- ]{1,200}$`)

const maxShellArgs = 20

// checkArgs refuses model-chosen arguments that could change what the command does.
func (s *ShellTool) checkArgs(args []string) error {
	if len(args) > maxShellArgs {
		return fmt.Errorf("tool %s takes at most %d arguments", s.ToolName, maxShellArgs)
	}
	re := s.argRe
	if re == nil {
		re = defaultArgRe
	}
	for _, a := range args {
		if !s.AllowOptions && strings.HasPrefix(a, "-") {
			return fmt.Errorf("tool %s doesn't accept options (%q)", s.ToolName, a)
		}
		if !re.MatchString(a) {
			return fmt.Errorf("tool %s doesn't accept the argument %q", s.ToolName, a)
		}
	}
	return nil
}

// environ is the small environment a tool runs with.
func (s *ShellTool) environ() []string {
	env := []string{}
	for _, name := range []string{"PATH", "HOME", "LANG", "LC_ALL", "TZ"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	for _, e := range s.Env {
		if strings.Contains(e, "=") {
			env = append(env, e)
		} else if v, ok := os.LookupEnv(e); ok {
			env = append(env, e+"="+v)
		}
	}
	return env
}

const maxOutput = 1 << 20

func (s *ShellTool) Name() string        { return s.ToolName }
func (s *ShellTool) Description() string { return s.Desc }
func (s *ShellTool) InputSchema() map[string]any {
	if s.AllowArgs {
		return ArgsSchema("Extra arguments appended to `" + strings.Join(append([]string{s.Command}, s.Args...), " ") + "`")
	}
	return NoArgsSchema()
}

func (s *ShellTool) Run(ctx context.Context, args []string) (Result, error) {
	if len(args) > 0 && !s.AllowArgs {
		return Result{}, fmt.Errorf("tool %s does not accept arguments", s.ToolName)
	}
	if err := s.checkArgs(args); err != nil {
		return Result{}, err
	}
	timeout := 30 * time.Second
	if s.TimeoutSec > 0 {
		timeout = time.Duration(s.TimeoutSec) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	full := append(append([]string{}, s.Args...), args...)
	cmd := exec.CommandContext(ctx, s.Command, full...)
	cmd.Dir = s.Dir
	cmd.Env = s.environ()
	// Stdin stays nil (/dev/null) so children never read the server's stdio.
	var stdout, stderr capBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := Result{Output: stdout.String()}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return res, fmt.Errorf("%s timed out after %s", s.ToolName, timeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return res, fmt.Errorf("%s: %v", s.ToolName, err)
		}
		return res, fmt.Errorf("%s: %v: %s", s.ToolName, err, msg)
	}
	return res, nil
}

type capBuffer struct {
	strings.Builder
	truncated bool
}

func (c *capBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - c.Len(); room > 0 {
		if len(p) > room {
			c.Builder.Write(p[:room])
			c.truncated = true
		} else {
			c.Builder.Write(p)
		}
	} else {
		c.truncated = true
	}
	return len(p), nil
}

func (c *capBuffer) String() string {
	if c.truncated {
		return c.Builder.String() + "\n[output truncated]"
	}
	return c.Builder.String()
}

// LoadShellTools reads {"tools":[{...ShellTool...}]} from a JSON file and
// verifies each command exists on PATH.
func LoadShellTools(path string) ([]*ShellTool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Tools []*ShellTool `json:"tools"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, t := range cfg.Tools {
		if t.Command == "" {
			return nil, fmt.Errorf("%s: tool %q has no command", path, t.ToolName)
		}
		if _, err := exec.LookPath(t.Command); err != nil {
			return nil, fmt.Errorf("%s: tool %q: %w", path, t.ToolName, err)
		}
		if t.ArgPattern != "" {
			re, err := regexp.Compile("^(?:" + t.ArgPattern + ")$")
			if err != nil {
				return nil, fmt.Errorf("%s: tool %q: arg_pattern: %w", path, t.ToolName, err)
			}
			t.argRe = re
		}
	}
	return cfg.Tools, nil
}

// ---------------------------------------------------------------- jobs

type JobStatus string

const (
	JobRunning JobStatus = "running"
	JobDone    JobStatus = "done"
	JobFailed  JobStatus = "failed"
)

type Job struct {
	ID         string     `json:"job_id"`
	Tool       string     `json:"tool"`
	Status     JobStatus  `json:"status"`
	Output     string     `json:"output,omitempty"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// JobStore tracks async tool calls by UUID. Finished jobs are pruned after TTL.
type JobStore struct {
	mu   sync.Mutex
	jobs map[string]*Job
	TTL  time.Duration
}

func NewJobStore(ttl time.Duration) *JobStore {
	if ttl <= 0 {
		ttl = time.Hour
	}
	return &JobStore{jobs: map[string]*Job{}, TTL: ttl}
}

func (s *JobStore) Create(tool string) Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	j := &Job{ID: ids.New(), Tool: tool, Status: JobRunning, CreatedAt: time.Now().UTC()}
	s.jobs[j.ID] = j
	return *j
}

func (s *JobStore) Set(id string, res Result, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		return
	}
	now := time.Now().UTC()
	j.FinishedAt = &now
	j.Output = res.Output
	if err != nil {
		j.Status = JobFailed
		j.Error = err.Error()
	} else {
		j.Status = JobDone
	}
}

func (s *JobStore) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

func (s *JobStore) pruneLocked() {
	cutoff := time.Now().Add(-s.TTL)
	for id, j := range s.jobs {
		if j.FinishedAt != nil && j.FinishedAt.Before(cutoff) {
			delete(s.jobs, id)
		}
	}
}
