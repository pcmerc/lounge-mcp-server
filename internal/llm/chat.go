package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// Multi-turn chat with tool calling. Every backend in this package implements
// both Model (single prompt) and ChatModel.

type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

type ToolDef struct {
	Name        string
	Description string
	Parameters  map[string]any // JSON Schema object
}

type ToolCall struct {
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Image is a picture attached to a user message, for vision models.
type Image struct {
	MIME string // image/jpeg, image/png, ...
	Data []byte
}

type ChatMessage struct {
	Role       Role
	Content    string
	Images     []Image    // user messages: pictures for vision models
	ToolCalls  []ToolCall // assistant messages that requested tools
	ToolCallID string     // tool messages: which call this answers
	ToolName   string     // tool messages: which tool produced it
	// CacheBreak marks the end of a part of the prompt that stays the same
	// from one request to the next, for providers that cache (cache.go).
	CacheBreak bool
	// CachePrefix (system messages): the first CachePrefix bytes of Content
	// stay the same from one request to the next and the rest doesn't;
	// providers that cache mark where that part ends.
	CachePrefix int
}

type ChatRequest struct {
	Model       string // backend-specific model id; empty = backend default
	Messages    []ChatMessage
	Tools       []ToolDef
	Temperature *float64
	MaxTokens   int
	// Extra fields for the request body (OpenAI-compatible backends only),
	// e.g. optillm's "optillm_approach".
	Extra map[string]any
	// OnText, if set, asks for the answer as a stream and is called with the
	// text so far as it grows (see stream.go). The response is the same.
	OnText func(soFar string)
	// Speakers: the other participants' names in a group conversation. The
	// reply ends where the model starts a line as one of them ("Sam: …").
	Speakers []string
	// Cache, if set, asks the provider to cache the start of the prompt,
	// up to the messages marked CacheBreak (cache.go).
	Cache *CacheOptions
}

type ChatResponse struct {
	Content   string
	ToolCalls []ToolCall
	Model     string
	// ToolsDropped is set when the model can't use tools, so the request was
	// sent without them.
	ToolsDropped bool
	// ImagesDropped is set when the model can't look at pictures, so they
	// were left out.
	ImagesDropped bool
	// Tokens the provider counted, for usage limits (0 when it doesn't say).
	// InputTokens is all of the prompt, cached parts included.
	InputTokens, OutputTokens int
	// CacheReadTokens: the part of InputTokens read from the provider's
	// cache (billed at a fraction of the input price); CacheWriteTokens: the
	// part written to it (billed at a little more).
	CacheReadTokens, CacheWriteTokens int
	// Thinking is the model's reasoning, when the provider returns it apart
	// from the answer (never shown; it helps explain an empty answer).
	Thinking string
	// RanOn: the model wrote past the end of its turn (an end-of-turn marker
	// as text) and the rest was cut off (turnend.go).
	RanOn bool `json:"-"`
	// WroteForOthers: the model went on to write lines for other
	// participants (see Speakers); they were cut off.
	WroteForOthers bool `json:"-"`
	// StopReason is why the model stopped, in the provider's words ("stop",
	// "length", "max_tokens", ...); "" when it doesn't say.
	StopReason string
}

// CutShort reports whether the model stopped because it ran out of tokens.
func (r ChatResponse) CutShort() bool {
	return r.StopReason == "length" || r.StopReason == "max_tokens"
}

type ChatModel interface {
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
}

// Unloader is a model server that can be told to drop a model from memory,
// so the next request loads it afresh. Requests already running on it
// finish first.
type Unloader interface {
	Unload(ctx context.Context, model string) error
}

// ---------------------------------------------------------------- echo

// Chat replies with the last user message. No tool calls.
func (Echo) Chat(_ context.Context, req ChatRequest) (ChatResponse, error) {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if m := req.Messages[i]; m.Role == RoleUser {
			out := "echo: " + m.Content
			if n := len(m.Images); n > 0 {
				out += fmt.Sprintf(" (saw %d picture(s))", n)
			}
			return ChatResponse{Content: out, Model: "echo"}, nil
		}
	}
	return ChatResponse{Content: "echo: (nothing to echo)", Model: "echo"}, nil
}

// ---------------------------------------------------------------- ollama

func (o *Ollama) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	key := "ollama|" + o.BaseURL + "|" + orStr(req.Model, o.Model)
	return withImageFallback(ctx, key, req, func(ctx context.Context, req ChatRequest) (ChatResponse, error) {
		return withToolFallback(ctx, key, req, o.chat)
	})
}

