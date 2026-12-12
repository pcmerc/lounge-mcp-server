package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebSearchAdmin(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if err := json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"title": "Hit", "url": "https://x.example", "content": "snippet"}}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	defer brave.Close()
	cfg := map[string]any{"provider": "searxng", "url": brave.URL, "results": 3, "pages": true}

	if _, e := bo.rpc("adminSaveWebSearch", cfg); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin saved web search: %+v", e)
	}
	if b := bo.must("bootstrap", nil)["web"].(map[string]any); b["ready"] != false {
		t.Fatalf("ready before setup: %v", b)
	}
	res := ann.must("adminTestWebSearch", map[string]any{"provider": "searxng", "url": brave.URL, "query": "x"})
	if res["ok"] != true || len(res["results"].([]any)) != 1 {
		t.Fatalf("test search %v", res)
	}
	saved := ann.must("adminSaveWebSearch", cfg)["settings"].(map[string]any)
	if saved["results"] != 3.0 || saved["pages"] != true {
		t.Fatalf("saved %v", saved)
	}
	// An API key is kept when not retyped, and never returned.
	ann.must("adminSaveWebSearch", map[string]any{"provider": "brave", "api_key": "secret-key"})
	got := ann.must("adminSaveWebSearch", map[string]any{"provider": "brave"})["settings"].(map[string]any)
	if got["has_api_key"] != true || got["api_key"] != nil {
		t.Fatalf("key handling %v", got)
	}
	if _, e := ann.rpc("adminSaveWebSearch", map[string]any{"provider": "tavily"}); e == nil {
		t.Fatal("saved tavily without a key")
	}
	if b := bo.must("bootstrap", nil)["web"].(map[string]any); b["ready"] != true || b["pages"] != false {
		t.Fatalf("bootstrap web %v", b)
	}
	ann.must("adminSaveWebSearch", map[string]any{"clear": true})
	if c := ann.must("adminWebSearch", nil); c["configured"] != false {
		t.Fatalf("still configured: %v", c)
	}
}
