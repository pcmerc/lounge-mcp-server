package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mcpserver"
	"mcpserver/internal/llm"
	"mcpserver/internal/mcp"
	"mcpserver/internal/memory"
	"mcpserver/internal/prompts"
	"mcpserver/internal/tools"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	reg := tools.NewRegistry()
	for _, tl := range tools.Builtins() {
		if err := reg.Register(tl); err != nil {
			t.Fatal(err)
		}
	}
	_ = reg.Register(&tools.FuncTool{
		ToolName: "slow",
		Fn: func(ctx context.Context, _ []string) (string, error) {
			select {
			case <-time.After(50 * time.Millisecond):
				return "finished", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		},
	})
	_ = reg.Register(&tools.FuncTool{
		ToolName: "boom",
		Fn:       func(context.Context, []string) (string, error) { panic("kaboom") },
	})
	mem, _ := memory.NewInMemory(nil, "")
	s, err := New(Config{
		Prompts:      prompts.NewStore(mcpserver.DefaultPrompts()),
		Tools:        reg,
		Memory:       mem,
		Models:       map[string]llm.Model{"echo": llm.Echo{}},
		DefaultModel: "echo",
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func call(t *testing.T, s *Server, method string, params any) *mcp.Response {
	t.Helper()
	raw, _ := json.Marshal(params)
	resp := s.Dispatch(context.Background(), mcp.Request{ID: json.RawMessage(`"t1"`), Method: method, Params: raw})
	if resp == nil {
		t.Fatalf("%s: nil response", method)
	}
	return resp
}

func result(t *testing.T, r *mcp.Response) map[string]any {
	t.Helper()
	if r.Error != nil {
		t.Fatalf("unexpected error: %+v", r.Error)
	}
	b, _ := json.Marshal(r.Result)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func TestRunPromptArticleStyle(t *testing.T) {
	s := newTestServer(t)
	r := result(t, call(t, s, "runPrompt", map[string]any{
		"prompt": "summarize", "input": "This is a long passage...", "style": "terse",
	}))
	out := r["output"].(string)
	if !strings.Contains(out, "This is a long passage...") || !strings.Contains(out, "Style: terse") {
		t.Fatalf("rendered output missing vars:\n%s", out)
	}
	if strings.Contains(out, "<no value>") {
		t.Fatalf("missing var leaked: %s", out)
	}
	if r["model"] != "echo" {
		t.Fatalf("model = %v", r["model"])
	}
}

func TestRunPromptUsesSessionMemory(t *testing.T) {
	s := newTestServer(t)
	result(t, call(t, s, "addMemory", map[string]any{
		"session_id": "s1", "content": "The deploy window is Thursday at 3pm Pacific.", "tags": []string{"ops"},
	}))
	result(t, call(t, s, "addMemory", map[string]any{
		"session_id": "s1", "content": "Favorite color is green.",
	}))
	r := result(t, call(t, s, "runPrompt", map[string]any{
		"prompt": "answer_question", "input": "When is the deploy window?", "session_id": "s1", "memory_limit": 1,
	}))
	out := r["output"].(string)
	if !strings.Contains(out, "Thursday at 3pm") || strings.Contains(out, "green") {
		t.Fatalf("expected only the deploy note in context:\n%s", out)
	}
	// runPrompt remembers input + output by default.
	got := result(t, call(t, s, "getMemory", map[string]any{"session_id": "s1", "tags": []string{"input"}}))
	if n := len(got["items"].([]any)); n != 1 {
		t.Fatalf("expected 1 remembered input, got %d", n)
	}
}

func TestSearchMemoryRanking(t *testing.T) {
	s := newTestServer(t)
	for _, c := range []string{"postgres connection pool settings", "lunch order for friday", "postgres vacuum schedule"} {
		result(t, call(t, s, "addMemory", map[string]any{"session_id": "s", "content": c}))
	}
	r := result(t, call(t, s, "searchMemory", map[string]any{"session_id": "s", "query": "postgres pool"}))
	items := r["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 hits, got %d", len(items))
	}
	if first := items[0].(map[string]any)["content"]; first != "postgres connection pool settings" {
		t.Fatalf("wrong top hit: %v", first)
	}
}

func TestModelSwitching(t *testing.T) {
	s := newTestServer(t)
	resp := call(t, s, "runPrompt", map[string]any{"prompt": "summarize", "input": "x", "model": "nope"})
	if resp.Error == nil || resp.Error.Code != mcp.CodeInvalidParams {
		t.Fatalf("expected invalid params for unknown model, got %+v", resp.Error)
	}
}

func TestCallToolSyncAndAsync(t *testing.T) {
	s := newTestServer(t)
	r := result(t, call(t, s, "callTool", map[string]any{"tool": "echo", "args": []string{"hello", "world"}}))
	if r["output"] != "hello world" {
		t.Fatalf("echo = %v", r["output"])
	}

	job := result(t, call(t, s, "callToolAsync", map[string]any{"tool": "slow"}))
	id := job["job_id"].(string)
	if job["status"] != "running" {
		t.Fatalf("status = %v", job["status"])
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		j := result(t, call(t, s, "getToolResult", map[string]any{"job_id": id}))
		if j["status"] == "done" {
			if j["output"] != "finished" {
				t.Fatalf("output = %v", j["output"])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("async job never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestToolPanicIsContained(t *testing.T) {
	s := newTestServer(t)
	resp := call(t, s, "callTool", map[string]any{"tool": "boom"})
	if resp.Error == nil || resp.Error.Code != mcp.CodeToolFailed {
		t.Fatalf("expected tool failure, got %+v", resp)
	}
}

func TestMCPHandshakeOverStdio(t *testing.T) {
	s := newTestServer(t)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"word_count","arguments":{"args":["one two three"]}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_add","arguments":{"content":"remember the milk"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"prompts/get","params":{"name":"summarize","arguments":{"input":"hello"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"bogus"}`,
		`not json`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"current_time","arguments":{"args":["Not/AZone"]}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := s.ServeStdio(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	byID := map[string]mcp.Response{}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 8 { // 7 requests + 1 parse error; the notification gets no reply
		t.Fatalf("expected 8 responses, got %d:\n%s", len(lines), out.String())
	}
	for _, l := range lines {
		var r mcp.Response
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("bad line %q: %v", l, err)
		}
		byID[string(r.ID)] = r
	}

	init := result(t, ptr(byID["1"]))
	if init["protocolVersion"] != "2025-06-18" {
		t.Fatalf("protocolVersion = %v", init["protocolVersion"])
	}
	toolsList := result(t, ptr(byID["2"]))["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range toolsList {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"echo", "word_count", "memory_add", "memory_search"} {
		if !names[want] {
			t.Errorf("tools/list missing %s", want)
		}
	}
	wc := result(t, ptr(byID["3"]))
	if text := wc["content"].([]any)[0].(map[string]any)["text"].(string); !strings.Contains(text, "words: 3") {
		t.Errorf("word_count text = %q", text)
	}
	if byID["6"].Error == nil || byID["6"].Error.Code != mcp.CodeMethodNotFound {
		t.Errorf("bogus method: %+v", byID["6"])
	}
	if byID["null"].Error == nil || byID["null"].Error.Code != mcp.CodeParseError {
		t.Errorf("parse error: %+v", byID["null"])
	}
	if tz := result(t, ptr(byID["7"])); tz["isError"] != true {
		t.Errorf("bad tz should be isError result: %v", tz)
	}
}

func TestHTTP(t *testing.T) {
	s := newTestServer(t)
	ts := httptest.NewServer(s.HTTPHandler())
	defer ts.Close()

	body := `{"id":"req-001","method":"runPrompt","params":{"prompt":"summarize","input":"This is a long passage..."}}`
	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var r mcp.Response
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if resp.StatusCode != 200 || r.Error != nil || string(r.ID) != `"req-001"` {
		t.Fatalf("status %d resp %+v", resp.StatusCode, r)
	}

	notif, _ := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if notif.StatusCode != http.StatusAccepted {
		t.Fatalf("notification status = %d", notif.StatusCode)
	}
}

func ptr(r mcp.Response) *mcp.Response { return &r }
