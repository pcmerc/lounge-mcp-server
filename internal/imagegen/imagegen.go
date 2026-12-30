// Package imagegen talks to Stable Diffusion servers. It supports the
// AUTOMATIC1111 web UI API (/sdapi/v1/...), which Forge, reForge and SD.Next
// also implement. Start those servers with --api (and --listen to reach them
// from another machine).
package imagegen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"mcpserver/internal/netguard"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	KindA1111 = "a1111"

	maxImageBytes = 25 << 20
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Config describes one image generator. Admins manage these in the Lounge.
type Config struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"` // a1111 (also Forge, reForge, SD.Next)
	URL      string `json:"url"`  // e.g. http://172.21.5.80:7860
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"` // for --api-auth; never shown to non-admins

	Checkpoint     string  `json:"checkpoint,omitempty"` // model to switch to; empty = whatever is loaded
	Width          int     `json:"width,omitempty"`      // square size; default 512 (use 1024 for SDXL)
	Steps          int     `json:"steps,omitempty"`      // default 25
	CFGScale       float64 `json:"cfg_scale,omitempty"`  // default 7
	Sampler        string  `json:"sampler,omitempty"`
	NegativePrompt string  `json:"negative_prompt,omitempty"` // always appended to requests
	PromptPrefix   string  `json:"prompt_prefix,omitempty"`   // e.g. quality tags added to every prompt
	TimeoutSec     int     `json:"timeout_seconds,omitempty"` // default 300

	// More defaults (empty or zero: the server's own setting).
	Scheduler       string  `json:"scheduler,omitempty"`   // e.g. Karras, Exponential (A1111 1.9+, Forge)
	ClipSkip        int     `json:"clip_skip,omitempty"`   // 1-12; 2 suits many anime models
	VAE             string  `json:"vae,omitempty"`         // e.g. sdxl_vae.safetensors; "None" = the model's own
	HiresFix        bool    `json:"hires_fix,omitempty"`   // make it small, then upscale with detail
	HiresScale      float64 `json:"hires_scale,omitempty"` // default 1.5
	HiresUpscaler   string  `json:"hires_upscaler,omitempty"`
	HiresSteps      int     `json:"hires_steps,omitempty"`   // 0 = same as steps
	HiresDenoise    float64 `json:"hires_denoise,omitempty"` // default 0.5
	RestoreFaces    bool    `json:"restore_faces,omitempty"`
	Tiling          bool    `json:"tiling,omitempty"`            // seamless textures
	Refiner         string  `json:"refiner,omitempty"`           // SDXL refiner checkpoint
	RefinerSwitchAt float64 `json:"refiner_switch_at,omitempty"` // 0-1, default 0.8

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the config and fills in defaults.
func (c *Config) Validate() error {
	if err := netguard.CheckURL(c.URL); err != nil {
		return err
	}
	c.Name = strings.TrimSpace(c.Name)
	if !nameRe.MatchString(c.Name) {
		return errors.New("name must be 1-64 letters, digits, '-' or '_'")
	}
	if c.Kind == "" {
		c.Kind = KindA1111
	}
	if c.Kind != KindA1111 {
		return fmt.Errorf("unsupported kind %q (supported: %s)", c.Kind, KindA1111)
	}
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("url must look like http://host:7860")
	}
	c.URL = strings.TrimRight(u.String(), "/")
	switch {
	case c.Width == 0:
		c.Width = 512
	case c.Width < 256 || c.Width > 2048:
		return errors.New("width must be between 256 and 2048")
	}
	c.Width = c.Width / 64 * 64
	switch {
	case c.Steps == 0:
		c.Steps = 25
	case c.Steps < 1 || c.Steps > 150:
		return errors.New("steps must be between 1 and 150")
	}
	switch {
	case c.CFGScale == 0:
		c.CFGScale = 7
	case c.CFGScale < 1 || c.CFGScale > 30:
		return errors.New("cfg_scale must be between 1 and 30")
	}
	if c.TimeoutSec <= 0 {
		c.TimeoutSec = 300
	}
	if len(c.NegativePrompt) > 2000 || len(c.PromptPrefix) > 1000 {
		return errors.New("prompt prefix or negative prompt is too long")
	}
	for _, n := range []string{c.Sampler, c.Scheduler, c.VAE, c.HiresUpscaler, c.Refiner, c.Checkpoint} {
		if len(n) > 200 || strings.ContainsAny(n, "\r\n") {
			return errors.New("sampler, scheduler, VAE, upscaler and model names must be one line")
		}
	}
	switch {
	case c.ClipSkip < 0 || c.ClipSkip > 12:
		return errors.New("clip skip must be between 1 and 12")
	case c.HiresScale != 0 && (c.HiresScale < 1 || c.HiresScale > 4):
		return errors.New("hires scale must be between 1 and 4")
	case c.HiresSteps < 0 || c.HiresSteps > 150:
		return errors.New("hires steps must be between 0 and 150")
	case c.HiresDenoise < 0 || c.HiresDenoise > 1:
		return errors.New("hires denoising must be between 0 and 1")
	case c.RefinerSwitchAt < 0 || c.RefinerSwitchAt > 1:
		return errors.New("refiner switch must be between 0 and 1")
	}
	return nil
}

