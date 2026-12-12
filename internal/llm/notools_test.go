package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// A model without a tool template, answering the way Ollama does.
func TestOllamaModelWithoutTools(t *testing.T) {
	var withTools, without atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		if _, ok := body["tools"]; ok {
			withTools.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			if _, err := w.Write([]byte(`{"error":"registry.ollama.ai/library/mlewd:latest does not support tools"}`)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		without.Add(1)
		if _, err := w.Write([]byte(`{"model":"mlewd","message":{"role":"assistant","content":"Hi there!"}}`)); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer srv.Close()

	o := &Ollama{BaseURL: srv.URL}
	req := ChatRequest{Model: "mlewd", Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Tools: []ToolDef{{Name: "current_time", Description: "time"}}}

	resp, err := o.Chat(context.Background(), req)
	if err != nil || resp.Content != "Hi there!" || !resp.ToolsDropped {
		t.Fatalf("first reply = %+v, %v", resp, err)
	}
	if SupportsTools("ollama", srv.URL, "mlewd") {
		t.Fatal("refusal not remembered")
	}
	// Later requests skip tools straight away: no extra failed round trip.
	if resp, err = o.Chat(context.Background(), req); err != nil || resp.Content != "Hi there!" || !resp.ToolsDropped {
		t.Fatalf("second reply = %+v, %v", resp, err)
	}
	if withTools.Load() != 1 || without.Load() != 2 {
		t.Fatalf("requests with tools=%d without=%d; want 1 and 2", withTools.Load(), without.Load())
	}
	// Other errors are still errors, and other models still get tools.
	if !SupportsTools("ollama", srv.URL, "llama3.1:8b") {
		t.Fatal("refusal leaked to another model")
	}
	if toolsRefused(context.DeadlineExceeded) {
		t.Fatal("timeout mistaken for a tool refusal")
	}
}
