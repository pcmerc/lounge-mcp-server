package server

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"mcpserver/internal/mcp"
	"mcpserver/internal/memory"
	"mcpserver/internal/prompts"
	"mcpserver/internal/tools"
)

// ---------------------------------------------------------------- runPrompt

type runPromptParams struct {
	Prompt      string         `json:"prompt"`
	Input       string         `json:"input"`
	Vars        map[string]any `json:"vars"`
	SessionID   string         `json:"session_id"`
	Model       string         `json:"model"`
	MemoryQuery string         `json:"memory_query"`
	MemoryLimit int            `json:"memory_limit"`
	NoMemory    bool           `json:"no_memory"`
	Remember    *bool          `json:"remember"`
	DryRun      bool           `json:"dry_run"`
}

// Params that control runPrompt rather than feeding the template.
var controlKeys = map[string]bool{
	"prompt": true, "vars": true, "session_id": true, "model": true,
	"memory_query": true, "memory_limit": true, "no_memory": true,
	"remember": true, "dry_run": true, "memory": true,
}

func (s *Server) handleRunPrompt(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	var p runPromptParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if p.Prompt == "" {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "prompt is required")
	}
	tmpl, err := s.prompts.Load(p.Prompt)
	if err != nil {
		return nil, promptErr(err)
	}

	data := extractTemplateVars(req.Params)
	for k, v := range p.Vars {
		data[k] = v
	}

	var mem []memory.Item
	if p.SessionID != "" && !p.NoMemory {
		limit := p.MemoryLimit
		if limit <= 0 {
			limit = 5
		}
		query := p.MemoryQuery
		if query == "" {
			query = p.Input
		}
		if mem, err = s.memory.Search(ctx, p.SessionID, query, nil, limit); err != nil {
			return nil, mcp.NewError(mcp.CodeInternal, "memory search: %v", err)
		}
		if len(mem) == 0 {
			if mem, err = s.memory.Recent(ctx, p.SessionID, limit); err != nil {
				return nil, mcp.NewError(mcp.CodeInternal, "memory: %v", err)
			}
		}
	}
	data["memory"] = mem
	data["session_id"] = p.SessionID

	content, err := tmpl.Render(data)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "%v", err)
	}
	if p.DryRun {
		return map[string]any{"prompt": p.Prompt, "rendered": content, "memory_used": len(mem)}, nil
	}

	modelName, rerr := s.resolveModel(p.SessionID, p.Model)
	if rerr != nil {
		return nil, rerr
	}
	output, err := s.models[modelName].Complete(ctx, content)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeModelFailed, "model %s: %v", modelName, err)
	}

	if p.SessionID != "" && (p.Remember == nil || *p.Remember) {
		if strings.TrimSpace(p.Input) != "" {
			if _, err := s.memory.AddMemory(ctx, p.SessionID, memory.Item{
				Content: p.Input, Tags: []string{"input", p.Prompt},
			}); err != nil {
				s.log.Printf("remember input: %v", err)
			}
		}
		if _, err := s.memory.AddMemory(ctx, p.SessionID, memory.Item{
			Content: output, Tags: []string{"output", p.Prompt},
			Metadata: map[string]string{"model": modelName},
		}); err != nil {
			s.log.Printf("remember output: %v", err)
		}
	}

	return map[string]any{
		"prompt":      p.Prompt,
		"model":       modelName,
		"output":      output,
		"memory_used": len(mem),
	}, nil
}

// extractTemplateVars lets callers put template variables at the top level of
// params, as in the article's {"prompt":"summarize","input":"..."} example.
func extractTemplateVars(raw json.RawMessage) map[string]any {
	data := map[string]any{}
	_ = json.Unmarshal(raw, &data)
	for k := range data {
		if controlKeys[k] {
			delete(data, k)
		}
	}
	return data
}

// resolveModel picks the model for a call: explicit > session > default.
// An explicit model with a session ID becomes that session's model.
func (s *Server) resolveModel(sessionID, name string) (string, *mcp.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name != "" {
		if _, ok := s.models[name]; !ok {
			return "", mcp.NewError(mcp.CodeInvalidParams, "unknown model %q (available: %s)",
				name, strings.Join(s.modelNames(), ", "))
		}
		if sessionID != "" {
			s.sessionModels[sessionID] = name
		}
		return name, nil
	}
	if m, ok := s.sessionModels[sessionID]; ok && sessionID != "" {
		return m, nil
	}
	return s.defaultModel, nil
}