// Unload asks Ollama to drop the model now (keep_alive 0); Ollama waits for
// requests in progress, and the next one loads the model again.
func (o *Ollama) Unload(ctx context.Context, model string) error {
	body := map[string]any{"model": orStr(model, o.Model), "keep_alive": 0}
	url := strings.TrimRight(orStr(o.BaseURL, "http://localhost:11434"), "/") + "/api/generate"
	if err := postJSON(ctx, o.Client, url, nil, body, nil); err != nil {
		return fmt.Errorf("ollama: %w", err)
	}
	return nil
}

func (o *Ollama) chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	type fn struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	type call struct {
		ID       string `json:"id,omitempty"`
		Function fn     `json:"function"`
	}
	type msg struct {
		Role      string   `json:"role"`
		Content   string   `json:"content"`
		ToolCalls []call   `json:"tool_calls,omitempty"`
		ToolName  string   `json:"tool_name,omitempty"`
		Images    []string `json:"images,omitempty"`
		Thinking  string   `json:"thinking,omitempty"`
	}

	msgs := make([]msg, 0, len(req.Messages))
	for _, m := range joinSystem(req.Messages) {
		om := msg{Role: string(m.Role), Content: m.Content, ToolName: m.ToolName}
		for _, img := range m.Images {
			om.Images = append(om.Images, base64.StdEncoding.EncodeToString(img.Data))
		}
		for _, tc := range m.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, call{Function: fn{Name: tc.Name, Arguments: argsOrEmpty(tc.Arguments)}})
		}
		msgs = append(msgs, om)
	}
	model := orStr(req.Model, o.Model)
	body := map[string]any{"model": model, "messages": msgs, "stream": false}
	if tools := openAIStyleTools(req.Tools); tools != nil {
		body["tools"] = tools
	}
	opts := map[string]any{}
	if req.Temperature != nil {
		opts["temperature"] = *req.Temperature
	}
	if req.MaxTokens > 0 {
		opts["num_predict"] = req.MaxTokens
	}
	if o.NumCtx > 0 {
		opts["num_ctx"] = o.NumCtx
	}
	if len(opts) > 0 {
		body["options"] = opts
	}

	var out struct {
		Model           string `json:"model"`
		Message         msg    `json:"message"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		EvalCount       int    `json:"eval_count"`
	}
	resp0, ok, plain, err := tryStream("ollama|"+o.BaseURL+"|"+model, req, func() (ChatResponse, error) {
		return o.stream(ctx, copyBody(body), model, req.OnText, req.Speakers)
	})
	if ok {
		return resp0, err
	}
	url := strings.TrimRight(orStr(o.BaseURL, "http://localhost:11434"), "/") + "/api/chat"
	if err := postJSONOr(ctx, o.Client, url, nil, body, &out, plain); err != nil {
		return ChatResponse{}, fmt.Errorf("ollama: %w", err)
	}
	resp := ChatResponse{Content: out.Message.Content, Model: orStr(out.Model, model), InputTokens: out.PromptEvalCount, OutputTokens: out.EvalCount,
		Thinking: out.Message.Thinking, StopReason: out.DoneReason}
	resp.Content, resp.RanOn = cutAtTurnEnd(resp.Content)            // turnend.go
	if reply, thinking := splitThink(resp.Content); thinking != "" { // think.go
		resp.Content, resp.Thinking = reply, joinThought(resp.Thinking, thinking)
	}
	resp.Content, resp.WroteForOthers = cutAtSpeaker(resp.Content, req.Speakers)
	for _, tc := range out.Message.ToolCalls {
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: argsOrEmpty(tc.Function.Arguments)})
	}
	return resp, nil
}

// ---------------------------------------------------------------- openai

// Chat works with OpenAI and any OpenAI-compatible server (vLLM, llama.cpp
// server, LM Studio, Groq, ...), which is another way to run Llama models.
func (o *OpenAI) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	key := "openai|" + o.BaseURL + "|" + orStr(req.Model, o.Model)
	return withImageFallback(ctx, key, req, func(ctx context.Context, req ChatRequest) (ChatResponse, error) {
		return withToolFallback(ctx, key, req, func(ctx context.Context, req ChatRequest) (ChatResponse, error) {
			resp, err := o.chat(ctx, req)
			for range 2 { // an older model or server: ask again without what it refused
				switch {
				case sendsCacheMarks(o.BaseURL, key, req.Cache) && cacheMarksRefused(err):
					noCacheMarks.Store(key, true)
				case sendsCacheKey(o.BaseURL, key, req.Cache) && cacheKeyRefused(err):
					noCacheKey.Store(key, true)
				default:
					return resp, err
				}
				resp, err = o.chat(ctx, req)
			}
			return resp, err
		})
	})
}

// openAIUsage is the token count in a Chat Completions answer;
// prompt_tokens includes the cached ones.
type openAIUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"` // GPT-5.6 and later
	} `json:"prompt_tokens_details"`
}

