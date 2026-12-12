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

// The fixed start of the system prompt, the end of the history and the
// newest message carry cache marks; usage counts the cached parts in.
func TestAnthropicCacheMarks(t *testing.T) {
	srv, bodies := fakeAPI(t, "/v1/messages",
		`{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":5,"output_tokens":2,"cache_creation_input_tokens":100,"cache_read_input_tokens":900}}`)
	a := &Anthropic{BaseURL: srv.URL, Model: "m", APIKey: "k"}
	sys := "You are kai." + "\n\nRecalled: older things."
	resp, err := a.Chat(context.Background(), ChatRequest{Cache: &CacheOptions{Long: true}, Messages: []ChatMessage{
		{Role: RoleSystem, Content: sys, CachePrefix: len("You are kai.")},
		{Role: RoleUser, Content: "Ann: hi"},
		{Role: RoleAssistant, Content: "hello", CacheBreak: true},
		{Role: RoleUser, Content: "background"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.InputTokens != 1005 || resp.CacheReadTokens != 900 || resp.CacheWriteTokens != 100 || resp.OutputTokens != 2 {
		t.Errorf("usage: %+v", resp)
	}
	b := (*bodies)[0]
	system := b["system"].([]any)
	if len(system) != 2 {
		t.Fatalf("system: %v", system)
	}
	first, second := system[0].(map[string]any), system[1].(map[string]any)
	if first["text"] != "You are kai." || second["text"] != "\n\nRecalled: older things." || second["cache_control"] != nil {
		t.Errorf("system blocks: %v", system)
	}
	if cc, _ := first["cache_control"].(map[string]any); cc["type"] != "ephemeral" || cc["ttl"] != "1h" {
		t.Errorf("cache_control: %v", first["cache_control"])
	}
	msgs := b["messages"].([]any)
	asst := msgs[1].(map[string]any)["content"].([]any)
	if asst[len(asst)-1].(map[string]any)["cache_control"] == nil {
		t.Errorf("the history's end isn't marked: %v", msgs)
	}
	if strings.Count(asJSON(t, b), "cache_control") != 2 {
		t.Errorf("marks: %s", asJSON(t, b))
	}
}

// Without CacheOptions the request is as before: one system string, no marks.
func TestAnthropicNoCache(t *testing.T) {
	srv, bodies := fakeAPI(t, "/v1/messages", `{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":5}}`)
	a := &Anthropic{BaseURL: srv.URL, Model: "m", APIKey: "k"}
	if _, err := a.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{
		{Role: RoleSystem, Content: "be nice", CachePrefix: 3, CacheBreak: true},
		{Role: RoleUser, Content: "hi", CacheBreak: true},
	}}); err != nil {
		t.Fatal(err)
	}
	b := (*bodies)[0]
	if b["system"] != "be nice" || strings.Contains(asJSON(t, b), "cache_control") {
		t.Errorf("body: %s", asJSON(t, b))
	}
}

// At most four marks: the first ones and the newest.
func TestCacheBreaksCapped(t *testing.T) {
	msgs := []ChatMessage{{Role: RoleSystem, Content: "abcdef", CachePrefix: 3, CacheBreak: true}}
	for range 5 {
		msgs = append(msgs, ChatMessage{Role: RoleUser, Content: "x", CacheBreak: true})
	}
	got := cacheBreaks(msgs)
	if len(got) != 3 || !got[0] || !got[1] || !got[5] || got[2] {
		t.Errorf("breaks: %v", got) // the system message takes two of the four
	}
}

func TestAnthropicStreamCacheUsage(t *testing.T) {
	ev := func(typ, data string) []string { return []string{"event: " + typ, "data: " + data, ""} }
	var lines []string
	for _, l := range [][]string{
		ev("message_start", `{"type":"message_start","message":{"model":"m","usage":{"input_tokens":3,"cache_read_input_tokens":40,"cache_creation_input_tokens":7}}}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`),
		ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`),
		ev("message_stop", `{"type":"message_stop"}`),
	} {
		lines = append(lines, l...)
	}
	srv, _ := streamServer(t, "/v1/messages", lines, "")
	on, _ := collect()
	resp, err := (&Anthropic{BaseURL: srv.URL, APIKey: "k", Model: "m"}).Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}, OnText: on})
	if err != nil {
		t.Fatal(err)
	}
	if resp.InputTokens != 50 || resp.CacheReadTokens != 40 || resp.CacheWriteTokens != 7 {
		t.Errorf("usage: %+v", resp)
	}
}

// OpenAI: system parts become one message (local servers take one), the
// cached share is read, and the cache key goes to OpenAI's own API only.
func TestOpenAICache(t *testing.T) {
	srv, bodies := fakeAPI(t, "/v1/chat/completions",
		`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2000,"completion_tokens":3,"prompt_tokens_details":{"cached_tokens":1536,"cache_write_tokens":400}}}`)
	o := &OpenAI{BaseURL: srv.URL, Model: "m"}
	resp, err := o.Chat(context.Background(), ChatRequest{Cache: &CacheOptions{Key: "lounge-abc"}, Messages: []ChatMessage{
		{Role: RoleSystem, Content: "fixed", CachePrefix: 5},
		{Role: RoleSystem, Content: "more"},
		{Role: RoleUser, Content: "hi"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.InputTokens != 2000 || resp.CacheReadTokens != 1536 || resp.CacheWriteTokens != 400 {
		t.Errorf("usage: %+v", resp)
	}
	b := (*bodies)[0]
	msgs := b["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["content"] != "fixed\n\nmore" {
		t.Errorf("messages: %v", msgs)
	}
	if _, sent := b["prompt_cache_key"]; sent {
		t.Error("the cache key went to a server that isn't OpenAI's")
	}
	for _, c := range []struct {
		base string
		want bool
	}{{"", true}, {"https://api.openai.com", true}, {"https://API.OpenAI.com", true}, {"https://openrouter.ai/api", false}, {"http://192.168.1.20:1234", false}} {
		if got := sendsCacheKey(c.base, "t|"+c.base, &CacheOptions{Key: "k"}); got != c.want {
			t.Errorf("sendsCacheKey(%q) = %v", c.base, got)
		}
	}
	if sendsCacheKey("", "t|none", &CacheOptions{}) || sendsCacheKey("", "t|nil", nil) {
		t.Error("no key, nothing to send")
	}
}

func TestOllamaJoinsSystem(t *testing.T) {
	srv, bodies := fakeAPI(t, "/api/chat", `{"message":{"role":"assistant","content":"ok"},"done":true}`)
	if _, err := (&Ollama{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), ChatRequest{Messages: []ChatMessage{
		{Role: RoleSystem, Content: "a"}, {Role: RoleSystem, Content: ""}, {Role: RoleSystem, Content: "b"}, {Role: RoleUser, Content: "hi"},
	}}); err != nil {
		t.Fatal(err)
	}
	msgs := (*bodies)[0]["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["content"] != "a\n\nb" {
		t.Errorf("messages: %v", msgs)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// OpenAI's own API gets explicit cache marks (GPT-5.6 and later): the
// system prompt's fixed part and the marked messages, in explicit mode.
// A model that refuses them is asked again without, and remembered.
func TestOpenAICacheMarks(t *testing.T) {
	old := openAIHost
	openAIHost = "127.0.0.1"
	t.Cleanup(func() { openAIHost = old })
	var bodies []map[string]any
	refuse := 1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		bodies = append(bodies, m)
		if _, marked := m["prompt_cache_options"]; marked && strings.Contains(m["model"].(string), "old") && refuse > 0 {
			refuse--
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Unsupported parameter: 'prompt_cache_options' is not supported with this model.","type":"invalid_request_error"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3000,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":2048,"cache_write_tokens":512}}}`)
	}))
	t.Cleanup(srv.Close)
	req := func(model string) ChatRequest {
		return ChatRequest{Model: model, Cache: &CacheOptions{Key: "lounge-k"}, Messages: []ChatMessage{
			{Role: RoleSystem, Content: "fixed part" + "\n\nrecall", CachePrefix: len("fixed part")},
			{Role: RoleUser, Content: "hi"},
			{Role: RoleAssistant, Content: "hello", CacheBreak: true},
			{Role: RoleUser, Content: "background"},
		}}
	}
	o := &OpenAI{BaseURL: srv.URL}
	resp, err := o.Chat(context.Background(), req("gpt-5.6"))
	if err != nil || resp.CacheWriteTokens != 512 || resp.CacheReadTokens != 2048 {
		t.Fatalf("%+v %v", resp, err)
	}
	b := bodies[0]
	if opts, _ := b["prompt_cache_options"].(map[string]any); opts["mode"] != "explicit" || b["prompt_cache_key"] != "lounge-k" {
		t.Fatalf("options: %s", asJSON(t, b))
	}
	msgs := b["messages"].([]any)
	sys := msgs[0].(map[string]any)["content"].([]any)
	if len(sys) != 2 || sys[0].(map[string]any)["text"] != "fixed part" || sys[0].(map[string]any)["prompt_cache_breakpoint"] == nil || sys[1].(map[string]any)["prompt_cache_breakpoint"] != nil {
		t.Fatalf("system parts: %v", sys)
	}
	if _, isString := msgs[1].(map[string]any)["content"].(string); !isString {
		t.Errorf("an unmarked message became parts: %v", msgs[1])
	}
	asst := msgs[2].(map[string]any)["content"].([]any)
	if asst[0].(map[string]any)["prompt_cache_breakpoint"] == nil || strings.Count(asJSON(t, b), "prompt_cache_breakpoint") != 2 {
		t.Fatalf("marks: %s", asJSON(t, b))
	}

	// An older model refuses them: asked again without, and not asked with them again.
	bodies = nil
	if _, err := o.Chat(context.Background(), req("gpt-old")); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Chat(context.Background(), req("gpt-old")); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 3 { // refused, again without, then without at once
		t.Fatalf("requests: %d", len(bodies))
	}
	for _, b := range bodies[1:] {
		if _, marked := b["prompt_cache_options"]; marked || strings.Contains(asJSON(t, b), "prompt_cache_breakpoint") {
			t.Fatalf("marks sent again: %s", asJSON(t, b))
		}
		if b["prompt_cache_key"] != "lounge-k" {
			t.Errorf("the key went with the marks: %s", asJSON(t, b))
		}
		if b["messages"].([]any)[0].(map[string]any)["content"] != "fixed part\n\nrecall" {
			t.Errorf("system: %v", b["messages"])
		}
	}
	// Compatible servers never get them.
	openAIHost = "api.openai.com"
	bodies = nil
	if _, err := o.Chat(context.Background(), req("gpt-5.6")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asJSON(t, bodies[0]), "prompt_cache") {
		t.Errorf("sent to a compatible server: %s", asJSON(t, bodies[0]))
	}
}
