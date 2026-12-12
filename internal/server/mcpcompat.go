package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"mcpserver/internal/mcp"
	"mcpserver/internal/memory"
	"mcpserver/internal/tools"
)

// Standard MCP methods (initialize, tools/*, prompts/*), mapped onto the same
// prompt store, tool registry and memory used by the article-style methods.

var supportedProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

func (s *Server) handleInitialize(_ context.Context, req mcp.Request) (any, *mcp.Error) {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	version := supportedProtocolVersions[0]
	for _, v := range supportedProtocolVersions {
		if v == p.ProtocolVersion {
			version = v
		}
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools":   map[string]any{"listChanged": false},
			"prompts": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{"name": s.name, "version": s.version},
		"instructions": "Tools run registered functions and allowlisted commands. " +
			"memory_add / memory_search store and retrieve notes per session_id. " +
			"Prompts are templates from the server's prompts directory.",
	}, nil
}

func (s *Server) handlePing(context.Context, mcp.Request) (any, *mcp.Error) {
	return struct{}{}, nil
}

// nativeTools are exposed to MCP clients with structured schemas, in addition
// to everything in the tool registry.
var nativeTools = map[string]map[string]any{
	"memory_add": {
		"description": "Save a note to session memory so it can be searched later.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"content":    map[string]any{"type": "string", "description": "Text to remember"},
				"session_id": map[string]any{"type": "string", "description": "Session to store under (default: \"default\")"},
				"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
			"required": []string{"content"},
		},
	},
	"memory_search": {
		"description": "Search session memory by similarity. Empty query returns the most recent items.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":      map[string]any{"type": "string"},
				"session_id": map[string]any{"type": "string", "description": "Session to search (default: \"default\")"},
				"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Only items with all of these tags"},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			},
		},
	},
}

func (s *Server) handleMCPToolsList(context.Context, mcp.Request) (any, *mcp.Error) {
	list := []map[string]any{}
	for _, t := range s.tools.List() {
		desc, schema := tools.Describe(t)
		list = append(list, map[string]any{"name": t.Name(), "description": desc, "inputSchema": schema})
	}
	for _, name := range []string{"memory_add", "memory_search"} {
		def := nativeTools[name]
		list = append(list, map[string]any{"name": name, "description": def["description"], "inputSchema": def["inputSchema"]})
	}
	return map[string]any{"tools": list}, nil
}

func (s *Server) handleMCPToolsCall(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}

	if _, native := nativeTools[p.Name]; native {
		return s.callNativeTool(ctx, p.Name, p.Arguments)
	}

	t, ok := s.tools.Get(p.Name)
	if !ok {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "unknown tool %q", p.Name)
	}
	args, err := tools.DecodeArgs(p.Arguments)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "%v", err)
	}
	res, err := tools.RunSafe(ctx, t, args)
	if err != nil {
		// Per MCP, execution failures are results with isError so the model can see them.
		text := err.Error()
		if res.Output != "" {
			text = res.Output + "\n" + text
		}
		return toolResult(text, true), nil
	}
	return toolResult(res.Output, false), nil
}

func (s *Server) callNativeTool(ctx context.Context, name string, raw json.RawMessage) (any, *mcp.Error) {
	var a struct {
		Content   string   `json:"content"`
		SessionID string   `json:"session_id"`
		Query     string   `json:"query"`
		Tags      []string `json:"tags"`
		Limit     int      `json:"limit"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, mcp.NewError(mcp.CodeInvalidParams, "invalid arguments: %v", err)
		}
	}
	if a.SessionID == "" {
		a.SessionID = "default"
	}
	switch name {
	case "memory_add":
		item, err := s.memory.AddMemory(ctx, a.SessionID, memory.Item{Content: a.Content, Tags: a.Tags})
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		return toolResult(fmt.Sprintf("Saved memory %s to session %q.", item.ID, a.SessionID), false), nil
	case "memory_search":
		items, err := s.memory.Search(ctx, a.SessionID, a.Query, a.Tags, a.Limit)
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		if len(items) == 0 {
			return toolResult("No matching memories.", false), nil
		}
		b, _ := json.MarshalIndent(items, "", "  ")
		return toolResult(string(b), false), nil
	}
	return nil, mcp.NewError(mcp.CodeInvalidParams, "unknown tool %q", name)
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}

func (s *Server) handleMCPPromptsList(context.Context, mcp.Request) (any, *mcp.Error) {
	list, err := s.prompts.List()
	if err != nil {
		s.log.Printf("list prompts: %v", err)
	}
	out := []map[string]any{}
	for _, p := range list {
		args := []map[string]any{}
		for _, v := range p.Vars {
			args = append(args, map[string]any{"name": v, "required": v == "input"})
		}
		out = append(out, map[string]any{"name": p.Name, "description": p.Description, "arguments": args})
	}
	return map[string]any{"prompts": out}, nil
}

// prompts/get renders the template (no LLM call) and returns it as a user
// message for the client's own model to answer.
func (s *Server) handleMCPPromptsGet(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	var p struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	tmpl, err := s.prompts.Load(p.Name)
	if err != nil {
		return nil, promptErr(err)
	}
	data := map[string]any{}
	for k, v := range p.Arguments {
		data[k] = v
	}
	var mem []memory.Item
	if sid := p.Arguments["session_id"]; sid != "" {
		mem, _ = s.memory.Search(ctx, sid, p.Arguments["input"], nil, 5)
		data["session_id"] = sid
	}
	data["memory"] = mem
	text, err := tmpl.Render(data)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "%v", err)
	}
	return map[string]any{
		"description": tmpl.Description,
		"messages": []map[string]any{{
			"role":    "user",
			"content": map[string]any{"type": "text", "text": strings.TrimSpace(text)},
		}},
	}, nil
}