func (o *OpenAI) chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	type fn struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	type call struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function fn     `json:"function"`
	}
	type msg struct {
		Role       string `json:"role"`
		Content    any    `json:"content"` // a string, a list of text/image parts, or null
		ToolCalls  []call `json:"tool_calls,omitempty"`
		ToolCallID string `json:"tool_call_id,omitempty"`
	}

	model := orStr(req.Model, o.Model)
	keyAt := "openai|" + o.BaseURL + "|" + model
	joined := joinSystem(req.Messages)
	var breaks map[int]bool
	if sendsCacheMarks(o.BaseURL, keyAt, req.Cache) {
		breaks = cacheBreaks(joined) // cache.go
	}
	marked := false
	msgs := make([]msg, 0, len(joined))
	for i, m := range joined {
		om := msg{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID}
		var parts []map[string]any
		if len(m.Images) > 0 {
			parts = []map[string]any{}
			if m.Content != "" {
				parts = append(parts, map[string]any{"type": "text", "text": m.Content})
			}
			for _, img := range m.Images {
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{
					"url": "data:" + img.MIME + ";base64," + base64.StdEncoding.EncodeToString(img.Data)}})
			}
			om.Content = parts
		}
		if p := openAIParts(m, breaks[i], parts); p != nil {
			om.Content, marked = p, true
		}
		for _, tc := range m.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, call{ID: tc.ID, Type: "function",
				Function: fn{Name: tc.Name, Arguments: string(argsOrEmpty(tc.Arguments))}})
		}
		if len(om.ToolCalls) > 0 && m.Content == "" {
			om.Content = nil
		}
		msgs = append(msgs, om)
	}
	body := map[string]any{"model": model, "messages": msgs}
	if marked {
		body["prompt_cache_options"] = map[string]any{"mode": "explicit"} // write the cache at the marks only
	}
	if tools := openAIStyleTools(req.Tools); tools != nil {
		body["tools"] = tools
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	for k, v := range req.Extra {
		if _, taken := body[k]; !taken {
			body[k] = v
		}
	}
	if sendsCacheKey(o.BaseURL, keyAt, req.Cache) {
		body["prompt_cache_key"] = req.Cache.Key
	}

	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content          *string `json:"content"`
				ToolCalls        []call  `json:"tool_calls"`
				ReasoningContent string  `json:"reasoning_content"` // vLLM, DeepSeek, llama.cpp
				Reasoning        string  `json:"reasoning"`         // Ollama, OpenRouter
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage openAIUsage `json:"usage"`
	}
	headers := map[string]string{"Authorization": "Bearer " + o.APIKey}
	resp0, ok, plain, err := tryStream("openai|"+o.BaseURL+"|"+model, req, func() (ChatResponse, error) {
		return o.stream(ctx, copyBody(body), model, headers, req.OnText, req.Speakers)
	})
	if ok {
		return resp0, err
	}
	url := strings.TrimRight(orStr(o.BaseURL, "https://api.openai.com"), "/") + "/v1/chat/completions"
	if err := postJSONOr(ctx, o.Client, url, headers, body, &out, plain); err != nil {
		return ChatResponse{}, fmt.Errorf("openai: %w", err)
	}
	if len(out.Choices) == 0 {
		return ChatResponse{}, fmt.Errorf("openai: empty response")
	}
	m := out.Choices[0].Message
	resp := ChatResponse{Model: orStr(out.Model, model), InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens,
		CacheReadTokens: out.Usage.PromptTokensDetails.CachedTokens, CacheWriteTokens: out.Usage.PromptTokensDetails.CacheWriteTokens,
		Thinking: orStr(m.ReasoningContent, m.Reasoning), StopReason: out.Choices[0].FinishReason}
	if m.Content != nil {
		resp.Content, resp.RanOn = cutAtTurnEnd(*m.Content)              // turnend.go
		if reply, thinking := splitThink(resp.Content); thinking != "" { // think.go
			resp.Content, resp.Thinking = reply, joinThought(resp.Thinking, thinking)
		}
		resp.Content, resp.WroteForOthers = cutAtSpeaker(resp.Content, req.Speakers)
	}
	for _, tc := range m.ToolCalls {
		args := json.RawMessage(tc.Function.Arguments)
		if !json.Valid(args) {
			// Pass malformed arguments through as a JSON string; the tool
			// will reject them and the model sees the error.
			args, _ = json.Marshal(tc.Function.Arguments)
		}
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: argsOrEmpty(args)})
	}
	return resp, nil
}