// Options are settings for one picture; zero values use the generator's
// defaults. People set them in "More options"; bots through generate_image
// or "[image: … | seed=…]". The settings a picture was made with are kept
// with it, so the same seed can make another like it.
type Options struct {
	Seed              int64   `json:"seed,omitempty"`               // 0 or -1: random
	VariationSeed     int64   `json:"variation_seed,omitempty"`     // with VariationStrength: a nearby picture
	VariationStrength float64 `json:"variation_strength,omitempty"` // 0-1; small = close to Seed's picture
	Steps             int     `json:"steps,omitempty"`
	CFGScale          float64 `json:"cfg_scale,omitempty"`
	Sampler           string  `json:"sampler,omitempty"`
	Scheduler         string  `json:"scheduler,omitempty"`
	Width             int     `json:"width,omitempty"` // with Height: exact size, instead of a shape
	Height            int     `json:"height,omitempty"`
	ClipSkip          int     `json:"clip_skip,omitempty"`
	HiresFix          *bool   `json:"hires_fix,omitempty"`
	HiresScale        float64 `json:"hires_scale,omitempty"`
	Denoise           float64 `json:"denoising_strength,omitempty"` // hires fix
	RestoreFaces      *bool   `json:"restore_faces,omitempty"`
	Tiling            *bool   `json:"tiling,omitempty"`
}

var optNameRe = regexp.MustCompile(`^[\pL\pN _.+()\[\]/-]{1,100}$`)

// Validate checks a picture's settings (generous limits; servers check too).
func (o *Options) Validate() error {
	switch {
	case o.Seed < -1 || o.Seed > 1<<53 || o.VariationSeed < -1 || o.VariationSeed > 1<<53:
		return errors.New("seeds are whole numbers from 0 up (or -1 for random)")
	case o.VariationStrength < 0 || o.VariationStrength > 1:
		return errors.New("variation strength must be between 0 and 1")
	case o.Steps < 0 || o.Steps > 150:
		return errors.New("steps must be between 1 and 150")
	case o.CFGScale < 0 || o.CFGScale > 30:
		return errors.New("guidance (CFG) must be between 1 and 30")
	case (o.Width != 0 || o.Height != 0) && (o.Width < 256 || o.Width > 2048 || o.Height < 256 || o.Height > 2048):
		return errors.New("width and height must both be between 256 and 2048")
	case o.ClipSkip < 0 || o.ClipSkip > 12:
		return errors.New("clip skip must be between 1 and 12")
	case o.HiresScale != 0 && (o.HiresScale < 1 || o.HiresScale > 2):
		return errors.New("hires scale must be between 1 and 2")
	case o.Denoise < 0 || o.Denoise > 1:
		return errors.New("denoising strength must be between 0 and 1")
	}
	for _, n := range []string{o.Sampler, o.Scheduler} {
		if n != "" && !optNameRe.MatchString(n) {
			return fmt.Errorf("%q isn't a sampler or scheduler name", n)
		}
	}
	if o.Width != 0 {
		o.Width, o.Height = round64(float64(o.Width)), round64(float64(o.Height))
	}
	return nil
}

// Public is what non-admins may see: no address or credentials.
func (c Config) Public() map[string]any {
	return map[string]any{"name": c.Name, "kind": c.Kind, "width": c.Width, "checkpoint": c.Checkpoint,
		"steps": c.Steps, "cfg_scale": c.CFGScale, "sampler": c.Sampler, "scheduler": c.Scheduler, "hires_fix": c.HiresFix}
}

// Shape is a picture orientation; sizes derive from the generator's width.
type Shape string

const (
	Square    Shape = "square"
	Portrait  Shape = "portrait"
	Landscape Shape = "landscape"
)

