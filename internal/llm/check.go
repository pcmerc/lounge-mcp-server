package llm

// Checking Ollama models. A model pulled straight from Hugging Face
// (hf.co/…) sometimes comes without a chat template: Ollama then shows it
// one run of text with no turns in it ("TEMPLATE {{ .Prompt }}"), and it
// answers by writing both sides of a conversation. FixOllamaModel makes a
// chat version of such a model (same weights, no copying) with a template
// and stop words for its chat format.

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// Chat formats a model can be given.
const (
	FormatChatML  = "chatml"  // <|im_start|>… (Qwen, Hermes, many fine-tunes)
	FormatLlama3  = "llama3"  // <|start_header_id|>…
	FormatMistral = "mistral" // [INST] … [/INST]
	FormatGemma   = "gemma"   // <start_of_turn>…
	FormatPhi3    = "phi3"    // <|user|> … <|end|>
	FormatAlpaca  = "alpaca"  // ### Instruction: … ### Response: (Llama 2 merges: MLewd, MythoMax, Noromaid…)
	FormatVicuna  = "vicuna"  // USER: … ASSISTANT: (Vicuna, Xwin-LM, WizardLM)
)

// chatFormats: each format's Ollama template and stop words.
var chatFormats = map[string]struct {
	Label    string
	Template string
	Stop     []string
}{
	FormatChatML: {"ChatML (<|im_start|>)", "{{- range .Messages }}<|im_start|>{{ .Role }}\n{{ .Content }}<|im_end|>\n{{ end }}<|im_start|>assistant\n",
		[]string{"<|im_end|>", "<|im_start|>"}},
	FormatLlama3: {"Llama 3", "<|begin_of_text|>{{- range .Messages }}<|start_header_id|>{{ .Role }}<|end_header_id|>\n\n{{ .Content }}<|eot_id|>{{ end }}<|start_header_id|>assistant<|end_header_id|>\n\n",
		[]string{"<|eot_id|>", "<|start_header_id|>", "<|end_header_id|>"}},
	FormatMistral: {"Mistral ([INST])", "{{- $sys := \"\" }}{{- range .Messages }}{{- if eq .Role \"system\" }}{{ $sys = .Content }}{{- else if eq .Role \"user\" }}[INST] {{ if $sys }}{{ $sys }}\n\n{{ $sys = \"\" }}{{ end }}{{ .Content }} [/INST]{{- else }} {{ .Content }}</s>{{- end }}{{- end }}",
		[]string{"[INST]", "[/INST]", "</s>"}},
	FormatGemma: {"Gemma", "{{- range .Messages }}<start_of_turn>{{ if eq .Role \"assistant\" }}model{{ else }}user{{ end }}\n{{ .Content }}<end_of_turn>\n{{ end }}<start_of_turn>model\n",
		[]string{"<end_of_turn>", "<start_of_turn>"}},
	FormatPhi3: {"Phi-3", "{{- range .Messages }}<|{{ .Role }}|>\n{{ .Content }}<|end|>\n{{ end }}<|assistant|>\n",
		[]string{"<|end|>", "<|user|>", "<|assistant|>"}},
	FormatAlpaca: {"Alpaca (### Instruction / ### Response)", "{{- range .Messages }}{{ if eq .Role \"system\" }}{{ .Content }}\n\n{{ else if eq .Role \"user\" }}### Instruction:\n{{ .Content }}\n\n{{ else }}### Response:\n{{ .Content }}\n\n{{ end }}{{ end }}### Response:\n",
		[]string{"### Instruction:", "### Response:", "\n### "}},
	FormatVicuna: {"Vicuna (USER: / ASSISTANT:)", "{{- range .Messages }}{{ if eq .Role \"system\" }}{{ .Content }}\n\n{{ else if eq .Role \"user\" }}USER: {{ .Content }}\n{{ else }}ASSISTANT: {{ .Content }}</s>\n{{ end }}{{ end }}ASSISTANT:",
		[]string{"USER:", "ASSISTANT:", "</s>"}},
}

// ChatFormats lists the formats (id → label), for a picker.
func ChatFormats() map[string]string {
	out := map[string]string{}
	for k, f := range chatFormats {
		out[k] = f.Label
	}
	return out
}

// ModelCheck is what Ollama says about a model, and what's wrong.
type ModelCheck struct {
	Model    string `json:"model"`
	Family   string `json:"family,omitempty"`
	Problem  string `json:"problem,omitempty"` // "" when it looks fine
	Format   string `json:"format,omitempty"`  // the chat format its template uses, when known
	Suggest  string `json:"suggest,omitempty"` // the format to give it, when it has none
	FixName  string `json:"fix_name,omitempty"`
	HasStops bool   `json:"has_stops"`
}

var stopParamRe = regexp.MustCompile(`(?m)^stop\s`)

