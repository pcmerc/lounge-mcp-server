package embed

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOllamaAndOpenAI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		vecs := make([][]float32, len(req.Input))
		for i, s := range req.Input {
			vecs[i] = []float32{float32(len(s)), 1, 0}
		}
		switch r.URL.Path {
		case "/api/embed":
			if err := json.NewEncoder(w).Encode(map[string]any{"embeddings": vecs}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		case "/v1/embeddings":
			if r.Header.Get("Authorization") != "Bearer k" {
				w.WriteHeader(401)
				return
			}
			var data []map[string]any
			for i := len(vecs) - 1; i >= 0; i-- { // out of order on purpose
				data = append(data, map[string]any{"index": i, "embedding": vecs[i]})
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"data": data}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	texts := make([]string, 40) // more than one batch
	for i := range texts {
		texts[i] = string(make([]byte, i))
	}
	for _, c := range []*Client{{Kind: KindOllama, BaseURL: srv.URL, Model: "m"}, {Kind: KindOpenAI, BaseURL: srv.URL, Model: "m", APIKey: "k"}} {
		vs, err := c.Embed(context.Background(), texts)
		if err != nil || len(vs) != 40 {
			t.Fatal(c.Kind, err, len(vs))
		}
		if math.Abs(Dot(vs[3], vs[3])-1) > 1e-5 || vs[3][0] <= vs[2][0] {
			t.Fatalf("%s: %v %v", c.Kind, vs[2], vs[3])
		}
	}
	if _, err := (&Client{Kind: KindOpenAI, BaseURL: srv.URL, Model: "m"}).Embed(context.Background(), []string{"x"}); err == nil {
		t.Fatal("no key accepted")
	}
}

func TestPack(t *testing.T) {
	v := Normalize([]float32{3, -4, 0.5, 0})
	u := Unpack(Pack(v))
	if Dot(u, v) < 0.999 {
		t.Fatalf("%v %v", u, v)
	}
}
