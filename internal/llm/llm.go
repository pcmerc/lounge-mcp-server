// Package llm abstracts completion backends behind one small interface so the
// model can be switched per call or per session.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Model is the single abstraction the server depends on.
type Model interface {
	Complete(ctx context.Context, prompt string) (string, error)
}

// Echo returns the rendered prompt unchanged. Useful for testing templates
// and for running the server with no API keys.
type Echo struct{}

func (Echo) Complete(_ context.Context, prompt string) (string, error) { return prompt, nil }

// Anthropic calls the Claude Messages API.
type Anthropic struct {
	APIKey    string
	Model     string
	BaseURL   string
	MaxTokens int
	Client    *http.Client
}

func (a *Anthropic) Complete(ctx context.Context, prompt string) (string, error) {
	body := map[string]any{
		"model":      a.Model,
		"max_tokens": orInt(a.MaxTokens, 1024),
		"messages":   []map[string]any{{"role": "user", "content": prompt}},
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	headers := map[string]string{
		"x-api-key":         a.APIKey,
		"anthropic-version": "2023-06-01",
	}
	url := strings.TrimRight(orStr(a.BaseURL, "https://api.anthropic.com"), "/") + "/v1/messages"
	if err := postJSON(ctx, a.Client, url, headers, body, &out); err != nil {
		return "", fmt.Errorf("anthropic: %w", err)
	}
	var sb strings.Builder
	for _, c := range out.Content {
		if c.Type == "text" {
			sb.WriteString(c.Text)
		}
	}
	return sb.String(), nil
}

// OpenAI calls the Chat Completions API (or any compatible endpoint).
type OpenAI struct {
	APIKey  string
	Model   string
	BaseURL string
	Client  *http.Client
}

func (o *OpenAI) Complete(ctx context.Context, prompt string) (string, error) {
	body := map[string]any{
		"model":    o.Model,
		"messages": []map[string]any{{"role": "user", "content": prompt}},
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	headers := map[string]string{"Authorization": "Bearer " + o.APIKey}
	url := strings.TrimRight(orStr(o.BaseURL, "https://api.openai.com"), "/") + "/v1/chat/completions"
	if err := postJSON(ctx, o.Client, url, headers, body, &out); err != nil {
		return "", fmt.Errorf("openai: %w", err)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("openai: empty response")
	}
	return out.Choices[0].Message.Content, nil
}

// Ollama calls a local Ollama daemon.
type Ollama struct {
	BaseURL string
	Model   string
	Client  *http.Client
	NumCtx  int // context window to load the model with (0 = the server's own)
}

func (o *Ollama) Complete(ctx context.Context, prompt string) (string, error) {
	body := map[string]any{"model": o.Model, "prompt": prompt, "stream": false}
	var out struct {
		Response string `json:"response"`
	}
	url := strings.TrimRight(orStr(o.BaseURL, "http://localhost:11434"), "/") + "/api/generate"
	if err := postJSON(ctx, o.Client, url, nil, body, &out); err != nil {
		return "", fmt.Errorf("ollama: %w", err)
	}
	return out.Response, nil
}

// FromEnv builds the model registry from environment variables and picks a
// default: claude if ANTHROPIC_API_KEY is set, then openai, then echo.
//
//	ANTHROPIC_API_KEY, ANTHROPIC_MODEL, ANTHROPIC_BASE_URL
//	OPENAI_API_KEY, OPENAI_MODEL, OPENAI_BASE_URL
//	OLLAMA_HOST, OLLAMA_MODEL (an "ollama" backend only when OLLAMA_HOST is
//	set, or MCP_OLLAMA=1 / localOllama asks for the one on this computer)
func FromEnv(localOllama ...bool) (models map[string]Model, defaultName string) {
	client := &http.Client{Timeout: 5 * time.Minute}
	models = map[string]Model{"echo": Echo{}}
	defaultName = "echo"

	if key := os.Getenv("OPENAI_API_KEY"); key != "" {
		models["openai"] = &OpenAI{
			APIKey:  key,
			Model:   orStr(os.Getenv("OPENAI_MODEL"), "gpt-4o-mini"),
			BaseURL: os.Getenv("OPENAI_BASE_URL"),
			Client:  client,
		}
		defaultName = "openai"
	}
	if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
		models["claude"] = &Anthropic{
			APIKey:  key,
			Model:   orStr(os.Getenv("ANTHROPIC_MODEL"), "claude-sonnet-5-5"),
			BaseURL: os.Getenv("ANTHROPIC_BASE_URL"),
			Client:  client,
		}
		defaultName = "claude"
	}
	// Ollama: when its address is given, or it's switched on (then the one
	// on this computer, http://localhost:11434). Calls fail cleanly if the
	// daemon isn't running.
	on := os.Getenv("OLLAMA_HOST") != "" || truthy(os.Getenv("MCP_OLLAMA"))
	for _, b := range localOllama {
		on = on || b
	}
	if on {
		models["ollama"] = &Ollama{
			BaseURL: os.Getenv("OLLAMA_HOST"),
			Model:   orStr(os.Getenv("OLLAMA_MODEL"), "llama3.2"),
			Client:  client,
		}
	}
	return models, defaultName
}

func postJSON(ctx context.Context, client *http.Client, url string, headers map[string]string, in, out any) error {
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
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		snippet := string(data)
		if len(snippet) > 500 {
			snippet = snippet[:500] + "..."
		}
		return &HTTPError{Status: resp.StatusCode, Body: snippet, RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// postJSONOr reads plain as the answer when there is one (a server that
// answered a streaming request all at once), and posts otherwise.
func postJSONOr(ctx context.Context, client *http.Client, url string, headers map[string]string, in, out any, plain []byte) error {
	if plain != nil {
		return json.Unmarshal(plain, out)
	}
	return postJSON(ctx, client, url, headers, in, out)
}

// HTTPError is a refusal from a model server. RetryAfter is how long it
// asked us to wait (from a Retry-After header), or 0.
type HTTPError struct {
	Status     int
	Body       string
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

// Busy says the server is overloaded or rate limiting, so the same request
// may work after a pause: 429 (too many requests), 503 (unavailable; Ollama's
// queue is full) and 529 (Anthropic is overloaded).
func (e *HTTPError) Busy() bool {
	return e.Status == http.StatusTooManyRequests || e.Status == http.StatusServiceUnavailable || e.Status == 529
}

// retryAfter reads a Retry-After header: seconds, or an HTTP date.
func retryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil {
		if n <= 0 {
			return 0
		}
		return time.Duration(n * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

func orStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func orInt(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
