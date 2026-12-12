package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"mcpserver/internal/memory"
	"mcpserver/internal/tools"
)

// memoryTool gives a bot notes scoped to the current conversation (session
// "chat:<conversation id>"), so bots can't read other conversations' notes.
type memoryTool struct {
	name    string
	store   memory.Store
	session string
}

func isMemoryTool(name string) bool { return name == "memory_add" || name == "memory_search" }

func (m *memoryTool) Name() string { return m.name }

func (m *memoryTool) Description() string {
	if m.name == "memory_add" {
		return "Save a note for this conversation so you can look it up later."
	}
	return "Search the notes saved in this conversation. An empty query lists the most recent notes."
}

func (m *memoryTool) InputSchema() map[string]any {
	if m.name == "memory_add" {
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"content": map[string]any{"type": "string", "description": "The note to save"},
				"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
			"required": []string{"content"},
		}
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{"type": "string", "description": "What to look for"},
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
		},
	}
}

func (m *memoryTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	key := "query"
	if m.name == "memory_add" {
		key = "content"
	}
	raw, _ := json.Marshal(map[string]string{key: strings.Join(args, " ")})
	return m.RunJSON(ctx, raw)
}

func (m *memoryTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Content string   `json:"content"`
		Tags    []string `json:"tags"`
		Query   string   `json:"query"`
		Limit   int      `json:"limit"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return tools.Result{}, fmt.Errorf("invalid arguments: %v", err)
		}
	}
	if m.name == "memory_add" {
		item, err := m.store.AddMemory(ctx, m.session, memory.Item{Content: a.Content, Tags: a.Tags})
		if err != nil {
			return tools.Result{}, err
		}
		return tools.Result{Output: "Saved note " + item.ID}, nil
	}
	limit := a.Limit
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	items, err := m.store.Search(ctx, m.session, a.Query, nil, limit)
	if err != nil {
		return tools.Result{}, err
	}
	if len(items) == 0 {
		return tools.Result{Output: "No matching notes."}, nil
	}
	var sb strings.Builder
	for _, it := range items {
		fmt.Fprintf(&sb, "- %s", it.Content)
		if len(it.Tags) > 0 {
			fmt.Fprintf(&sb, " [%s]", strings.Join(it.Tags, ", "))
		}
		sb.WriteString("\n")
	}
	return tools.Result{Output: sb.String()}, nil
}