func (s *Server) modelNames() []string {
	names := make([]string, 0, len(s.models))
	for n := range s.models {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func promptErr(err error) *mcp.Error {
	switch {
	case errors.Is(err, prompts.ErrNotFound):
		return mcp.NewError(mcp.CodeNotFound, "%v", err)
	case errors.Is(err, prompts.ErrInvalidName):
		return mcp.NewError(mcp.CodeInvalidParams, "%v", err)
	default:
		return mcp.NewError(mcp.CodeInternal, "%v", err)
	}
}

// ---------------------------------------------------------------- tools

type callToolParams struct {
	Tool string   `json:"tool"`
	Args []string `json:"args"`
}

func (s *Server) lookupTool(req mcp.Request) (tools.Tool, []string, *mcp.Error) {
	var p callToolParams
	if e := bind(req, &p); e != nil {
		return nil, nil, e
	}
	if p.Tool == "" {
		return nil, nil, mcp.NewError(mcp.CodeInvalidParams, "tool is required")
	}
	t, ok := s.tools.Get(p.Tool)
	if !ok {
		return nil, nil, mcp.NewError(mcp.CodeNotFound, "unknown tool %q", p.Tool)
	}
	return t, p.Args, nil
}

func (s *Server) handleCallTool(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	t, args, e := s.lookupTool(req)
	if e != nil {
		return nil, e
	}
	res, err := tools.RunSafe(ctx, t, args)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeToolFailed, "%v", err).WithData(map[string]any{"output": res.Output})
	}
	return map[string]any{"tool": t.Name(), "output": res.Output}, nil
}

func (s *Server) handleCallToolAsync(_ context.Context, req mcp.Request) (any, *mcp.Error) {
	t, args, e := s.lookupTool(req)
	if e != nil {
		return nil, e
	}
	job := s.jobs.Create(t.Name())
	go func() {
		// Detached from the request context: the job outlives the request.
		ctx, cancel := context.WithTimeout(context.Background(), s.asyncTimeout)
		defer cancel()
		res, err := tools.RunSafe(ctx, t, args)
		s.jobs.Set(job.ID, res, err)
	}()
	return job, nil
}

func (s *Server) handleGetToolResult(_ context.Context, req mcp.Request) (any, *mcp.Error) {
	var p struct {
		JobID string `json:"job_id"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	job, ok := s.jobs.Get(p.JobID)
	if !ok {
		return nil, mcp.NewError(mcp.CodeNotFound, "unknown job %q", p.JobID)
	}
	return job, nil
}

func (s *Server) handleListTools(context.Context, mcp.Request) (any, *mcp.Error) {
	list := []map[string]any{}
	for _, t := range s.tools.List() {
		desc, schema := tools.Describe(t)
		list = append(list, map[string]any{"name": t.Name(), "description": desc, "input_schema": schema})
	}
	return map[string]any{"tools": list}, nil
}

// ---------------------------------------------------------------- memory

type memoryParams struct {
	SessionID string            `json:"session_id"`
	Query     string            `json:"query"`
	Tags      []string          `json:"tags"`
	Limit     int               `json:"limit"`
	Content   string            `json:"content"`
	Metadata  map[string]string `json:"metadata"`
}

func (s *Server) bindMemory(req mcp.Request) (memoryParams, *mcp.Error) {
	var p memoryParams
	if e := bind(req, &p); e != nil {
		return p, e
	}
	if p.SessionID == "" {
		return p, mcp.NewError(mcp.CodeInvalidParams, "session_id is required")
	}
	return p, nil
}

func (s *Server) handleGetMemory(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	p, e := s.bindMemory(req)
	if e != nil {
		return nil, e
	}
	items, err := s.memory.Search(ctx, p.SessionID, "", p.Tags, p.Limit)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return map[string]any{"session_id": p.SessionID, "items": items}, nil
}

func (s *Server) handleSearchMemory(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	p, e := s.bindMemory(req)
	if e != nil {
		return nil, e
	}
	items, err := s.memory.Search(ctx, p.SessionID, p.Query, p.Tags, p.Limit)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return map[string]any{"session_id": p.SessionID, "query": p.Query, "items": items}, nil
}

func (s *Server) handleAddMemory(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	p, e := s.bindMemory(req)
	if e != nil {
		return nil, e
	}
	item, err := s.memory.AddMemory(ctx, p.SessionID, memory.Item{
		Content: p.Content, Tags: p.Tags, Metadata: p.Metadata,
	})
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "%v", err)
	}
	return item, nil
}

// ---------------------------------------------------------------- listing

func (s *Server) handleListPrompts(context.Context, mcp.Request) (any, *mcp.Error) {
	list, err := s.prompts.List()
	if err != nil {
		s.log.Printf("list prompts: %v", err)
	}
	out := []map[string]any{}
	for _, p := range list {
		out = append(out, map[string]any{"name": p.Name, "description": p.Description, "vars": p.Vars})
	}
	return map[string]any{"prompts": out}, nil
}

func (s *Server) handleListModels(context.Context, mcp.Request) (any, *mcp.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{"default": s.defaultModel, "models": s.modelNames()}, nil
}
