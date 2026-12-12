package videogen

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// Request is one clip to make.
type Request struct {
	Prompt         string
	NegativePrompt string
	Shape          Shape
	// Image, if set, is animated (image-to-video); the clip keeps its aspect ratio.
	Image               []byte
	ImageWidth, ImageHt int
	Seed                int64 // 0 = random
	// Seconds is how long the clip should last (0 = the generator's usual
	// length); it's kept within what the generator allows.
	Seconds float64
	// Progress, if set, hears "queued" (with how many clips are ahead) and "running".
	Progress func(state string, ahead int)
}

// Result is a finished clip.
type Result struct {
	Data          []byte
	Ext           string // mp4, webm, webp or gif
	Width, Height int
	Frames, FPS   int
	Seed          int64
	Model         string
}

// Client calls one ComfyUI server.
type Client struct {
	cfg  Config
	http *http.Client
	// PollEvery is how often /history is checked (tests shorten it).
	PollEvery time.Duration
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: 2 * time.Minute}, PollEvery: 2 * time.Second}
}

// Generate makes one clip. It waits in ComfyUI's queue if the GPU is busy;
// cancelling ctx removes the job from the queue or stops it.
func (c *Client) Generate(ctx context.Context, r Request) (Result, error) {
	prompt := strings.TrimSpace(r.Prompt)
	if prompt == "" {
		return Result{}, errors.New("a prompt is required")
	}
	if p := strings.TrimSpace(c.cfg.PromptPrefix); p != "" {
		prompt = p + " " + prompt
	}
	neg := r.NegativePrompt
	if c.cfg.NegativePrompt != "" {
		neg = strings.Trim(neg+", "+c.cfg.NegativePrompt, ", ")
	} else if p, ok := presets[c.cfg.Preset]; ok {
		neg = strings.Trim(neg+", "+p.Negative, ", ")
	}
	seed := r.Seed
	if seed <= 0 {
		seed = randomSeed()
	}
	j := Job{Prompt: prompt, Negative: neg, Frames: c.cfg.FramesFor(r.Seconds), FPS: c.cfg.FPS, Steps: c.cfg.Steps, CFG: c.cfg.CFG,
		Seed: seed, Prefix: "lounge/clip"}
	if len(r.Image) > 0 {
		if !c.cfg.CanAnimate() {
			return Result{}, errors.New("this video generator can't animate pictures")
		}
		j.Width, j.Height = c.cfg.SizeFor(r.ImageWidth, r.ImageHt)
		name, err := c.upload(ctx, r.Image)
		if err != nil {
			return Result{}, err
		}
		j.Image = name
	} else {
		if !c.cfg.CanImagine() {
			return Result{}, errors.New("this video generator only animates pictures; pick a picture and choose Animate")
		}
		j.Width, j.Height = c.cfg.Size(r.Shape)
	}
	wf, err := c.cfg.buildWorkflow(j)
	if err != nil {
		return Result{}, err
	}
	id, err := c.submit(ctx, wf)
	if err != nil {
		return Result{}, err
	}
	out, err := c.wait(ctx, id, r.Progress)
	if err != nil {
		return Result{}, err
	}
	data, ext, err := c.download(ctx, out)
	if err != nil {
		return Result{}, err
	}
	c.forget(id)
	if c.cfg.FreeMemory {
		_ = c.Free(context.WithoutCancel(ctx)) // a courtesy to the server: the video is done either way
	}
	model := c.cfg.Model
	if model == "" {
		model = c.cfg.Checkpoint
	}
	if model == "" {
		model = c.cfg.Label()
	}
	if c.cfg.Preset != PresetCustom {
		j.Width, j.Height = c.cfg.upscaled(j.Width, j.Height)
	}
	return Result{Data: data, Ext: ext, Width: j.Width, Height: j.Height, Frames: j.Frames, FPS: j.FPS, Seed: seed, Model: model}, nil
}

func randomSeed() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:])>>14) + 1 // stays well inside JSON's safe integers
}