// ---------------------------------------------------------------- anthropic

func (a *Anthropic) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	type block map[string]any
	type msg struct {
		Role    string  `json:"role"`
		Content []block `json:"content"`
	}

	var system []block
	var msgs []msg
	breaks := map[int]bool{}
	if req.Cache != nil {
		breaks = cacheBreaks(req.Messages)
	}
	cacheTag := anthropicCache(req.Cache)
	push := func(role string, blocks ...block) {
		if len(blocks) == 0 {
			return
		}
		// The API wants alternating roles; merge consecutive same-role turns.
		if n := len(msgs); n > 0 && msgs[n-1].Role == role {
			msgs[n-1].Content = append(msgs[n-1].Content, blocks...)
			return
		}
		msgs = append(msgs, msg{Role: role, Content: blocks})
	}
	for i, m := range req.Messages {
		nMsgs, nBlocks := len(msgs), 0
		if nMsgs > 0 {
			nBlocks = len(msgs[nMsgs-1].Content)
		}
		switch m.Role {
		case RoleSystem:
			text := m.Content
			if p := m.CachePrefix; breaks[i] && p > 0 && p < len(text) {
				system = append(system, block{"type": "text", "text": text[:p], "cache_control": cacheTag})
				text = text[p:]
			}
			if text != "" {
				system = append(system, block{"type": "text", "text": text})
				if breaks[i] && m.CacheBreak {
					system[len(system)-1]["cache_control"] = cacheTag
				}
			}
			continue
		case RoleUser:
			var blocks []block
			for _, img := range m.Images {
				blocks = append(blocks, block{"type": "image", "source": map[string]string{
					"type": "base64", "media_type": img.MIME, "data": base64.StdEncoding.EncodeToString(img.Data)}})
			}
			if m.Content != "" {
				blocks = append(blocks, block{"type": "text", "text": m.Content})
			}
			push("user", blocks...)
		case RoleAssistant:
			var blocks []block
			if m.Content != "" {
				blocks = append(blocks, block{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				blocks = append(blocks, block{"type": "tool_use", "id": tc.ID, "name": tc.Name, "input": argsOrEmpty(tc.Arguments)})
			}
			push("assistant", blocks...)
		case RoleTool:
			push("user", block{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content})
		}
		// The cache mark goes on this message's last block, if it added one.
		if breaks[i] && len(msgs) > 0 {
			last := &msgs[len(msgs)-1]
			if len(msgs) > nMsgs || len(last.Content) > nBlocks {
				last.Content[len(last.Content)-1]["cache_control"] = cacheTag
			}
		}
	}
	if len(msgs) == 0 || msgs[0].Role != "user" {
		msgs = append([]msg{{Role: "user", Content: []block{{"type": "text", "text": "(conversation start)"}}}}, msgs...)
	}

	model := orStr(req.Model, a.Model)
	body := map[string]any{
		"model":      model,
		"max_tokens": orInt(req.MaxTokens, orInt(a.MaxTokens, 1024)),
		"messages":   msgs,
	}
	switch {
	case len(system) == 0:
	case req.Cache != nil:
		body["system"] = system // blocks, so a cache mark can end the fixed part
	default:
		var parts []string
		for _, b := range system {
			parts = append(parts, b["text"].(string))
		}
		body["system"] = strings.Join(parts, "\n\n")
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": schemaOrEmpty(t.Parameters)})
		}
		body["tools"] = tools
	}

	var out struct {
		Model   string `json:"model"`
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		StopReason string         `json:"stop_reason"`
		Usage      anthropicUsage `json:"usage"`
	}
	headers := map[string]string{"x-api-key": a.APIKey, "anthropic-version": "2023-06-01"}
	resp0, ok, plain, err := tryStream("anthropic|"+a.BaseURL+"|"+model, req, func() (ChatResponse, error) {
		return a.stream(ctx, copyBody(body), model, headers, req.OnText, req.Speakers)
	})
	if ok {
		return resp0, err
	}
	url := strings.TrimRight(orStr(a.BaseURL, "https://api.anthropic.com"), "/") + "/v1/messages"
	if err := postJSONOr(ctx, a.Client, url, headers, body, &out, plain); err != nil {
		return ChatResponse{}, fmt.Errorf("anthropic: %w", err)
	}
	resp := ChatResponse{Model: orStr(out.Model, model), OutputTokens: out.Usage.OutputTokens, StopReason: out.StopReason}
	out.Usage.into(&resp)
	var sb strings.Builder
	for _, c := range out.Content {
		switch c.Type {
		case "text":
			sb.WriteString(c.Text)
		case "tool_use":
			resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: c.ID, Name: c.Name, Arguments: argsOrEmpty(c.Input)})
		}
	}
	resp.Content = sb.String()
	return resp, nil
}

