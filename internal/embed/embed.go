// Package embed turns text into vectors with an embedding model, for search
// by meaning: Ollama's /api/embed, or an OpenAI-compatible /v1/embeddings.
package embed

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

const (
	KindOllama = "ollama"
	KindOpenAI = "openai"

	maxBatch = 32
	maxChars = 6000 // per text; embedding models read a few thousand tokens
)

// Client calls one embedding model.
type Client struct {
	Kind    string // ollama or openai
	BaseURL string // without /v1; empty for OpenAI means api.openai.com
	APIKey  string
	Model   string
	HTTP    *http.Client
}

// ID names the model, so vectors from different models aren't mixed.
func (c *Client) ID() string { return c.Kind + ":" + c.BaseURL + ":" + c.Model }

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

// Embed returns one unit-length vector per text, in order.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if c.Model == "" {
		return nil, errors.New("embed: no model")
	}
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += maxBatch {
		batch := append([]string(nil), texts[start:min(len(texts), start+maxBatch)]...)
		for i, t := range batch {
			if len(t) > maxChars {
				batch[i] = strings.ToValidUTF8(t[:maxChars], "")
			}
		}
		vs, err := c.embedBatch(ctx, batch)
		if err != nil {
			return nil, err
		}
		if len(vs) != len(batch) {
			return nil, fmt.Errorf("embed: asked for %d vectors, got %d", len(batch), len(vs))
		}
		for _, v := range vs {
			out = append(out, Normalize(v))
		}
	}
	return out, nil
}

func (c *Client) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	var url string
	var body any
	switch c.Kind {
	case KindOllama:
		url = strings.TrimRight(c.BaseURL, "/") + "/api/embed"
		body = map[string]any{"model": c.Model, "input": texts}
	case KindOpenAI:
		base := strings.TrimRight(c.BaseURL, "/")
		if base == "" {
			base = "https://api.openai.com"
		}
		url = base + "/v1/embeddings"
		body = map[string]any{"model": c.Model, "input": texts}
	default:
		return nil, fmt.Errorf("embed: %s servers can't make embeddings here", c.Kind)
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("embed: %s: %s", resp.Status, msg)
	}
	if c.Kind == KindOllama {
		var r struct {
			Embeddings [][]float32 `json:"embeddings"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("embed: odd answer: %w", err)
		}
		return r.Embeddings, nil
	}
	var r struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("embed: odd answer: %w", err)
	}
	out := make([][]float32, len(texts))
	for _, d := range r.Data {
		if d.Index >= 0 && d.Index < len(out) {
			out[d.Index] = d.Embedding
		}
	}
	return out, nil
}

// Normalize scales v to unit length, so a dot product is the cosine.
func Normalize(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return v
	}
	s := float32(1 / math.Sqrt(n))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * s
	}
	return out
}

// Dot is the cosine of two unit vectors (0 when their sizes differ).
func Dot(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// Pack stores a unit vector compactly: one signed byte per number, as
// base64 (about 1 KB for 768 numbers; enough for ranking).
func Pack(v []float32) string {
	b := make([]byte, len(v))
	for i, x := range v {
		q := math.Round(float64(x) * 127)
		b[i] = byte(int8(max(-127, min(127, q))))
	}
	return base64.RawStdEncoding.EncodeToString(b)
}

// Unpack reverses Pack (the result is unit length again).
func Unpack(s string) []float32 {
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil || len(b) == 0 {
		return nil
	}
	v := make([]float32, len(b))
	for i, x := range b {
		v[i] = float32(int8(x)) / 127
	}
	return Normalize(v)
}