// upload sends the picture to ComfyUI's input folder.
func (c *Client) upload(ctx context.Context, img []byte) (string, error) {
	var b [8]byte
	_, _ = rand.Read(b[:])
	name := "lounge-" + hex.EncodeToString(b[:]) + imageExt(img)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("image", name)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(img); err != nil {
		return "", err
	}
	if err := mw.WriteField("type", "input"); err != nil {
		return "", err
	}
	if err := mw.WriteField("overwrite", "true"); err != nil {
		return "", err
	}
	mw.Close()
	var out struct {
		Name      string `json:"name"`
		Subfolder string `json:"subfolder"`
	}
	if err := c.do(ctx, http.MethodPost, "/upload/image", mw.FormDataContentType(), &body, &out); err != nil {
		return "", fmt.Errorf("sending the picture: %w", err)
	}
	if out.Name == "" {
		return "", fmt.Errorf("%s didn't accept the picture", c.cfg.Name)
	}
	if out.Subfolder != "" {
		return out.Subfolder + "/" + out.Name, nil
	}
	return out.Name, nil
}

func imageExt(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return ".jpg"
	case bytes.HasPrefix(b, []byte("GIF8")):
		return ".gif"
	case len(b) > 12 && string(b[8:12]) == "WEBP":
		return ".webp"
	}
	return ".png"
}

// submit queues the workflow and returns its prompt id.
func (c *Client) submit(ctx context.Context, wf Workflow) (string, error) {
	body, _ := json.Marshal(map[string]any{"prompt": wf, "client_id": "lounge"})
	var out struct {
		PromptID string `json:"prompt_id"`
	}
	if err := c.do(ctx, http.MethodPost, "/prompt", "application/json", bytes.NewReader(body), &out); err != nil {
		return "", err
	}
	if out.PromptID == "" {
		return "", fmt.Errorf("%s didn't queue the video", c.cfg.Name)
	}
	return out.PromptID, nil
}

type fileRef struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

