package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeAPI returns canned JSON and records each request body.
func fakeAPI(t *testing.T, path string, responses ...string) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			t.Errorf("path = %s, want %s", r.URL.Path, path)
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Errorf("bad request JSON: %v", err)
		}
		bodies = append(bodies, m)
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, responses[min(n, len(responses)-1)]); err != nil {
			t.Errorf("io.WriteString: %v", err)
		}
		n++
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

var weatherTool = []ToolDef{{Name: "weather", Description: "Get weather", Parameters: map[string]any{
	"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}}}}

// toolRoundTrip runs: user asks -> model calls tool -> we send result -> model answers.
func toolRoundTrip(t *testing.T, cm ChatModel) (first, second ChatResponse) {
	t.Helper()
	ctx := context.Background()
	msgs := []ChatMessage{
		{Role: RoleSystem, Content: "be nice"},
		{Role: RoleUser, Content: "weather in Paris?"},
	}
	first, err := cm.Chat(ctx, ChatRequest{Messages: msgs, Tools: weatherTool})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.ToolCalls) != 1 || first.ToolCalls[0].Name != "weather" {
		t.Fatalf("expected a weather tool call, got %+v", first)
	}
	var args map[string]string
	if err := json.Unmarshal(first.ToolCalls[0].Arguments, &args); err != nil || args["city"] != "Paris" {
		t.Fatalf("arguments = %s", first.ToolCalls[0].Arguments)
	}
	tc := first.ToolCalls[0]
	if tc.ID == "" {
		tc.ID = "call_x"
	}
	msgs = append(msgs,
		ChatMessage{Role: RoleAssistant, ToolCalls: []ToolCall{tc}},
		ChatMessage{Role: RoleTool, Content: "sunny", ToolCallID: tc.ID, ToolName: "weather"})
	second, err = cm.Chat(ctx, ChatRequest{Messages: msgs, Tools: weatherTool})
	if err != nil {
		t.Fatal(err)
	}
	if second.Content != "It's sunny." {
		t.Fatalf("final = %+v", second)
	}
	return first, second
}

func TestOllamaChatWire(t *testing.T) {
	srv, bodies := fakeAPI(t, "/api/chat",
		`{"model":"llama3.1:8b","message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"weather","arguments":{"city":"Paris"}}}]}}`,
		`{"model":"llama3.1:8b","message":{"role":"assistant","content":"It's sunny."}}`)
	toolRoundTrip(t, &Ollama{BaseURL: srv.URL, Model: "llama3.1:8b"})

	req := (*bodies)[1]
	if req["stream"] != false || req["model"] != "llama3.1:8b" {
		t.Errorf("request header fields: %v", req)
	}
	tools := req["tools"].([]any)
	if fn := tools[0].(map[string]any)["function"].(map[string]any); fn["name"] != "weather" {
		t.Errorf("tools = %v", tools)
	}
	msgs := req["messages"].([]any)
	asst := msgs[2].(map[string]any)
	args := asst["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)["arguments"]
	if _, isObject := args.(map[string]any); !isObject {
		t.Errorf("ollama wants tool arguments as an object, got %T", args)
	}
	if tm := msgs[3].(map[string]any); tm["role"] != "tool" || tm["content"] != "sunny" || tm["tool_name"] != "weather" {
		t.Errorf("tool message = %v", tm)
	}
}

func TestOpenAIChatWire(t *testing.T) {
	srv, bodies := fakeAPI(t, "/v1/chat/completions",
		`{"model":"gpt","choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"weather","arguments":"{\"city\":\"Paris\"}"}}]}}]}`,
		`{"model":"gpt","choices":[{"message":{"content":"It's sunny."}}]}`)
	first, _ := toolRoundTrip(t, &OpenAI{BaseURL: srv.URL, Model: "gpt", APIKey: "k"})
	if first.ToolCalls[0].ID != "call_1" {
		t.Errorf("id = %q", first.ToolCalls[0].ID)
	}
	msgs := (*bodies)[1]["messages"].([]any)
	asst := msgs[2].(map[string]any)
	if asst["content"] != nil {
		t.Errorf("assistant tool-call message content should be null, got %v", asst["content"])
	}
	call := asst["tool_calls"].([]any)[0].(map[string]any)
	if call["id"] != "call_1" || call["function"].(map[string]any)["arguments"] != `{"city":"Paris"}` {
		t.Errorf("assistant tool call = %v", call)
	}
	if tm := msgs[3].(map[string]any); tm["role"] != "tool" || tm["tool_call_id"] != "call_1" {
		t.Errorf("tool message = %v", tm)
	}
}

func TestAnthropicChatWire(t *testing.T) {
	srv, bodies := fakeAPI(t, "/v1/messages",
		`{"model":"claude","content":[{"type":"text","text":"Let me check."},{"type":"tool_use","id":"toolu_1","name":"weather","input":{"city":"Paris"}}]}`,
		`{"model":"claude","content":[{"type":"text","text":"It's sunny."}]}`)
	first, _ := toolRoundTrip(t, &Anthropic{BaseURL: srv.URL, Model: "claude", APIKey: "k"})
	if first.Content != "Let me check." || first.ToolCalls[0].ID != "toolu_1" {
		t.Errorf("first = %+v", first)
	}
	req := (*bodies)[1]
	if req["system"] != "be nice" {
		t.Errorf("system = %v", req["system"])
	}
	if tl := req["tools"].([]any)[0].(map[string]any); tl["input_schema"] == nil {
		t.Errorf("tools need input_schema: %v", tl)
	}
	msgs := req["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("want user, assistant(tool_use), user(tool_result); got %d messages: %v", len(msgs), msgs)
	}
	use := msgs[1].(map[string]any)["content"].([]any)[0].(map[string]any)
	res := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if use["type"] != "tool_use" || use["id"] != "toolu_1" || res["type"] != "tool_result" || res["tool_use_id"] != "toolu_1" {
		t.Errorf("tool_use/tool_result pairing: %v / %v", use, res)
	}
}

func TestAnthropicMergesAndStartsWithUser(t *testing.T) {
	srv, bodies := fakeAPI(t, "/v1/messages", `{"content":[{"type":"text","text":"ok"}]}`)
	a := &Anthropic{BaseURL: srv.URL, Model: "m", APIKey: "k"}
	_, err := a.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{
		{Role: RoleAssistant, Content: "I spoke first"},
		{Role: RoleUser, Content: "Ann: hi"},
		{Role: RoleUser, Content: "Bo: hello"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := (*bodies)[0]["messages"].([]any)
	var roles []string
	for _, m := range msgs {
		roles = append(roles, m.(map[string]any)["role"].(string))
	}
	if strings.Join(roles, ",") != "user,assistant,user" {
		t.Errorf("roles = %v", roles)
	}
	if n := len(msgs[2].(map[string]any)["content"].([]any)); n != 2 {
		t.Errorf("consecutive user turns should merge into 2 blocks, got %d", n)
	}
}

func TestOllamaUnloadAndEmptyDetails(t *testing.T) {
	srv, bodies := fakeAPI(t, "/api/generate", `{"model":"moe","response":"","done":true,"done_reason":"unload"}`)
	o := &Ollama{BaseURL: srv.URL, Model: "moe"}
	if err := o.Unload(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if b := (*bodies)[0]; b["model"] != "moe" || b["keep_alive"] != float64(0) {
		t.Errorf("unload body: %v", b)
	}

	chat, _ := fakeAPI(t, "/api/chat", `{"model":"moe","message":{"role":"assistant","content":"","thinking":"let me see"},"done_reason":"length","eval_count":512}`)
	resp, err := (&Ollama{BaseURL: chat.URL, Model: "moe"}).Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}})
	if err != nil || resp.Thinking != "let me see" || !resp.CutShort() || resp.OutputTokens != 512 {
		t.Errorf("chat: %+v %v", resp, err)
	}
}

func TestOllamaContextLength(t *testing.T) {
	srv, bodies := fakeAPI(t, "/api/chat", `{"model":"m","message":{"role":"assistant","content":"hi"},"done_reason":"stop"}`)
	if _, err := (&Ollama{BaseURL: srv.URL, Model: "m", NumCtx: 8192}).Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if opts, _ := (*bodies)[len(*bodies)-1]["options"].(map[string]any); opts["num_ctx"] != float64(8192) {
		t.Fatalf("options %v", (*bodies)[len(*bodies)-1]["options"])
	}
}

func TestFromEnvOllamaOnlyWhenAsked(t *testing.T) {
	t.Setenv("OLLAMA_HOST", "")
	t.Setenv("MCP_OLLAMA", "")
	if m, _ := FromEnv(); m["ollama"] != nil {
		t.Fatal("ollama without OLLAMA_HOST")
	}
	if m, _ := FromEnv(true); m["ollama"] == nil {
		t.Fatal("-ollama didn't add it")
	}
	t.Setenv("MCP_OLLAMA", "1")
	if m, _ := FromEnv(); m["ollama"] == nil {
		t.Fatal("MCP_OLLAMA=1 didn't add it")
	}
	t.Setenv("MCP_OLLAMA", "")
	t.Setenv("OLLAMA_HOST", "http://gpu:11434")
	if m, _ := FromEnv(); m["ollama"] == nil || m["ollama"].(*Ollama).BaseURL != "http://gpu:11434" {
		t.Fatal("OLLAMA_HOST didn't add it")
	}
}
