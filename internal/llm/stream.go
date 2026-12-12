package llm

// Streaming: when a request has OnText, the answer is asked for as a stream
// and OnText is called with the text so far as it grows (so people can
// watch a reply being written). The ChatResponse at the end is the same as
// without streaming: the whole text, tool calls, token counts and the stop
// reason. A server that refuses to stream is asked again without, and isn't
// asked to stream again (until the server restarts).

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// noStream remembers servers that refused to stream: backend|url|model.
var noStream sync.Map

// streamRefused: a 4xx that blames streaming (or its options).
var streamRefusedRe = regexp.MustCompile(`(?i)stream`)

func streamRefused(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.Status >= 400 && he.Status < 500 && he.Status != 401 && he.Status != 403 && he.Status != 429 &&
		streamRefusedRe.MatchString(he.Body)
}

// tryStream streams when the request wants text as it comes and the server
// hasn't refused before. handled is false when the caller should make an
// ordinary request instead.
//
// When the server ignored "stream" and answered all at once, that answer is
// returned as plain, for the caller to read as an ordinary response (no
// second request).
func tryStream(key string, req ChatRequest, stream func() (ChatResponse, error)) (resp ChatResponse, handled bool, plain []byte, err error) {
	if req.OnText == nil {
		return ChatResponse{}, false, nil, nil
	}
	if _, refused := noStream.Load(key); refused {
		return ChatResponse{}, false, nil, nil
	}
	resp, err = stream()
	var ns *notStreamed
	switch {
	case errors.As(err, &ns):
		noStream.Store(key, true)
		return ChatResponse{}, false, ns.body, nil
	case err != nil && streamRefused(err):
		noStream.Store(key, true)
		return ChatResponse{}, false, nil, nil
	}
	return resp, true, nil, err
}

func copyBody(b map[string]any) map[string]any {
	out := make(map[string]any, len(b)+2)
	for k, v := range b {
		out[k] = v
	}
	return out
}