// Size returns pixel dimensions for a shape, rounded to multiples of 64
// and keeping roughly the same pixel count as the square size.
func (c *Config) Size(s Shape) (int, int) {
	base := c.Width
	long := round64(float64(base) * 1.25)
	short := round64(float64(base) * 0.8)
	switch s {
	case Portrait:
		return short, long
	case Landscape:
		return long, short
	default:
		return base, base
	}
}

func round64(v float64) int { return int(v/64+0.5) * 64 }

type Request struct {
	Prompt         string
	NegativePrompt string
	Shape          Shape
	Options
}

type Result struct {
	PNG    []byte
	Width  int
	Height int
	Seed   int64
	Model  string
	// Used is what the picture was made with (seed, steps, sampler, …), as
	// the server reports it, so it can be made again.
	Used Options
}

// Client calls one generator.
type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second}}
}

// Generate runs txt2img and returns a PNG.
func (c *Client) Generate(ctx context.Context, r Request) (Result, error) {
	prompt := strings.TrimSpace(r.Prompt)
	if prompt == "" {
		return Result{}, errors.New("a prompt is required")
	}
	if p := strings.TrimSpace(c.cfg.PromptPrefix); p != "" {
		prompt = p + ", " + prompt
	}
	neg := strings.TrimSpace(strings.Join(nonEmpty(r.NegativePrompt, c.cfg.NegativePrompt), ", "))
	if err := r.Options.Validate(); err != nil {
		return Result{}, err
	}
	o := r.Options
	w, h := c.cfg.Size(r.Shape)
	if o.Width != 0 {
		w, h = o.Width, o.Height
	}
	seed := o.Seed
	if seed <= 0 {
		seed = -1
	}
	steps, cfgScale := orInt(o.Steps, c.cfg.Steps), orFloat(o.CFGScale, c.cfg.CFGScale)
	sampler, scheduler := orStr(o.Sampler, c.cfg.Sampler), orStr(o.Scheduler, c.cfg.Scheduler)
	body := map[string]any{
		"prompt": prompt, "negative_prompt": neg,
		"width": w, "height": h, "steps": steps, "cfg_scale": cfgScale,
		"seed": seed, "batch_size": 1, "n_iter": 1,
		"send_images": true, "save_images": false,
	}
	if o.VariationStrength > 0 {
		vs := o.VariationSeed
		if vs <= 0 {
			vs = -1
		}
		body["subseed"], body["subseed_strength"] = vs, o.VariationStrength
	}
	if sampler != "" {
		body["sampler_name"] = sampler
	}
	if scheduler != "" {
		body["scheduler"] = scheduler
	}
	if boolOr(o.RestoreFaces, c.cfg.RestoreFaces) {
		body["restore_faces"] = true
	}
	if boolOr(o.Tiling, c.cfg.Tiling) {
		body["tiling"] = true
	}
	if boolOr(o.HiresFix, c.cfg.HiresFix) {
		body["enable_hr"] = true
		body["hr_scale"] = orFloat(o.HiresScale, orFloat(c.cfg.HiresScale, 1.5))
		body["denoising_strength"] = orFloat(o.Denoise, orFloat(c.cfg.HiresDenoise, 0.5))
		if c.cfg.HiresUpscaler != "" {
			body["hr_upscaler"] = c.cfg.HiresUpscaler
		}
		if c.cfg.HiresSteps > 0 {
			body["hr_second_pass_steps"] = c.cfg.HiresSteps
		}
	}
	if c.cfg.Refiner != "" {
		body["refiner_checkpoint"] = c.cfg.Refiner
		body["refiner_switch_at"] = orFloat(c.cfg.RefinerSwitchAt, 0.8)
	}
	override := map[string]any{}
	if c.cfg.Checkpoint != "" {
		override["sd_model_checkpoint"] = c.cfg.Checkpoint
	}
	if cs := orInt(o.ClipSkip, c.cfg.ClipSkip); cs > 0 {
		override["CLIP_stop_at_last_layers"] = cs
	}
	if c.cfg.VAE != "" {
		override["sd_vae"] = c.cfg.VAE
	}
	if len(override) > 0 {
		body["override_settings"] = override
		body["override_settings_restore_afterwards"] = false // avoid reloading the model every time
	}
	var out struct {
		Images []string `json:"images"`
		Info   string   `json:"info"`
	}
	if err := c.do(ctx, http.MethodPost, "/sdapi/v1/txt2img", body, &out); err != nil {
		return Result{}, err
	}
	if len(out.Images) == 0 {
		return Result{}, errors.New("the generator returned no image")
	}
	raw := out.Images[0]
	if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i > 0 {
		raw = raw[i+1:]
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return Result{}, fmt.Errorf("decoding image: %w", err)
	}
	pngBytes, iw, ih, err := normalizePNG(data)
	if err != nil {
		return Result{}, err
	}
	used := Options{Seed: seed, Steps: steps, CFGScale: cfgScale, Sampler: sampler, Scheduler: scheduler, ClipSkip: o.ClipSkip}
	if o.VariationStrength > 0 {
		used.VariationSeed, used.VariationStrength = o.VariationSeed, o.VariationStrength
	}
	if body["enable_hr"] == true {
		t := true
		used.HiresFix, used.HiresScale, used.Denoise = &t, body["hr_scale"].(float64), body["denoising_strength"].(float64)
	}
	res := Result{PNG: pngBytes, Width: iw, Height: ih, Seed: seed}
	var info struct {
		Seed            int64          `json:"seed"`
		Subseed         int64          `json:"subseed"`
		SubseedStrength float64        `json:"subseed_strength"`
		Steps           int            `json:"steps"`
		CFGScale        float64        `json:"cfg_scale"`
		Sampler         string         `json:"sampler_name"`
		ClipSkip        int            `json:"clip_skip"`
		ModelName       string         `json:"sd_model_name"`
		Extra           map[string]any `json:"extra_generation_params"`
	}
	if json.Unmarshal([]byte(out.Info), &info) == nil {
		if info.Seed > 0 {
			res.Seed = info.Seed
		}
		res.Model = info.ModelName
		if info.Steps > 0 {
			used.Steps = info.Steps
		}
		if info.CFGScale > 0 {
			used.CFGScale = info.CFGScale
		}
		if info.Sampler != "" {
			used.Sampler = info.Sampler
		}
		if sch, _ := info.Extra["Schedule type"].(string); sch != "" {
			used.Scheduler = sch
		}
		if info.ClipSkip > 1 {
			used.ClipSkip = info.ClipSkip
		}
		if used.VariationStrength > 0 && info.Subseed > 0 {
			used.VariationSeed = info.Subseed
		}
	}
	used.Seed = res.Seed
	res.Used = used
	return res, nil
}

