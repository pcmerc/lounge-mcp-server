package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// streamServer answers path with lines (if the request asks to stream) or
// with plain (if not), and records each request body.
func streamServer(t *testing.T, path string, lines []string, plain string) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Errorf("json.Unmarshal: %v", err)
		}
		bodies = append(bodies, m)
		if m["stream"] != true {
			if _, err := io.WriteString(w, plain); err != nil {
				t.Errorf("io.WriteString: %v", err)
			}
			return
		}
		fl := w.(http.Flusher)
		for _, l := range lines {
			fmt.Fprintln(w, l)
			fl.Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func collect() (func(string), *[]string) {
	var seen []string
	return func(s string) { seen = append(seen, s) }, &seen
}

func TestOllamaStream(t *testing.T) {
	srv, bodies := streamServer(t, "/api/chat", []string{
		`{"model":"qwen","message":{"role":"assistant","content":"","thinking":"hmm"},"done":false}`,
		`{"model":"qwen","message":{"role":"assistant","content":"Hel"},"done":false}`,
		`{"model":"qwen","message":{"role":"assistant","content":"lo!"},"done":false}`,
		`{"model":"qwen","message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"clock","arguments":{"tz":"UTC"}}}]},"done":false}`,
		`{"model":"qwen","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":12,"eval_count":5}`,
	}, "")
	on, seen := collect()
	resp, err := (&Ollama{BaseURL: srv.URL, Model: "qwen"}).Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}, OnText: on})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "Hello!" || resp.Thinking != "hmm" || resp.InputTokens != 12 || resp.OutputTokens != 5 || resp.StopReason != "stop" ||
		len(resp.ToolCalls) != 1 || string(resp.ToolCalls[0].Arguments) != `{"tz":"UTC"}` {
		t.Fatalf("resp: %+v", resp)
	}
	if len(*seen) == 0 || (*seen)[len(*seen)-1] != "Hello!" || (*bodies)[0]["stream"] != true {
		t.Fatalf("text so far: %q", *seen)
	}
	// Without OnText, no streaming.
	srv2, bodies2 := streamServer(t, "/api/chat", nil, `{"model":"qwen","message":{"role":"assistant","content":"plain"},"done":true}`)
	if r, _ := (&Ollama{BaseURL: srv2.URL}).Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}}); r.Content != "plain" || (*bodies2)[0]["stream"] != false {
		t.Fatalf("plain: %+v", r)
	}
}

func TestOpenAIStream(t *testing.T) {
	srv, bodies := streamServer(t, "/v1/chat/completions", []string{
		`data: {"model":"gpt","choices":[{"delta":{"role":"assistant","content":""}}]}`,
		``,
		`data: {"model":"gpt","choices":[{"delta":{"content":"Hi "}}]}`,
		`: keep-alive`,
		`data: {"model":"gpt","choices":[{"delta":{"content":"there"}}]}`,
		`data: {"model":"gpt","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"clock","arguments":"{\"tz\""}}]}}]}`,
		`data: {"model":"gpt","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":":\"UTC\"}"}}]}}]}`,
		`data: {"model":"gpt","choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: {"model":"gpt","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3}}`,
		`data: [DONE]`,
	}, "")
	on, seen := collect()
	resp, err := (&OpenAI{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), ChatRequest{Model: "gpt", Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}, OnText: on})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "Hi there" || resp.StopReason != "tool_calls" || resp.InputTokens != 7 || resp.OutputTokens != 3 ||
		len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "c1" || string(resp.ToolCalls[0].Arguments) != `{"tz":"UTC"}` {
		t.Fatalf("resp: %+v", resp)
	}
	if (*seen)[len(*seen)-1] != "Hi there" || (*bodies)[0]["stream_options"] == nil {
		t.Fatalf("seen %q body %v", *seen, (*bodies)[0])
	}
}

// A server that won't stream is asked again without, and not asked to
// stream again.
func TestStreamRefused(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		if m["stream"] == true {
			w.WriteHeader(400)
			if _, err := io.WriteString(w, `{"error":{"message":"Unrecognized request argument supplied: stream_options"}}`); err != nil {
				t.Errorf("io.WriteString: %v", err)
			}
			return
		}
		if _, err := io.WriteString(w, `{"model":"old","choices":[{"message":{"content":"fine"},"finish_reason":"stop"}]}`); err != nil {
			t.Errorf("io.WriteString: %v", err)
		}
	}))
	defer srv.Close()
	o := &OpenAI{BaseURL: srv.URL}
	on, seen := collect()
	for i := 0; i < 2; i++ {
		resp, err := o.Chat(context.Background(), ChatRequest{Model: "old", Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}, OnText: on})
		if err != nil || resp.Content != "fine" {
			t.Fatalf("%d: %+v %v", i, resp, err)
		}
	}
	if calls != 3 || len(*seen) != 0 {
		t.Errorf("calls %d (want 3: refused, plain, plain), seen %q", calls, *seen)
	}
}

func TestAnthropicStream(t *testing.T) {
	ev := func(typ, data string) []string { return []string{"event: " + typ, "data: " + data, ""} }
	var lines []string
	for _, l := range [][]string{
		ev("message_start", `{"type":"message_start","message":{"model":"claude-x","usage":{"input_tokens":20}}}`),
		ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Let me "}}`),
		ev("ping", `{"type":"ping"}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"check."}}`),
		ev("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu1","name":"clock","input":{}}}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"tz\":"}}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"UTC\"}"}}`),
		ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}`),
		ev("message_stop", `{"type":"message_stop"}`),
	} {
		lines = append(lines, l...)
	}
	srv, _ := streamServer(t, "/v1/messages", lines, "")
	on, seen := collect()
	resp, err := (&Anthropic{BaseURL: srv.URL, APIKey: "k", Model: "claude-x"}).Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "time?"}}, OnText: on})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "Let me check." || resp.StopReason != "tool_use" || resp.InputTokens != 20 || resp.OutputTokens != 9 ||
		len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "tu1" || string(resp.ToolCalls[0].Arguments) != `{"tz":"UTC"}` {
		t.Fatalf("resp: %+v", resp)
	}
	if !strings.HasPrefix((*seen)[0], "Let me") {
		t.Errorf("seen %q", *seen)
	}
}

// A server that ignores "stream" and answers at once is read as it is,
// without asking twice.
func TestStreamIgnored(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if _, err := io.WriteString(w, `{"model":"m","choices":[{"message":{"content":"all at once"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`); err != nil {
			t.Errorf("io.WriteString: %v", err)
		}
	}))
	defer srv.Close()
	on, _ := collect()
	resp, err := (&OpenAI{BaseURL: srv.URL}).Chat(context.Background(), ChatRequest{Model: "m2", Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}, OnText: on})
	if err != nil || resp.Content != "all at once" || resp.OutputTokens != 4 || calls != 1 {
		t.Fatalf("%+v %v, %d calls", resp, err, calls)
	}
}
