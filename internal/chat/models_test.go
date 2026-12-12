package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

func TestBackendModels(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		if _, err := w.Write([]byte(`{"models":[{"name":"qwen3:14b","size":9276198565,"details":{"parameter_size":"14.8B","quantization_level":"Q4_K_M","family":"qwen3"}},{"name":"llama3.2:latest","size":2019393189,"details":{"parameter_size":"3.2B"}}]}`)); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer ts.Close()
	svc := NewService(NewMemStore(nil), map[string]llm.Model{"echo": llm.Echo{}, "ollama": &llm.Ollama{BaseURL: ts.URL}}, tools.NewRegistry(), nil, nil)
	ctx := context.Background()
	list, err := svc.BackendModels(ctx, "ollama", false)
	if err != nil || len(list) != 2 || list[0].Name != "llama3.2:latest" || list[1].ParameterSize != "14.8B" || list[1].Size != 9276198565 {
		t.Fatalf("models: %+v %v", list, err)
	}
	if _, err := svc.BackendModels(ctx, "ollama", false); err != nil {
		t.Fatalf("svc.BackendModels: %v", err)
	} // kept briefly
	if calls.Load() != 1 {
		t.Fatalf("asked %d times", calls.Load())
	}
	if _, err := svc.BackendModels(ctx, "ollama", true); err != nil {
		t.Fatalf("svc.BackendModels: %v", err)
	} // refresh asks again
	if calls.Load() != 2 {
		t.Fatal("refresh didn't ask again")
	}
	if l, err := svc.BackendModels(ctx, "echo", false); err != nil || len(l) != 0 {
		t.Fatalf("echo: %v %v", l, err)
	}
	if _, err := svc.BackendModels(ctx, "nope", false); err == nil {
		t.Fatal("unknown backend")
	}
}
