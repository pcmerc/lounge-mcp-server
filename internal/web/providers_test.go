package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderAdmin(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer sk-live" {
			w.WriteHeader(401)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "model-a"}}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	defer srv.Close()
	prov := map[string]any{"name": "router", "kind": "openai", "base_url": srv.URL, "api_key": "sk-live", "label": "OpenRouter", "cloud": true, "daily_tokens": 100000}

	if _, e := bo.rpc("adminSaveProvider", prov); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin saved a provider: %+v", e)
	}
	chk := ann.must("adminCheckProvider", prov)
	if chk["ok"] != true || chk["models"].([]any)[0] != "model-a" {
		t.Fatalf("check %v", chk)
	}
	saved := ann.must("adminSaveProvider", prov)
	if saved["has_api_key"] != true || saved["api_key"] != nil {
		t.Fatalf("saved %v", saved)
	}
	list := ann.must("adminProviders", nil)
	if b, _ := json.Marshal(list); strings.Contains(string(b), "sk-live") || len(list["providers"].([]any)) != 1 {
		t.Fatalf("list %s", b)
	}
	boot := bo.must("bootstrap", nil)
	if b, _ := json.Marshal(boot); strings.Contains(string(b), "sk-live") {
		t.Fatal("API key in bootstrap")
	}
	found := false
	for _, b := range boot["backends"].([]any) {
		bm := b.(map[string]any)
		found = found || (bm["name"] == "router" && bm["cloud"] == true && bm["label"] == "OpenRouter")
	}
	if !found || !strings.Contains(stringify(boot["models"]), "router") {
		t.Fatalf("bootstrap backends %v", boot["backends"])
	}
	bo.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "ivy", "backend": "router"}})
	if _, e := ann.rpc("adminDeleteProvider", map[string]any{"name": "router"}); e == nil {
		t.Fatal("deleted a provider a bot uses")
	}
	ann.must("adminUsage", nil)
}
