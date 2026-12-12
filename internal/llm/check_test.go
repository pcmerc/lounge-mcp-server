package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"text/template"
)

func TestCheckAndFixOllamaModel(t *testing.T) {
	var created map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		switch r.URL.Path {
		case "/api/show":
			switch req["model"] {
			case "hf.co/someone/SaulLM-54B-Instruct-i1-GGUF:Q4_K_M":
				if err := json.NewEncoder(w).Encode(map[string]any{"template": "{{ .Prompt }}", "details": map[string]any{"family": "llama"}}); err != nil {
					t.Errorf("json.NewEncoder(w).Encode: %v", err)
				}
			default:
				if err := json.NewEncoder(w).Encode(map[string]any{"template": "{{- range .Messages }}<|im_start|>{{ .Role }}…", "parameters": "stop \"<|im_end|>\"\n"}); err != nil {
					t.Errorf("json.NewEncoder(w).Encode: %v", err)
				}
			}
		case "/api/create":
			created = req
			if _, err := w.Write([]byte(`{"status":"success"}`)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c, err := CheckOllamaModel(ctx, nil, srv.URL, "hf.co/someone/SaulLM-54B-Instruct-i1-GGUF:Q4_K_M")
	if err != nil || c.Problem == "" || c.Suggest != FormatChatML || c.FixName != "saullm-54b-instruct-chat" {
		t.Fatalf("%v %+v", err, c)
	}
	if ok, _ := CheckOllamaModel(ctx, nil, srv.URL, "qwen2.5:7b"); ok.Problem != "" || ok.Format != FormatChatML {
		t.Fatalf("%+v", ok)
	}
	if err := FixOllamaModel(ctx, nil, srv.URL, c.Model, c.FixName, c.Suggest); err != nil {
		t.Fatal(err)
	}
	if created["from"] != c.Model || !strings.Contains(created["template"].(string), "<|im_start|>assistant") {
		t.Fatalf("%v", created)
	}
	if FixOllamaModel(ctx, nil, srv.URL, c.Model, "Bad Name!", FormatChatML) == nil || FixOllamaModel(ctx, nil, srv.URL, c.Model, "x", "nope") == nil {
		t.Fatal("bad input accepted")
	}
	for _, f := range FormatIDs() { // every template parses as an Ollama (Go) template
		if _, err := templateParse(chatFormats[f].Template); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
}

func templateParse(s string) (any, error) {
	return template.New("t").Parse(s)
}

func TestChatFormatTemplates(t *testing.T) {
	type msg struct{ Role, Content string }
	data := map[string]any{"Messages": []msg{{"system", "You are Danae."}, {"user", "hi"}, {"assistant", "hello!"}, {"user", "show me"}}}
	for id, f := range chatFormats {
		tpl, err := template.New(id).Parse(f.Template)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		var b strings.Builder
		if err := tpl.Execute(&b, data); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if id == FormatAlpaca && b.String() != "You are Danae.\n\n### Instruction:\nhi\n\n### Response:\nhello!\n\n### Instruction:\nshow me\n\n### Response:\n" {
			t.Errorf("alpaca:\n%q", b.String())
		}
		if id == FormatVicuna && b.String() != "You are Danae.\n\nUSER: hi\nASSISTANT: hello!</s>\nUSER: show me\nASSISTANT:" {
			t.Errorf("vicuna:\n%q", b.String())
		}
	}
	for model, want := range map[string]string{"hf.co/TheBloke/Xwin-MLewd-13B-v0.2-GGUF:Q4_K_M": FormatAlpaca, "hf.co/TheBloke/Xwin-LM-13B-V0.2-GGUF": FormatVicuna,
		"mythomax-l2-13b": FormatAlpaca, "hf.co/x/Some-Mistral-Finetune-GGUF": FormatChatML, "llama3-foo": FormatLlama3} {
		if got := guessFormat(model, "llama"); got != want {
			t.Errorf("%s: %s, want %s", model, got, want)
		}
	}
}