// postStream posts body and calls line for each line of the answer.
func postStream(ctx context.Context, client *http.Client, url string, headers map[string]string, in any, sse bool, line func([]byte) error) error {
	if client == nil {
		client = http.DefaultClient
	}
	payload, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/x-ndjson, application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		snippet := string(data)
		if len(snippet) > 500 {
			snippet = snippet[:500] + "..."
		}
		return &HTTPError{Status: resp.StatusCode, Body: snippet, RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	br := bufio.NewReaderSize(io.LimitReader(resp.Body, 64<<20), 64<<10)
	if sse || strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		// JSON where events should be: it answered all at once.
		if peek, _ := br.Peek(512); strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") || bytes.HasPrefix(bytes.TrimSpace(peek), []byte("{")) {
			data, err := io.ReadAll(io.LimitReader(br, 10<<20))
			if err != nil {
				return err
			}
			return &notStreamed{body: data}
		}
	}
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 64<<10), 8<<20) // a line can hold a whole tool call
	for sc.Scan() {
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		if err := line(b); err != nil {
			if errors.Is(err, errStreamDone) {
				return nil
			}
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return ctx.Err()
}

var errStreamDone = errors.New("done")

// notStreamed: the server ignored "stream" and sent one JSON answer.
type notStreamed struct{ body []byte }

func (*notStreamed) Error() string { return "the server doesn't stream" }

// sseData returns the payload of a server-sent "data:" line (nil for others).
func sseData(b []byte) []byte {
	if !bytes.HasPrefix(b, []byte("data:")) {
		return nil
	}
	return bytes.TrimSpace(b[5:])
}

// textSoFar collects streamed text and tells OnText, but not more often
// than every 50 ms (the end always gets through). It stops at a turn
// marker (turnend.go): ended is set, and the rest isn't kept.
type textSoFar struct {
	sb       strings.Builder
	fn       func(string)
	last     time.Time
	ended    bool
	speakers []string // others in a group conversation (ChatRequest.Speakers)
	others   bool     // ended because it started writing for one of them
	thinking string   // thinking written into the text (think.go), set by done
}

func (t *textSoFar) add(s string) {
	if s == "" || t.ended {
		return
	}
	t.sb.WriteString(s)
	if cut, found := cutAtTurnEnd(t.sb.String()); found {
		t.sb.Reset()
		t.sb.WriteString(cut)
		t.ended = true
		return
	}
	if cut, found := cutAtSpeaker(t.sb.String(), t.speakers); found {
		t.sb.Reset()
		t.sb.WriteString(cut)
		t.ended, t.others = true, true
		return
	}
	if time.Since(t.last) >= 50*time.Millisecond {
		t.last = time.Now()
		show := visibleWhileThinking(showable(t.sb.String()))
		if maybeSpeaker(show, t.speakers) { // hold back a line that may be "Name:"
			show = strings.TrimRight(show[:max(strings.LastIndexByte(show, '\n'), 0)], " \t\r\n")
		}
		t.fn(show)
	}
}

func (t *textSoFar) done() string {
	s, thinking := splitThink(t.sb.String())
	t.thinking = thinking
	if s != "" || thinking != "" {
		t.fn(s)
	}
	return s
}

// withThinking adds thinking found in the text to what the server sent apart.
func withThinking(apart string, t *textSoFar) string {
	if t.thinking == "" {
		return apart
	}
	return joinThought(apart, t.thinking)
}

// ---------------------------------------------------------------- ollama

func (o *Ollama) stream(ctx context.Context, body map[string]any, model string, onText func(string), speakers []string) (ChatResponse, error) {
	body["stream"] = true
	type fn struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	type chunk struct {
		Model   string `json:"model"`
		Message struct {
			Content   string `json:"content"`
			Thinking  string `json:"thinking"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Function fn     `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		Done            bool   `json:"done"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		EvalCount       int    `json:"eval_count"`
		Error           string `json:"error"`
	}
	text := &textSoFar{fn: onText, speakers: speakers}
	var thinking strings.Builder
	resp := ChatResponse{Model: model}
	url := strings.TrimRight(orStr(o.BaseURL, "http://localhost:11434"), "/") + "/api/chat"
	err := postStream(ctx, o.Client, url, nil, body, false, func(b []byte) error {
		var c chunk
		if err := json.Unmarshal(b, &c); err != nil {
			return fmt.Errorf("bad stream line: %w", err)
		}
		if c.Error != "" {
			return errors.New(c.Error)
		}
		text.add(c.Message.Content)
		if text.ended { // the model ran past its turn: stop it
			resp.StopReason, resp.RanOn, resp.WroteForOthers = "stop", !text.others, text.others
			return errStreamDone
		}
		thinking.WriteString(c.Message.Thinking)
		for _, tc := range c.Message.ToolCalls {
			resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: argsOrEmpty(tc.Function.Arguments)})
		}
		if c.Model != "" {
			resp.Model = c.Model
		}
		if c.Done {
			resp.StopReason, resp.InputTokens, resp.OutputTokens = c.DoneReason, c.PromptEvalCount, c.EvalCount
			return errStreamDone
		}
		return nil
	})
	if err != nil {
		return ChatResponse{}, fmt.Errorf("ollama: %w", err)
	}
	resp.Content = text.done()
	resp.Thinking = withThinking(thinking.String(), text)
	return resp, nil
}

// ---------------------------------------------------------------- openai

func (o *OpenAI) stream(ctx context.Context, body map[string]any, model string, headers map[string]string, onText func(string), speakers []string) (ChatResponse, error) {
	body["stream"] = true
	body["stream_options"] = map[string]any{"include_usage": true}
	type part struct {
		Index    int    `json:"index"`
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	type chunk struct {
		Model   string `json:"model"`
		Choices []struct {
			Delta struct {
				Content          *string `json:"content"`
				ReasoningContent string  `json:"reasoning_content"`
				Reasoning        string  `json:"reasoning"`
				ToolCalls        []part  `json:"tool_calls"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	text := &textSoFar{fn: onText, speakers: speakers}
	var thinking strings.Builder
	type pending struct {
		id, name string
		args     strings.Builder
	}
	calls := map[int]*pending{}
	resp := ChatResponse{Model: model}
	url := strings.TrimRight(orStr(o.BaseURL, "https://api.openai.com"), "/") + "/v1/chat/completions"
	err := postStream(ctx, o.Client, url, headers, body, true, func(b []byte) error {
		data := sseData(b)
		if data == nil {
			return nil // comments, event names
		}
		if string(data) == "[DONE]" {
			return errStreamDone
		}
		var c chunk
		if err := json.Unmarshal(data, &c); err != nil {
			return fmt.Errorf("bad stream line: %w", err)
		}
		if c.Error != nil {
			return errors.New(c.Error.Message)
		}
		if c.Model != "" {
			resp.Model = c.Model
		}
		if c.Usage != nil {
			resp.InputTokens, resp.OutputTokens = c.Usage.PromptTokens, c.Usage.CompletionTokens
		}
		for _, ch := range c.Choices {
			if ch.Delta.Content != nil {
				text.add(*ch.Delta.Content)
			}
			thinking.WriteString(orStr(ch.Delta.ReasoningContent, ch.Delta.Reasoning))
			for _, p := range ch.Delta.ToolCalls {
				pc := calls[p.Index]
				if pc == nil {
					pc = &pending{}
					calls[p.Index] = pc
				}
				if p.ID != "" {
					pc.id = p.ID
				}
				if p.Function.Name != "" {
					pc.name += p.Function.Name
				}
				pc.args.WriteString(p.Function.Arguments)
			}
			if ch.FinishReason != nil {
				resp.StopReason = *ch.FinishReason
			}
		}
		if text.ended { // the model ran past its turn: stop it
			resp.StopReason, resp.RanOn, resp.WroteForOthers = "stop", !text.others, text.others
			return errStreamDone
		}
		return nil
	})
	if err != nil {
		return ChatResponse{}, fmt.Errorf("openai: %w", err)
	}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		pc := calls[i]
		args := json.RawMessage(pc.args.String())
		if !json.Valid(args) {
			args, _ = json.Marshal(pc.args.String())
		}
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: pc.id, Name: pc.name, Arguments: argsOrEmpty(args)})
	}
	resp.Content = text.done()
	resp.Thinking = withThinking(thinking.String(), text)
	return resp, nil
}

