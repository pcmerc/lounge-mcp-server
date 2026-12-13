package web

// /v1/models and /v1/chat/completions: the Lounge's bots as OpenAI-style
// models, for agent frameworks and apps that speak that API. "model" is a
// bot's name; the reply is the bot's (its instructions, persona, skills,
// library and web search: chat/apicomplete.go). Needs a personal API token
// with the "bots" permission (apiaccess.go). Streaming is supported.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/ids"
	"mcpserver/internal/llm"
	"mcpserver/internal/mcp"
)

func openAIError(w http.ResponseWriter, status int, typ, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": msg, "type": typ, "code": nil}})
}

func (g *Gateway) handleOpenAIModels(w http.ResponseWriter, r *http.Request) {
	c, ok := g.apiAuth(w, r)
	if !ok {
		return
	}
	if !c.token.Can(chat.ScopeBots) {
		openAIError(w, http.StatusForbidden, "permission_error", "This token isn't allowed to use bots (it needs the \"bots\" permission).")
		return
	}
	res, e := g.callAs(r, c, "listBots", map[string]any{})
	if e != nil {
		openAIError(w, http.StatusInternalServerError, "server_error", e.Message)
		return
	}
	var got struct {
		Bots []chat.Bot `json:"bots"`
	}
	_ = json.Unmarshal(res, &got)
	data := []map[string]any{}
	for _, b := range got.Bots {
		data = append(data, map[string]any{"id": b.Name, "object": "model", "created": b.CreatedAt.Unix(), "owned_by": "lounge", "name": b.Label(), "description": b.Bio})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// chatContent: a message's content, a string or a list of parts.
type chatContent string

func (c *chatContent) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*c = chatContent(s)
		return nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &parts); err != nil {
		if string(b) == "null" {
			return nil
		}
		return err
	}
	var out []string
	for _, p := range parts {
		if p.Type == "text" || p.Type == "input_text" {
			out = append(out, p.Text)
		} else if p.Type != "" {
			out = append(out, "["+p.Type+" not supported here]")
		}
	}
	*c = chatContent(strings.Join(out, "\n"))
	return nil
}