// anthropicUsage: input_tokens leaves out the cached parts, which are
// counted apart (and still billed, at their own prices).
type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func (u anthropicUsage) into(r *ChatResponse) {
	r.InputTokens = u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	r.CacheReadTokens, r.CacheWriteTokens = u.CacheReadInputTokens, u.CacheCreationInputTokens
}

// ---------------------------------------------------------------- helpers

func openAIStyleTools(defs []ToolDef) []map[string]any {
	if len(defs) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(defs))
	for _, t := range defs {
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  schemaOrEmpty(t.Parameters),
			},
		})
	}
	return out
}

func schemaOrEmpty(s map[string]any) map[string]any {
	if s == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return s
}

func argsOrEmpty(a json.RawMessage) json.RawMessage {
	if len(a) == 0 || string(a) == "null" {
		return json.RawMessage(`{}`)
	}
	return a
}

// ---------------------------------------------------------------- models without tools

// Many local models (role-play fine-tunes like MLewd, older Llama 2 and
// Mistral builds) have no tool-calling template, and Ollama rejects any
// request that offers them tools with HTTP 400 "... does not support tools".
// OpenAI-compatible servers do the same in their own words. Rather than fail
// the reply, ask again without tools and remember not to offer tools to that
// model again (until the server restarts).
var noTools sync.Map // backend|url|model -> true

var toolsRefusedRe = regexp.MustCompile(`(?i)does not support tools|tools? (?:are|is) not supported|not support(?:ed)? (?:for )?(?:tool|function)|tool choice requires|enable-auto-tool-choice|unsupported (?:parameter|field)\W+tools`)

func toolsRefused(err error) bool { return err != nil && toolsRefusedRe.MatchString(err.Error()) }

// Text-only models refuse pictures in their own words ("missing data required
// for image input", "does not support images/vision"). As with tools, ask
// again without them and remember for that model.
var noImages sync.Map

var imagesRefusedRe = regexp.MustCompile(`(?i)image input|does not support (?:images?|vision|multimodal)|not support(?:ed)? (?:image|vision)|vision is not|multimodal (?:is )?not|image_url.*not supported|unsupported content type.*image|cannot read image|no vision`)

func hasImages(req ChatRequest) bool {
	for _, m := range req.Messages {
		if len(m.Images) > 0 {
			return true
		}
	}
	return false
}

func withoutImages(req ChatRequest) ChatRequest {
	msgs := make([]ChatMessage, len(req.Messages))
	for i, m := range req.Messages {
		m.Images = nil
		msgs[i] = m
	}
	req.Messages = msgs
	return req
}

func withImageFallback(ctx context.Context, key string, req ChatRequest, call func(context.Context, ChatRequest) (ChatResponse, error)) (ChatResponse, error) {
	if !hasImages(req) {
		return call(ctx, req)
	}
	if _, known := noImages.Load(key); known {
		resp, err := call(ctx, withoutImages(req))
		resp.ImagesDropped = true
		return resp, err
	}
	resp, err := call(ctx, req)
	if err == nil || !imagesRefusedRe.MatchString(err.Error()) {
		return resp, err
	}
	noImages.Store(key, true)
	resp, err = call(ctx, withoutImages(req))
	resp.ImagesDropped = true
	return resp, err
}

func withToolFallback(ctx context.Context, key string, req ChatRequest, call func(context.Context, ChatRequest) (ChatResponse, error)) (ChatResponse, error) {
	if len(req.Tools) > 0 {
		if _, known := noTools.Load(key); known {
			req.Tools = nil
			resp, err := call(ctx, req)
			resp.ToolsDropped = true
			return resp, err
		}
	}
	resp, err := call(ctx, req)
	if len(req.Tools) == 0 || !toolsRefused(err) {
		return resp, err
	}
	noTools.Store(key, true)
	req.Tools = nil
	resp, err = call(ctx, req)
	resp.ToolsDropped = true
	return resp, err
}

// SupportsTools reports false once a backend has refused tools for a model.
func SupportsTools(backend, baseURL, model string) bool {
	_, refused := noTools.Load(backend + "|" + baseURL + "|" + model)
	return !refused
}
