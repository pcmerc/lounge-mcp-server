package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// Provider kinds.
const (
	KindAnthropic = "anthropic"
	KindOpenAI    = "openai" // OpenAI and every OpenAI-compatible service
	KindOllama    = "ollama"
	// KindOptillm is an optillm proxy (github.com/algorithmicsuperintelligence/optillm):
	// OpenAI-compatible, plus techniques chosen per request (ChatRequest.Extra).
	KindOptillm = "optillm"
)

// ModelInfo is one model a backend offers. Ollama also says how big it is.
type ModelInfo struct {
	Name          string `json:"name"`
	Size          int64  `json:"size,omitempty"`           // bytes on disk (Ollama)
	ParameterSize string `json:"parameter_size,omitempty"` // e.g. "8.0B" (Ollama)
	Family        string `json:"family,omitempty"`
	Quantization  string `json:"quantization,omitempty"`
}

// ListModels asks a provider which models it offers. It's also how
// "Check connection" tests an address and API key.
func ListModels(ctx context.Context, client *http.Client, kind, baseURL, apiKey string) ([]string, error) {
	infos, err := ListModelInfo(ctx, client, kind, baseURL, apiKey)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(infos))
	for i, m := range infos {
		names[i] = m.Name
	}
	return names, nil
}

// ListModelInfo is ListModels with sizes where the backend gives them.
func ListModelInfo(ctx context.Context, client *http.Client, kind, baseURL, apiKey string) ([]ModelInfo, error) {
	if client == nil {
		client = http.DefaultClient
	}
	var url string
	headers := map[string]string{}
	switch kind {
	case KindAnthropic:
		url = strings.TrimRight(orStr(baseURL, "https://api.anthropic.com"), "/") + "/v1/models?limit=1000"
		headers["x-api-key"], headers["anthropic-version"] = apiKey, "2023-06-01"
	case KindOpenAI, KindOptillm:
		url = strings.TrimRight(orStr(baseURL, "https://api.openai.com"), "/") + "/v1/models"
		if apiKey != "" {
			headers["Authorization"] = "Bearer " + apiKey
		}
	case KindOllama:
		url = strings.TrimRight(orStr(baseURL, "http://localhost:11434"), "/") + "/api/tags"
	default:
		return nil, fmt.Errorf("unknown kind %q", kind)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("can't reach %s: %w", url, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("the API key was refused (HTTP %d)", resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("nothing at %s; check the address (an OpenAI-compatible address usually ends before /v1)", url)
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data[:min(len(data), 200)])))
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			Name    string `json:"name"`
			Size    int64  `json:"size"`
			Details struct {
				Family            string `json:"family"`
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("unexpected answer from %s (is the address right?)", url)
	}
	var infos []ModelInfo
	for _, m := range out.Data {
		infos = append(infos, ModelInfo{Name: m.ID})
	}
	for _, m := range out.Models {
		infos = append(infos, ModelInfo{Name: m.Name, Size: m.Size, ParameterSize: m.Details.ParameterSize,
			Family: m.Details.Family, Quantization: m.Details.QuantizationLevel})
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos, nil
}