func (g *Gateway) handleOpenAIChat(w http.ResponseWriter, r *http.Request) {
	c, ok := g.apiAuth(w, r)
	if !ok {
		return
	}
	if !c.token.Can(chat.ScopeBots) {
		openAIError(w, http.StatusForbidden, "permission_error", "This token isn't allowed to use bots (it needs the \"bots\" permission).")
		return
	}
	var req struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string      `json:"role"`
			Content chatContent `json:"content"`
			Name    string      `json:"name"`
		} `json:"messages"`
		Stream              bool     `json:"stream"`
		MaxTokens           int      `json:"max_tokens"`
		MaxCompletionTokens int      `json:"max_completion_tokens"`
		Temperature         *float64 `json:"temperature"`
		StreamOptions       struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		openAIError(w, http.StatusBadRequest, "invalid_request_error", "Invalid JSON: "+err.Error())
		return
	}
	if req.Model == "" || len(req.Messages) == 0 {
		openAIError(w, http.StatusBadRequest, "invalid_request_error", "model (a bot's name, see /v1/models) and messages are required.")
		return
	}
	if len(req.Messages) > 500 {
		openAIError(w, http.StatusBadRequest, "invalid_request_error", "Too many messages (500 at most).")
		return
	}
	if g.limitHit(c.user, "send") {
		w.Header().Set("Retry-After", "30")
		openAIError(w, http.StatusTooManyRequests, "rate_limit_error", "That's a lot in a short time. Wait a moment and try again.")
		return
	}
	msgs := make([]llm.ChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := llm.Role(m.Role)
		if role == "tool" || role == "function" {
			role = llm.RoleUser
		}
		msgs = append(msgs, llm.ChatMessage{Role: role, Content: string(m.Content)})
	}
	creq := chat.CompleteRequest{User: *c.user, Bot: req.Model, Messages: msgs, Temperature: req.Temperature, Key: c.token.ID,
		MaxTokens: max(req.MaxTokens, req.MaxCompletionTokens)}
	id := "chatcmpl-" + ids.New()
	created := time.Now().Unix()
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
	}
	ctx := chat.WithReuse(g.apiContext(r, c), "key:"+c.token.ID)              // an identical request from the same token, at temperature 0 (chat/reuse.go)
	if err := g.chat.UseAgentAllowance(ctx, c.user.ID, "model"); err != nil { // an agent's model budget (agents.go)
		g.agentNote(r, c, "v1_chat", "", mcp.NewError(codeTooMany, "%s", err.Error()))
		openAIError(w, http.StatusTooManyRequests, "rate_limit_error", capitalize(err.Error())+".")
		return
	}
	defer func() { g.agentNote(r, c, "v1_chat", "", nil) }()

	if !req.Stream {
		res, err := g.chat.Complete(ctx, creq)
		g.chat.AddAgentTokens(ctx, c.user.ID, res.InputTokens+res.OutputTokens)
		if err != nil {
			g.openAIFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "object": "chat.completion", "created": created, "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": res.Text}, "finish_reason": res.FinishReason}},
			"usage":   map[string]any{"prompt_tokens": res.InputTokens, "completion_tokens": res.OutputTokens, "total_tokens": res.InputTokens + res.OutputTokens}})
		return
	}

	fl, ok := w.(http.Flusher)
	if !ok {
		openAIError(w, http.StatusInternalServerError, "server_error", "Streaming isn't available here.")
		return
	}
	started := false
	start := func() {
		if started {
			return
		}
		started = true
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		send(w, chunk(map[string]any{"role": "assistant", "content": ""}, nil))
		fl.Flush()
	}
	sent := ""
	emit := func(soFar string) {
		if !strings.HasPrefix(soFar, sent) || len(soFar) == len(sent) {
			return // the text was tidied behind what's sent: wait for it to grow past it
		}
		start()
		send(w, chunk(map[string]any{"content": soFar[len(sent):]}, nil))
		fl.Flush()
		sent = soFar
	}
	creq.OnText = emit
	res, err := g.chat.Complete(ctx, creq)
	g.chat.AddAgentTokens(ctx, c.user.ID, res.InputTokens+res.OutputTokens)
	if err != nil {
		if !started {
			g.openAIFail(w, err)
			return
		}
		send(w, map[string]any{"error": map[string]any{"message": err.Error(), "type": "server_error"}})
		fmt.Fprint(w, "data: [DONE]\n\n")
		fl.Flush()
		return
	}
	start()
	if strings.HasPrefix(res.Text, sent) && len(res.Text) > len(sent) {
		send(w, chunk(map[string]any{"content": res.Text[len(sent):]}, nil))
	}
	send(w, chunk(map[string]any{}, res.FinishReason))
	if req.StreamOptions.IncludeUsage {
		send(w, map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": req.Model, "choices": []any{},
			"usage": map[string]any{"prompt_tokens": res.InputTokens, "completion_tokens": res.OutputTokens, "total_tokens": res.InputTokens + res.OutputTokens}})
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	fl.Flush()
}

func send(w http.ResponseWriter, v any) {
	data, _ := json.Marshal(v)
	fmt.Fprintf(w, "data: %s\n\n", data)
}

func (g *Gateway) openAIFail(w http.ResponseWriter, err error) {
	var ie *chat.InputError
	if errors.As(err, &ie) {
		status := http.StatusBadRequest
		if strings.HasPrefix(ie.Msg, "there's no bot") {
			status = http.StatusNotFound
		}
		openAIError(w, status, "invalid_request_error", ie.Msg)
		return
	}
	g.log.Printf("web: /v1/chat/completions: %v", err)
	openAIError(w, http.StatusBadGateway, "server_error", "The bot's model didn't answer: "+err.Error())
}