// CheckOllamaModel asks Ollama for a model's template and stop words.
func CheckOllamaModel(ctx context.Context, client *http.Client, baseURL, model string) (ModelCheck, error) {
	var out struct {
		Template   string `json:"template"`
		Parameters string `json:"parameters"`
		Details    struct {
			Family string `json:"family"`
		} `json:"details"`
	}
	url := strings.TrimRight(orStr(baseURL, "http://localhost:11434"), "/") + "/api/show"
	if err := postJSON(ctx, client, url, nil, map[string]any{"model": model}, &out); err != nil {
		return ModelCheck{}, fmt.Errorf("ollama: %w", err)
	}
	c := ModelCheck{Model: model, Family: out.Details.Family, HasStops: stopParamRe.MatchString(out.Parameters)}
	t := strings.TrimSpace(out.Template)
	c.Format = formatOf(t)
	switch {
	case t == "" || t == "{{ .Prompt }}" || t == "{{.Prompt}}":
		c.Problem = "no chat template: it sees one run of text, not a conversation, and will write both sides"
		c.Suggest = guessFormat(model, out.Details.Family)
		c.FixName = fixName(model)
	case c.Format != "" && !c.HasStops && !strings.Contains(t, ".Response"):
		// A hand-written template without stop words: it may not stop.
		c.Problem = "no stop words: it may not know where its reply ends"
		c.Suggest = c.Format
		c.FixName = fixName(model)
	}
	return c, nil
}

func formatOf(t string) string {
	switch {
	case strings.Contains(t, "<|im_start|>"):
		return FormatChatML
	case strings.Contains(t, "<|start_header_id|>"):
		return FormatLlama3
	case strings.Contains(t, "[INST]"):
		return FormatMistral
	case strings.Contains(t, "<start_of_turn>"):
		return FormatGemma
	case strings.Contains(t, "<|end|>"):
		return FormatPhi3
	case strings.Contains(t, "### Instruction"):
		return FormatAlpaca
	case strings.Contains(t, "ASSISTANT:"):
		return FormatVicuna
	}
	return ""
}

// guessFormat: from the name and family; ChatML when nothing says otherwise
// (most fine-tunes on Hugging Face use it). Llama 2 era merges (13B, "L2",
// MLewd, MythoMax…) mostly use Alpaca, and they don't know ChatML's tokens.
func guessFormat(model, family string) string {
	n := strings.ToLower(model + " " + family)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(n, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("mlewd", "mythomax", "mythalion", "noromaid", "chronos", "alpaca", "holomax", "remm-slerp", "huginn", "stheno", "athena-v"):
		return FormatAlpaca
	case has("vicuna", "xwin-lm", "wizardlm", "wizard-vicuna"):
		return FormatVicuna
	case (family == "llama" || has("llama")) && !has("llama-3", "llama3") && has("13b", "70b", "7b-l2", "-l2-", "l2-13b", "llama-2", "llama2"):
		return FormatAlpaca
	case strings.Contains(n, "llama-3") || strings.Contains(n, "llama3"):
		return FormatLlama3
	case strings.Contains(n, "gemma"):
		return FormatGemma
	case strings.Contains(n, "phi-3") || strings.Contains(n, "phi3"):
		return FormatPhi3
	}
	return FormatChatML
}

var nonName = regexp.MustCompile(`[^a-z0-9._-]+`)

// fixName names the chat version: hf.co/someone/Foo-7B-GGUF:Q4_K_M → foo-7b-chat.
func fixName(model string) string {
	n := strings.ToLower(model)
	if i := strings.LastIndex(n, "/"); i >= 0 {
		n = n[i+1:]
	}
	n, _, _ = strings.Cut(n, ":")
	for _, suf := range []string{"-gguf", "-i1", ".gguf"} {
		n = strings.TrimSuffix(n, suf)
	}
	n = strings.Trim(nonName.ReplaceAllString(n, "-"), "-")
	if n == "" {
		n = "model"
	}
	return n + "-chat"
}

var modelNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,80}(:[a-z0-9._-]{1,40})?$`)

// FixOllamaModel makes name: from's weights with a template and stop words
// for format.
func FixOllamaModel(ctx context.Context, client *http.Client, baseURL, from, name, format string) error {
	f, ok := chatFormats[format]
	if !ok {
		return fmt.Errorf("unknown chat format %q", format)
	}
	if !modelNameRe.MatchString(name) {
		return fmt.Errorf("model names are lower-case letters, digits, dots, dashes and underscores")
	}
	url := strings.TrimRight(orStr(baseURL, "http://localhost:11434"), "/") + "/api/create"
	body := map[string]any{"model": name, "from": from, "template": f.Template, "parameters": map[string]any{"stop": f.Stop}, "stream": false}
	if err := postJSON(ctx, client, url, nil, body, nil); err != nil {
		return fmt.Errorf("ollama: %w", err)
	}
	return nil
}

// FormatIDs lists the format ids in a stable order.
func FormatIDs() []string {
	out := make([]string, 0, len(chatFormats))
	for k := range chatFormats {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