func orInt(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

func orFloat(a, b float64) float64 {
	if a != 0 {
		return a
	}
	return b
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func boolOr(p *bool, def bool) bool {
	if p != nil {
		return *p
	}
	return def
}

// Inventory is what a server offers: its checkpoints, samplers and the
// checkpoint loaded right now.
type Inventory struct {
	Checkpoints []string `json:"checkpoints"`
	Samplers    []string `json:"samplers"`
	Schedulers  []string `json:"schedulers,omitempty"` // A1111 1.9+, Forge
	Upscalers   []string `json:"upscalers,omitempty"`  // for hires fix, incl. latent ones
	VAEs        []string `json:"vaes,omitempty"`
	// LoRAs and embeddings (textual inversions), by the names people type
	// in prompts: <lora:name:1> and the embedding's name. Names only: the
	// server also reports file paths and training metadata, which stay out.
	Loras      []string `json:"loras,omitempty"`
	Embeddings []string `json:"embeddings,omitempty"` // those that work with the loaded model
	Loaded     string   `json:"loaded,omitempty"`
	// Rescanned is true when the server looked through its models folder
	// again first (so files copied in since it started are listed).
	Rescanned bool `json:"rescanned"`
}

// Models lists the checkpoints and samplers the server offers.
func (c *Client) Models(ctx context.Context) (checkpoints, samplers []string, err error) {
	inv, err := c.Inventory(ctx, false)
	return inv.Checkpoints, inv.Samplers, err
}

// Inventory lists what the server offers. With rescan, it first asks the
// server to look for new checkpoint, LoRA and embedding files
// (/sdapi/v1/refresh-checkpoints and the like); servers without those
// endpoints are listed as they are.
func (c *Client) Inventory(ctx context.Context, rescan bool) (Inventory, error) {
	var inv Inventory
	if rescan {
		var ignored any
		if err := c.do(ctx, http.MethodPost, "/sdapi/v1/refresh-checkpoints", nil, &ignored); err == nil {
			inv.Rescanned = true
		} else if ctx.Err() != nil {
			return inv, ctx.Err()
		}
		for _, p := range []string{"/sdapi/v1/refresh-loras", "/sdapi/v1/refresh-embeddings"} {
			if err := c.do(ctx, http.MethodPost, p, nil, &ignored); err != nil && ctx.Err() != nil {
				return inv, ctx.Err()
			}
		}
	}
	var models []struct {
		Title     string `json:"title"`
		ModelName string `json:"model_name"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/sd-models", nil, &models); err != nil {
		return inv, err
	}
	seen := map[string]bool{}
	for _, m := range models {
		if m.Title != "" && !seen[m.Title] {
			seen[m.Title] = true
			inv.Checkpoints = append(inv.Checkpoints, m.Title)
		}
	}
	sort.Slice(inv.Checkpoints, func(i, j int) bool {
		return strings.ToLower(inv.Checkpoints[i]) < strings.ToLower(inv.Checkpoints[j])
	})
	var smp []struct {
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/samplers", nil, &smp); err == nil {
		for _, s := range smp {
			inv.Samplers = append(inv.Samplers, s.Name)
		}
	}
	var sch []struct {
		Name  string `json:"name"`
		Label string `json:"label"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/schedulers", nil, &sch); err == nil {
		for _, x := range sch {
			inv.Schedulers = append(inv.Schedulers, orStr(x.Label, x.Name))
		}
	}
	var latent, ups []struct {
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/latent-upscale-modes", nil, &latent); err == nil {
		for _, x := range latent {
			inv.Upscalers = append(inv.Upscalers, x.Name)
		}
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/upscalers", nil, &ups); err == nil {
		for _, x := range ups {
			if x.Name != "" && x.Name != "None" {
				inv.Upscalers = append(inv.Upscalers, x.Name)
			}
		}
	}
	var vaes []struct {
		Name string `json:"model_name"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/sd-vae", nil, &vaes); err == nil {
		for _, x := range vaes {
			inv.VAEs = append(inv.VAEs, x.Name)
		}
	}
	var loras []struct {
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/loras", nil, &loras); err == nil {
		names := make([]string, 0, len(loras))
		for _, x := range loras {
			names = append(names, x.Name)
		}
		inv.Loras = promptNames(names, false)
	}
	var emb struct {
		Loaded map[string]json.RawMessage `json:"loaded"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/embeddings", nil, &emb); err == nil {
		names := make([]string, 0, len(emb.Loaded))
		for n := range emb.Loaded {
			names = append(names, n)
		}
		inv.Embeddings = promptNames(names, true)
	}
	var opts struct {
		Checkpoint string `json:"sd_model_checkpoint"`
	}
	if err := c.do(ctx, http.MethodGet, "/sdapi/v1/options", nil, &opts); err == nil {
		inv.Loaded = opts.Checkpoint
	}
	return inv, nil
}

// maxNames caps a LoRA or embedding list (servers can hold thousands).
const maxNames = 2000

// promptNames keeps the names that can be typed into a prompt as they are
// (one short line, none of the characters prompts use for syntax), each
// once, sorted. An embedding is typed bare, so brackets would weight it
// instead; a LoRA sits inside <lora:…>, where they're fine.
func promptNames(names []string, bare bool) []string {
	bad := "<>:|{}\\"
	if bare {
		bad += "()[]"
	}
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if n == "" || len(n) > 200 || !utf8.ValidString(n) || strings.ContainsAny(n, bad) ||
			strings.IndexFunc(n, unicode.IsControl) >= 0 || strings.TrimSpace(n) != n || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	if len(out) > maxNames {
		out = out[:maxNames]
	}
	return out
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.URL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cfg.Username != "" || c.cfg.Password != "" {
		req.SetBasicAuth(c.cfg.Username, c.cfg.Password)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("can't reach %s: %w", c.cfg.Name, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 3*maxImageBytes/2))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%s rejected the username or password", c.cfg.Name)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s has no API at %s (start it with --api)", c.cfg.Name, path)
	case resp.StatusCode >= 300:
		msg := strings.TrimSpace(string(data))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		return fmt.Errorf("%s returned HTTP %d: %s", c.cfg.Name, resp.StatusCode, msg)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s sent an unexpected response: %w", c.cfg.Name, err)
	}
	return nil
}

// normalizePNG checks the bytes really are an image and re-encodes anything
// that isn't PNG, so only clean PNGs are ever stored and served.
func normalizePNG(data []byte) ([]byte, int, int, error) {
	if len(data) > maxImageBytes {
		return nil, 0, 0, errors.New("the image is too large")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("the generator didn't return a valid image: %w", err)
	}
	if cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, 0, 0, errors.New("the image is too large")
	}
	if format == "png" {
		return data, cfg.Width, cfg.Height, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), cfg.Width, cfg.Height, nil
}

func nonEmpty(vals ...string) []string {
	var out []string
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}
