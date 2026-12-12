package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var pic = Image{MIME: "image/jpeg", Data: []byte("\xff\xd8\xff fake jpeg")}

func capture(t *testing.T, reply string, status int) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		bodies = append(bodies, b)
		if status != 200 && strings.Contains(mustJSON(b), "images") {
			w.WriteHeader(status)
			if _, err := w.Write([]byte(`{"error":"this model is missing data required for image input"}`)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		if _, err := w.Write([]byte(reply)); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestImagesOnTheWire(t *testing.T) {
	msgs := []ChatMessage{{Role: RoleUser, Content: "what's this?", Images: []Image{pic}}}

	srv, bodies := capture(t, `{"model":"m","message":{"role":"assistant","content":"a cat"}}`, 200)
	if _, err := (&Ollama{BaseURL: srv.URL}).Chat(context.Background(), ChatRequest{Model: "llava", Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	m := (*bodies)[0]["messages"].([]any)[0].(map[string]any)
	if imgs, _ := m["images"].([]any); len(imgs) != 1 || imgs[0] != "/9j/IGZha2UganBlZw==" {
		t.Errorf("ollama images: %v", m)
	}

	srv, bodies = capture(t, `{"model":"m","choices":[{"message":{"role":"assistant","content":"a cat"}}]}`, 200)
	if _, err := (&OpenAI{BaseURL: srv.URL}).Chat(context.Background(), ChatRequest{Model: "gpt-4o", Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	parts := (*bodies)[0]["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if len(parts) != 2 || !strings.HasPrefix(parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string), "data:image/jpeg;base64,") {
		t.Errorf("openai parts: %v", parts)
	}

	srv, bodies = capture(t, `{"model":"m","content":[{"type":"text","text":"a cat"}]}`, 200)
	if _, err := (&Anthropic{BaseURL: srv.URL}).Chat(context.Background(), ChatRequest{Model: "claude", Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	blocks := (*bodies)[0]["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if blocks[0].(map[string]any)["type"] != "image" || blocks[1].(map[string]any)["text"] != "what's this?" {
		t.Errorf("anthropic blocks: %v", blocks)
	}
}

func TestTextModelGetsNoImages(t *testing.T) {
	srv, bodies := capture(t, `{"model":"m","message":{"role":"assistant","content":"hi"}}`, 500)
	o := &Ollama{BaseURL: srv.URL}
	req := ChatRequest{Model: "mlewd", Messages: []ChatMessage{{Role: RoleUser, Content: "look", Images: []Image{pic}}}}
	resp, err := o.Chat(context.Background(), req)
	if err != nil || resp.Content != "hi" || !resp.ImagesDropped {
		t.Fatalf("fallback: %+v %v", resp, err)
	}
	resp, _ = o.Chat(context.Background(), req) // remembered: no failed attempt first
	if len(*bodies) != 3 || !resp.ImagesDropped {
		t.Fatalf("requests = %d", len(*bodies))
	}
	if req.Messages[0].Images == nil {
		t.Fatal("the caller's request was changed")
	}
}
