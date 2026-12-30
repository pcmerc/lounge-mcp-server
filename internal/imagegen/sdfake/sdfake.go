// Package sdfake is a stand-in AUTOMATIC1111 server for tests.
package sdfake

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Server records txt2img requests and answers with small PNGs.
type Server struct {
	*httptest.Server
	User, Pass string
	mu         sync.Mutex
	requests   []map[string]any
	// Gate, if set, is received from before each txt2img answers (to hold a request open).
	Gate chan struct{}
	// Fail makes txt2img return HTTP 500.
	Fail bool
	// NewModel appears in the model list after a refresh-checkpoints call.
	NewModel  string
	refreshed bool
	// NewLora appears in the LoRA list after a refresh-loras call.
	NewLora        string
	lorasRefreshed bool
}

func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Requests() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.requests...)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if s.User != "" {
		if u, p, ok := r.BasicAuth(); !ok || u != s.User || p != s.Pass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	switch r.URL.Path {
	case "/sdapi/v1/txt2img":
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.requests = append(s.requests, body)
		fail := s.Fail
		s.mu.Unlock()
		if s.Gate != nil {
			<-s.Gate
		}
		if fail {
			http.Error(w, "CUDA out of memory", http.StatusInternalServerError)
			return
		}
		wd, _ := body["width"].(float64)
		ht, _ := body["height"].(float64)
		seed, _ := body["seed"].(float64)
		if seed <= 0 {
			seed = 4242
		}
		steps, _ := body["steps"].(float64)
		cfg, _ := body["cfg_scale"].(float64)
		sampler, _ := body["sampler_name"].(string)
		if sampler == "" {
			sampler = "Euler a"
		}
		sub, _ := body["subseed"].(float64)
		if sub <= 0 {
			sub = 777
		}
		extra := map[string]any{}
		if sch, _ := body["scheduler"].(string); sch != "" {
			extra["Schedule type"] = sch
		}
		info, _ := json.Marshal(map[string]any{"seed": int64(seed), "subseed": int64(sub), "subseed_strength": body["subseed_strength"],
			"steps": steps, "cfg_scale": cfg, "sampler_name": sampler, "sd_model_name": "dreamshaper_8", "extra_generation_params": extra})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"images": []string{base64.StdEncoding.EncodeToString(PNG(int(wd)/8, int(ht)/8))},
			"info":   string(info),
		})
	case "/sdapi/v1/sd-models":
		list := []map[string]string{{"title": "dreamshaper_8.safetensors [879db523c3]", "model_name": "dreamshaper_8"}, {"title": "sdxl.safetensors", "model_name": "sdxl"}}
		s.mu.Lock()
		if s.refreshed && s.NewModel != "" {
			list = append(list, map[string]string{"title": s.NewModel, "model_name": s.NewModel})
		}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(list)
	case "/sdapi/v1/refresh-checkpoints":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.mu.Lock()
		s.refreshed = true
		s.mu.Unlock()
		_, _ = w.Write([]byte("null"))
	case "/sdapi/v1/options":
		_, _ = w.Write([]byte(`{"sd_model_checkpoint":"dreamshaper_8.safetensors [879db523c3]"}`))
	case "/sdapi/v1/samplers":
		_, _ = w.Write([]byte(`[{"name":"Euler a"},{"name":"DPM++ 2M"}]`))
	case "/sdapi/v1/schedulers":
		_, _ = w.Write([]byte(`[{"name":"automatic","label":"Automatic"},{"name":"karras","label":"Karras"}]`))
	case "/sdapi/v1/latent-upscale-modes":
		_, _ = w.Write([]byte(`[{"name":"Latent"}]`))
	case "/sdapi/v1/upscalers":
		_, _ = w.Write([]byte(`[{"name":"None"},{"name":"R-ESRGAN 4x+"}]`))
	case "/sdapi/v1/loras":
		// As A1111 sends them: name, alias, file path and training metadata.
		list := []map[string]any{
			{"name": "add_detail", "alias": "detail-tweaker", "path": "/models/Lora/add_detail.safetensors", "metadata": map[string]any{"ss_tag_frequency": map[string]any{"x": 1}}},
			{"name": "Film Grain v2", "alias": "Film Grain v2", "path": "/models/Lora/styles/Film Grain v2.safetensors", "metadata": map[string]any{}},
			{"name": "bad:name", "alias": "bad", "path": "/models/Lora/bad.safetensors", "metadata": map[string]any{}},
			{"name": "add_detail", "alias": "dup", "path": "/models/Lora/sub/add_detail.safetensors", "metadata": map[string]any{}},
		}
		s.mu.Lock()
		if s.lorasRefreshed && s.NewLora != "" {
			list = append(list, map[string]any{"name": s.NewLora, "alias": s.NewLora, "path": "/models/Lora/" + s.NewLora + ".safetensors"})
		}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(list)
	case "/sdapi/v1/refresh-loras":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.mu.Lock()
		s.lorasRefreshed = true
		s.mu.Unlock()
		_, _ = w.Write([]byte("null"))
	case "/sdapi/v1/embeddings":
		_, _ = w.Write([]byte(`{"loaded":{"easynegative":{"step":null,"shape":768,"vectors":8},"goodhands":{"step":null,"shape":768,"vectors":2},"(weighted)":{"shape":768}},` +
			`"skipped":{"sdxl_only":{"shape":1280}}}`))
	case "/sdapi/v1/sd-vae":
		_, _ = w.Write([]byte(`[{"model_name":"sdxl_vae.safetensors"}]`))
	default:
		http.NotFound(w, r)
	}
}

// PNG returns a small valid PNG.
func PNG(w, h int) []byte {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(40 + x*3), uint8(90 + y*2), 120, 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img) // to memory, and the image is valid
	return buf.Bytes()
}
