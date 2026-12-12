// Package comfyfake is a stand-in ComfyUI server for tests. It knows the
// nodes the built-in workflows use, checks model file names, and "renders"
// a tiny MP4.
package comfyfake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Clip is what /view returns: the start of an MP4 file.
var Clip = append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), make([]byte, 64)...)

type Server struct {
	*httptest.Server
	mu     sync.Mutex
	APIKey string   // bearer token to require, if set
	Models []string // files every loader offers
	// Folders, if set, is served at /models and /models/<folder> (newer
	// ComfyUI); nil answers 404 there, like older versions.
	Folders  map[string][]string
	Missing  []string // node classes it pretends not to have
	Fail     string   // if set, jobs fail with this exception message
	Gate     chan struct{}
	Prompts  []map[string]any // workflows received
	Uploads  []string         // uploaded file names
	Freed    int
	Canceled []string
	Deleted  []string
	jobs     map[string]*job
	n        int
}

type job struct {
	done bool
	err  string
}

// Configure changes settings while requests may be running (Gate, Fail…).
func (s *Server) Configure(fn func(s *Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{jobs: map[string]*job{}, Models: []string{
		"ltx-video-2b-v0.9.5.safetensors", "t5xxl_fp16.safetensors",
		"wan2.2_ti2v_5B_fp16.safetensors", "umt5_xxl_fp8_e4m3fn_scaled.safetensors", "wan2.2_vae.safetensors",
	}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

var known = []string{"CheckpointLoaderSimple", "CLIPLoader", "CLIPTextEncode", "EmptyLTXVLatentVideo", "LTXVImgToVideo",
	"LTXVPreprocess", "LTXVConditioning", "LTXVScheduler", "KSamplerSelect", "SamplerCustom", "VAEDecode", "LoadImage",
	"CreateVideo", "SaveVideo", "UNETLoader", "VAELoader", "ModelSamplingSD3", "Wan22ImageToVideoLatent", "KSampler",
	"LoraLoaderModelOnly", "UpscaleModelLoader", "ImageUpscaleWithModel", "ImageScale"}

var fileInputs = map[string]string{"CheckpointLoaderSimple": "ckpt_name", "CLIPLoader": "clip_name", "UNETLoader": "unet_name", "VAELoader": "vae_name",
	"LoraLoaderModelOnly": "lora_name", "UpscaleModelLoader": "model_name"}

func (s *Server) has(node string) bool {
	for _, m := range s.Missing {
		if m == node {
			return false
		}
	}
	for _, k := range known {
		if k == node {
			return true
		}
	}
	return false
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if s.APIKey != "" && r.Header.Get("Authorization") != "Bearer "+s.APIKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reply := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.URL.Path == "/system_stats":
		reply(map[string]any{"system": map[string]any{"comfyui_version": "0.3.60"},
			"devices": []any{map[string]any{"name": "cuda:0 NVIDIA GeForce RTX 4090", "vram_total": 24.0 * (1 << 30), "vram_free": 20.5 * (1 << 30)}}})
	case r.URL.Path == "/models" && s.Folders != nil:
		names := []string{}
		for k := range s.Folders {
			names = append(names, k)
		}
		reply(names)
	case strings.HasPrefix(r.URL.Path, "/models/") && s.Folders != nil:
		files, ok := s.Folders[strings.TrimPrefix(r.URL.Path, "/models/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		reply(files)
	case r.URL.Path == "/object_info":
		out := map[string]any{}
		for _, k := range known {
			if !s.has(k) {
				continue
			}
			req := map[string]any{}
			if in, ok := fileInputs[k]; ok {
				if k == "CLIPLoader" { // newer servers describe dropdowns this way
					req[in] = []any{"COMBO", map[string]any{"options": s.Models}}
				} else {
					req[in] = []any{s.Models, map[string]any{}}
				}
			}
			out[k] = map[string]any{"input": map[string]any{"required": req}}
		}
		reply(out)
	case r.URL.Path == "/upload/image" && r.Method == http.MethodPost:
		f, h, err := r.FormFile("image")
		if err != nil {
			http.Error(w, "no image", 400)
			return
		}
		if _, err := io.Copy(io.Discard, f); err != nil {
			http.Error(w, "couldn't read the image", 400)
			return
		}
		s.Uploads = append(s.Uploads, h.Filename)
		reply(map[string]any{"name": h.Filename, "subfolder": "", "type": "input"})
	case r.URL.Path == "/prompt" && r.Method == http.MethodPost:
		var body struct {
			Prompt map[string]map[string]any `json:"prompt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		raw := map[string]any{}
		for k, v := range body.Prompt {
			raw[k] = v
		}
		s.Prompts = append(s.Prompts, raw)
		nodeErrs := map[string]any{}
		for id, n := range body.Prompt {
			ct, _ := n["class_type"].(string)
			if !s.has(ct) {
				w.WriteHeader(400)
				reply(map[string]any{"error": map[string]any{"type": "missing_node_type", "message": "Cannot execute because node " + ct + " does not exist.", "details": "Node ID '#" + id + "'"}, "node_errors": map[string]any{}})
				return
			}
			inputs, _ := n["inputs"].(map[string]any)
			if in, ok := fileInputs[ct]; ok {
				v, _ := inputs[in].(string)
				found := false
				for _, m := range s.Models {
					found = found || m == v
				}
				if !found {
					nodeErrs[id] = map[string]any{"class_type": ct, "errors": []any{map[string]any{"message": "Value not in list",
						"details": fmt.Sprintf("%s: '%s' not in %v", in, v, s.Models)}}}
				}
			}
		}
		if len(nodeErrs) > 0 {
			w.WriteHeader(400)
			reply(map[string]any{"error": map[string]any{"type": "prompt_outputs_failed_validation", "message": "Prompt outputs failed validation"}, "node_errors": nodeErrs})
			return
		}
		s.n++
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", s.n)
		s.jobs[id] = &job{}
		if s.Gate == nil {
			s.jobs[id].done = true
		} else {
			gate, j := s.Gate, s.jobs[id]
			go func() {
				<-gate
				s.mu.Lock()
				j.done = true
				s.mu.Unlock()
			}()
		}
		s.jobs[id].err = s.Fail
		reply(map[string]any{"prompt_id": id, "number": s.n, "node_errors": map[string]any{}})
	case strings.HasPrefix(r.URL.Path, "/history/"):
		id := strings.TrimPrefix(r.URL.Path, "/history/")
		j, ok := s.jobs[id]
		if !ok || !j.done {
			reply(map[string]any{})
			return
		}
		if j.err != "" {
			reply(map[string]any{id: map[string]any{"outputs": map[string]any{}, "status": map[string]any{"status_str": "error", "completed": false,
				"messages": []any{[]any{"execution_start", map[string]any{}}, []any{"execution_error", map[string]any{"node_type": "KSampler", "exception_message": j.err, "exception_type": "RuntimeError"}}}}}})
			return
		}
		reply(map[string]any{id: map[string]any{
			"outputs": map[string]any{"51": map[string]any{"images": []any{map[string]any{"filename": "clip_00001_.mp4", "subfolder": "lounge", "type": "output"}}, "animated": []any{true}}},
			"status":  map[string]any{"status_str": "success", "completed": true, "messages": []any{}}}})
	case r.URL.Path == "/history" && r.Method == http.MethodPost:
		var body struct {
			Delete []string `json:"delete"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.Deleted = append(s.Deleted, body.Delete...)
		reply(map[string]any{})
	case r.URL.Path == "/queue" && r.Method == http.MethodGet:
		var running, pending []any
		for id, j := range s.jobs {
			if !j.done {
				running = append(running, []any{1, id, map[string]any{}, map[string]any{}, []any{}})
			}
		}
		reply(map[string]any{"queue_running": running, "queue_pending": pending})
	case r.URL.Path == "/queue" && r.Method == http.MethodPost:
		var body struct {
			Delete []string `json:"delete"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.Canceled = append(s.Canceled, body.Delete...)
		reply(map[string]any{})
	case r.URL.Path == "/interrupt", r.URL.Path == "/free":
		if r.URL.Path == "/free" {
			s.Freed++
		}
		reply(map[string]any{})
	case r.URL.Path == "/view":
		if r.URL.Query().Get("filename") != "clip_00001_.mp4" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(Clip)
	default:
		http.NotFound(w, r)
	}
}

// Last returns the most recent workflow.
func (s *Server) Last() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Prompts) == 0 {
		return nil
	}
	return s.Prompts[len(s.Prompts)-1]
}

// Counts returns how many uploads, frees and cancels happened.
func (s *Server) Counts() (uploads, freed, canceled int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Uploads), s.Freed, len(s.Canceled)
}

// ClassTypes lists the node classes of the most recent workflow.
func ClassTypes(wf map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, v := range wf {
		n := v.(map[string]any)
		out[n["class_type"].(string)] = n["inputs"].(map[string]any)
	}
	return out
}