// ---------------------------------------------------------------- anthropic

func (a *Anthropic) stream(ctx context.Context, body map[string]any, model string, headers map[string]string, onText func(string), speakers []string) (ChatResponse, error) {
	body["stream"] = true
	type event struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message struct {
			Model string `json:"model"`
			Usage struct {
				InputTokens int `json:"input_tokens"`
			} `json:"usage"`
		} `json:"message"`
		ContentBlock struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			PartialJSON string `json:"partial_json"`
			StopReason  string `json:"stop_reason"`
		} `json:"delta"`
		Usage struct {
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	text := &textSoFar{fn: onText, speakers: speakers}
	type tool struct {
		id, name string
		args     strings.Builder
	}
	tools := map[int]*tool{}
	var order []int
	resp := ChatResponse{Model: model}
	url := strings.TrimRight(orStr(a.BaseURL, "https://api.anthropic.com"), "/") + "/v1/messages"
	err := postStream(ctx, a.Client, url, headers, body, true, func(b []byte) error {
		data := sseData(b)
		if data == nil {
			return nil
		}
		var e event
		if err := json.Unmarshal(data, &e); err != nil {
			return fmt.Errorf("bad stream line: %w", err)
		}
		switch e.Type {
		case "message_start":
			resp.Model = orStr(e.Message.Model, resp.Model)
			resp.InputTokens = e.Message.Usage.InputTokens
		case "content_block_start":
			if e.ContentBlock.Type == "tool_use" {
				tools[e.Index] = &tool{id: e.ContentBlock.ID, name: e.ContentBlock.Name}
				order = append(order, e.Index)
			}
		case "content_block_delta":
			switch e.Delta.Type {
			case "text_delta":
				text.add(e.Delta.Text)
			case "input_json_delta":
				if t := tools[e.Index]; t != nil {
					t.args.WriteString(e.Delta.PartialJSON)
				}
			}
		case "message_delta":
			if e.Delta.StopReason != "" {
				resp.StopReason = e.Delta.StopReason
			}
			resp.OutputTokens = e.Usage.OutputTokens
		case "message_stop":
			return errStreamDone
		case "error":
			if e.Error.Type == "overloaded_error" {
				return &HTTPError{Status: 529, Body: e.Error.Message}
			}
			return errors.New(e.Error.Message)
		}
		return nil
	})
	if err != nil {
		return ChatResponse{}, fmt.Errorf("anthropic: %w", err)
	}
	for _, i := range order {
		t := tools[i]
		args := json.RawMessage(t.args.String())
		if len(bytes.TrimSpace(args)) == 0 {
			args = json.RawMessage(`{}`)
		} else if !json.Valid(args) {
			args, _ = json.Marshal(t.args.String())
		}
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: t.id, Name: t.name, Arguments: args})
	}
	resp.Content = text.done()
	resp.Thinking = withThinking(resp.Thinking, text)
	return resp, nil
}