// wait polls /history until the job finishes and returns its clip.
func (c *Client) wait(ctx context.Context, id string, progress func(string, int)) (fileRef, error) {
	lastState := ""
	tick := time.NewTicker(c.PollEvery)
	defer tick.Stop()
	for {
		var hist map[string]struct {
			Outputs map[string]map[string]json.RawMessage `json:"outputs"`
			Status  struct {
				StatusStr string              `json:"status_str"`
				Completed bool                `json:"completed"`
				Messages  [][]json.RawMessage `json:"messages"`
			} `json:"status"`
		}
		err := c.do(ctx, http.MethodGet, "/history/"+url.PathEscape(id), "", nil, &hist)
		if err != nil && ctx.Err() == nil {
			return fileRef{}, err
		}
		if h, ok := hist[id]; ok && err == nil {
			if h.Status.StatusStr == "error" {
				return fileRef{}, executionError(h.Status.Messages)
			}
			if h.Status.Completed || h.Status.StatusStr == "success" {
				if f, ok := pickClip(h.Outputs); ok {
					return f, nil
				}
				return fileRef{}, errors.New("the workflow finished without saving a video (it needs a SaveVideo, SaveAnimatedWEBP or Video Combine node)")
			}
		}
		if progress != nil && err == nil {
			if state, ahead := c.position(ctx, id); state != "" && state+fmt.Sprint(ahead) != lastState {
				lastState = state + fmt.Sprint(ahead)
				progress(state, ahead)
			}
		}
		select {
		case <-ctx.Done():
			c.cancel(id)
			return fileRef{}, fmt.Errorf("the video took too long or was stopped: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// position reports whether a job is "queued" (and how many are ahead) or "running".
func (c *Client) position(ctx context.Context, id string) (string, int) {
	var q struct {
		Running [][]json.RawMessage `json:"queue_running"`
		Pending [][]json.RawMessage `json:"queue_pending"`
	}
	if c.do(ctx, http.MethodGet, "/queue", "", nil, &q) != nil {
		return "", 0
	}
	idOf := func(item []json.RawMessage) string {
		var s string
		if len(item) > 1 {
			_ = json.Unmarshal(item[1], &s) // unreadable: no id
		}
		return s
	}
	for _, it := range q.Running {
		if idOf(it) == id {
			return "running", 0
		}
	}
	type pend struct {
		num float64
		id  string
	}
	var ps []pend
	for _, it := range q.Pending {
		var n float64
		if len(it) > 0 {
			_ = json.Unmarshal(it[0], &n) // unreadable: first in line
		}
		ps = append(ps, pend{n, idOf(it)})
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].num < ps[j].num })
	for i, p := range ps {
		if p.id == id {
			return "queued", i + len(q.Running)
		}
	}
	return "", 0
}

// pickClip finds the video among a job's outputs. SaveVideo lists it under
// "images" (with "animated"), VideoHelperSuite under "gifs".
func pickClip(outputs map[string]map[string]json.RawMessage) (fileRef, bool) {
	rank := map[string]int{".mp4": 4, ".webm": 3, ".webp": 2, ".gif": 1}
	var best fileRef
	bestRank := 0
	ids := make([]string, 0, len(outputs))
	for id := range outputs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, raw := range outputs[id] {
			var files []fileRef
			if json.Unmarshal(raw, &files) != nil {
				continue
			}
			for _, f := range files {
				if f.Type == "temp" && bestRank > 0 {
					continue
				}
				if r := rank[strings.ToLower(path.Ext(f.Filename))]; r > bestRank {
					best, bestRank = f, r
				}
			}
		}
	}
	return best, bestRank > 0
}

// download fetches the clip and checks it really is one.
func (c *Client) download(ctx context.Context, f fileRef) ([]byte, string, error) {
	q := url.Values{"filename": {f.Filename}, "subfolder": {f.Subfolder}, "type": {f.Type}}
	req, err := c.request(ctx, http.MethodGet, "/view?"+q.Encode(), "", nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("downloading the video: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("downloading the video: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxClipBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("downloading the video: %w", err)
	}
	if len(data) > MaxClipBytes {
		return nil, "", errors.New("the video is larger than 64 MB")
	}
	ext := SniffClip(data)
	if ext == "" {
		return nil, "", errors.New("ComfyUI returned something that isn't a video")
	}
	return data, ext, nil
}

// SniffClip identifies a clip by its first bytes: mp4, webm, webp or gif.
func SniffClip(b []byte) string {
	switch {
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		return "mp4"
	case bytes.HasPrefix(b, []byte{0x1A, 0x45, 0xDF, 0xA3}):
		return "webm"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "gif"
	}
	return ""
}

// cancel takes a job out of the queue, or stops it if it's running.
func (c *Client) cancel(id string) {
	ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	body, _ := json.Marshal(map[string]any{"delete": []string{id}})
	_ = c.do(ctx, http.MethodPost, "/queue", "application/json", bytes.NewReader(body), nil)
	if state, _ := c.position(ctx, id); state == "running" {
		body, _ = json.Marshal(map[string]any{"prompt_id": id}) // newer ComfyUI only stops this job
		_ = c.do(ctx, http.MethodPost, "/interrupt", "application/json", bytes.NewReader(body), nil)
	}
	c.forget(id)
}

// forget removes a finished job from ComfyUI's history list.
func (c *Client) forget(id string) {
	ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	body, _ := json.Marshal(map[string]any{"delete": []string{id}})
	_ = c.do(ctx, http.MethodPost, "/history", "application/json", bytes.NewReader(body), nil)
}

// Free unloads models and frees GPU memory on the ComfyUI machine.
func (c *Client) Free(ctx context.Context) error {
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	body, _ := json.Marshal(map[string]any{"unload_models": true, "free_memory": true})
	return c.do(ctx, http.MethodPost, "/free", "application/json", bytes.NewReader(body), nil)
}

// ProbeResult is what "Check connection" shows.
type ProbeResult struct {
	Version  string   `json:"version,omitempty"`
	GPU      string   `json:"gpu,omitempty"`
	VRAMGB   float64  `json:"vram_gb,omitempty"`
	FreeGB   float64  `json:"vram_free_gb,omitempty"`
	Models   []string `json:"models,omitempty"`        // files for the model setting
	Encoders []string `json:"text_encoders,omitempty"` // files for the text encoder setting
	VAEs     []string `json:"vaes,omitempty"`
	// Files are all the model files ComfyUI has, by kind (see ModelKinds).
	Files    map[string][]string `json:"files,omitempty"`
	Missing  []string            `json:"missing_nodes,omitempty"` // nodes the workflow needs that ComfyUI lacks
	Problems []string            `json:"problems,omitempty"`      // e.g. a model file that isn't there
}

// Probe checks the server, the nodes the workflow needs, and the model files.
func (c *Client) Probe(ctx context.Context) (ProbeResult, error) {
	var res ProbeResult
	var stats struct {
		System struct {
			Version string `json:"comfyui_version"`
		} `json:"system"`
		Devices []struct {
			Name      string  `json:"name"`
			VRAMTotal float64 `json:"vram_total"`
			VRAMFree  float64 `json:"vram_free"`
		} `json:"devices"`
	}
	if err := c.do(ctx, http.MethodGet, "/system_stats", "", nil, &stats); err != nil {
		return res, err
	}
	res.Version = stats.System.Version
	if len(stats.Devices) > 0 {
		d := stats.Devices[0]
		res.GPU = d.Name
		res.VRAMGB = math1(d.VRAMTotal / (1 << 30))
		res.FreeGB = math1(d.VRAMFree / (1 << 30))
	}

	var nodes []string
	var wf Workflow
	var err error
	switch {
	case c.cfg.Preset != PresetCustom:
		nodes = append(append([]string(nil), presets[c.cfg.Preset].Nodes...), c.cfg.extraNodes()...)
	default:
		for _, src := range []string{c.cfg.Workflow, c.cfg.ImageWorkflow} {
			if src == "" {
				continue
			}
			if wf, err = fillWorkflow(src, Job{Prompt: "x", Image: "x.png", Width: 512, Height: 512, Frames: 9, FPS: 8, Steps: 1, CFG: 1, Seed: 1}); err == nil {
				nodes = append(nodes, wf.nodeTypes()...)
			}
		}
	}
	info := map[string]json.RawMessage{}
	if err := c.do(ctx, http.MethodGet, "/object_info", "", nil, &info); err != nil {
		return res, err
	}
	seen := map[string]bool{}
	for _, n := range nodes {
		if _, ok := info[n]; !ok && !seen[n] {
			seen[n] = true
			res.Missing = append(res.Missing, n)
		}
	}
	sort.Strings(res.Missing)
	if files, err := c.ListModels(ctx); err == nil {
		res.Files = files
	} else {
		res.Files = modelsFromInfo(info)
	}
	if p, ok := presets[c.cfg.Preset]; ok {
		res.Models = choices(info[p.ModelNode], p.ModelInput)
		res.Encoders = choices(info[p.EncoderNode], "clip_name")
		if c.cfg.Preset == PresetWan22 {
			res.VAEs = choices(info["VAELoader"], "vae_name")
		}
	}
	labels := map[string]string{"model": "model", "checkpoints": "model", "diffusion_models": "model", "text_encoders": "text encoder", "vae": "VAE",
		"loras": "LoRA", "upscale_models": "upscale model", "latent_upscale_models": "latent upscale model",
		"audio_encoders": "audio encoder", "clip_vision": "CLIP vision model", "controlnet": "ControlNet"}
	if len(res.Files["checkpoints"])+len(res.Files["diffusion_models"]) > 0 {
		res.Files["model"] = append(append([]string(nil), res.Files["checkpoints"]...), res.Files["diffusion_models"]...)
	}
	for _, f := range c.cfg.files() {
		list, known := res.Files[f[0]]
		if known && !contains(list, f[1]) {
			res.Problems = append(res.Problems, fmt.Sprintf("the %s %q isn't on the ComfyUI machine", labels[f[0]], f[1]))
		}
	}
	delete(res.Files, "model")
	if len(res.Missing) > 0 {
		res.Problems = append(res.Problems, "ComfyUI is missing nodes this workflow needs: "+strings.Join(res.Missing, ", ")+
			" (update ComfyUI, or install the custom nodes)")
	}
	return res, nil
}

func math1(v float64) float64 { return float64(int(v*10+0.5)) / 10 }

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// choices reads a dropdown's options from /object_info. Older ComfyUI sends
// [["a","b"], {...}], newer sends ["COMBO", {"options": ["a","b"]}].
func choices(raw json.RawMessage, input string) []string {
	var node struct {
		Input struct {
			Required map[string][]json.RawMessage `json:"required"`
		} `json:"input"`
	}
	if json.Unmarshal(raw, &node) != nil {
		return nil
	}
	spec := node.Input.Required[input]
	if len(spec) == 0 {
		return nil
	}
	var list []string
	if json.Unmarshal(spec[0], &list) == nil {
		return list
	}
	if len(spec) > 1 {
		var opts struct {
			Options []string `json:"options"`
		}
		if json.Unmarshal(spec[1], &opts) == nil {
			return opts.Options
		}
	}
	return nil
}

func (c *Client) request(ctx context.Context, method, p, ctype string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.URL+p, body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if c.cfg.Username != "" || c.cfg.Password != "" {
		req.SetBasicAuth(c.cfg.Username, c.cfg.Password)
	}
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	return req, nil
}

func (c *Client) do(ctx context.Context, method, p, ctype string, body io.Reader, out any) error {
	req, err := c.request(ctx, method, p, ctype, body)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("can't reach %s: %w", c.cfg.Name, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%s rejected the login or API key", c.cfg.Name)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s has no ComfyUI API at %s (is the address right?)", c.cfg.Name, strings.SplitN(p, "?", 2)[0])
	case resp.StatusCode == http.StatusBadRequest && p == "/prompt":
		return promptError(data)
	case resp.StatusCode >= 300:
		return fmt.Errorf("%s returned HTTP %d: %s", c.cfg.Name, resp.StatusCode, short(string(data)))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s sent an unexpected response (is it ComfyUI?): %w", c.cfg.Name, err)
	}
	return nil
}

func short(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// promptError explains why ComfyUI refused a workflow.
func promptError(data []byte) error {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Details string `json:"details"`
		} `json:"error"`
		NodeErrors map[string]struct {
			ClassType string `json:"class_type"`
			Errors    []struct {
				Message   string `json:"message"`
				Details   string `json:"details"`
				ExtraInfo struct {
					InputName string `json:"input_name"`
				} `json:"extra_info"`
			} `json:"errors"`
		} `json:"node_errors"`
	}
	if json.Unmarshal(data, &e) != nil {
		return fmt.Errorf("ComfyUI refused the workflow: %s", short(string(data)))
	}
	if strings.Contains(e.Error.Message, "does not exist") || e.Error.Type == "missing_node_type" {
		return fmt.Errorf("ComfyUI is missing a node (%s); update ComfyUI or install the custom nodes", short(e.Error.Details+" "+e.Error.Message))
	}
	var parts []string
	for _, ne := range e.NodeErrors {
		for _, x := range ne.Errors {
			if strings.Contains(x.Message, "not in list") {
				val := x.Details
				if i := strings.Index(val, ": '"); i >= 0 {
					val = strings.SplitN(val[i+3:], "'", 2)[0]
				}
				parts = append(parts, fmt.Sprintf("%s: the file %q isn't on the ComfyUI machine", ne.ClassType, val))
				continue
			}
			parts = append(parts, strings.TrimSpace(ne.ClassType+": "+x.Message+" "+x.Details))
		}
	}
	sort.Strings(parts)
	if len(parts) == 0 {
		parts = append(parts, strings.TrimSpace(e.Error.Message+" "+e.Error.Details))
	}
	return errors.New("ComfyUI refused the workflow: " + short(strings.Join(parts, "; ")))
}

// executionError explains why a running job failed.
func executionError(msgs [][]json.RawMessage) error {
	for _, m := range msgs {
		if len(m) < 2 {
			continue
		}
		var kind string
		_ = json.Unmarshal(m[0], &kind) // unreadable: skipped
		if kind != "execution_error" {
			continue
		}
		var d struct {
			NodeType string `json:"node_type"`
			Message  string `json:"exception_message"`
			Type     string `json:"exception_type"`
		}
		_ = json.Unmarshal(m[1], &d) // unreadable: reported without details
		msg := strings.TrimSpace(d.Message)
		low := strings.ToLower(msg + " " + d.Type)
		if strings.Contains(low, "out of memory") || strings.Contains(low, "outofmemory") {
			return errors.New("the ComfyUI machine ran out of GPU memory; try a smaller size or a shorter clip, or turn on freeing memory after each video")
		}
		return fmt.Errorf("ComfyUI failed in %s: %s", d.NodeType, short(msg))
	}
	return errors.New("ComfyUI couldn't make the video")
}
