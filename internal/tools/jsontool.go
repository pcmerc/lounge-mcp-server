package tools

import (
	"context"
	"encoding/json"
	"fmt"
)

// JSONTool is implemented by tools that take structured JSON arguments rather
// than a list of positional strings.
type JSONTool interface {
	RunJSON(ctx context.Context, args json.RawMessage) (Result, error)
}

// Invoke runs a tool with JSON arguments as sent by an LLM or MCP client.
// JSONTools receive them as-is; other tools get DecodeArgs(raw).
func Invoke(ctx context.Context, t Tool, raw json.RawMessage) (res Result, err error) {
	if jt, ok := t.(JSONTool); ok {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("tool %s panicked: %v", t.Name(), r)
			}
		}()
		return jt.RunJSON(ctx, raw)
	}
	args, err := DecodeArgs(raw)
	if err != nil {
		return Result{}, err
	}
	return RunSafe(ctx, t, args)
}

// DecodeArgs accepts {"args": [...]}, the schema positional tools advertise.
// Non-string items are stringified; a bare string becomes one arg.
func DecodeArgs(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var obj struct {
		Args json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("arguments must be an object: %v", err)
	}
	if len(obj.Args) == 0 || string(obj.Args) == "null" {
		return nil, nil
	}
	var single string
	if err := json.Unmarshal(obj.Args, &single); err == nil {
		return []string{single}, nil
	}
	var items []any
	if err := json.Unmarshal(obj.Args, &items); err != nil {
		return nil, fmt.Errorf("args must be an array of strings")
	}
	out := make([]string, len(items))
	for i, it := range items {
		if str, ok := it.(string); ok {
			out[i] = str
		} else {
			b, _ := json.Marshal(it)
			out[i] = string(b)
		}
	}
	return out, nil
}
