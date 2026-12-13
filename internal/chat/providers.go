package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"mcpserver/internal/netguard"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/llm"
)

// Model providers: where bots' models run. Admins add them in the Lounge
// (Admin → Model providers): Anthropic, OpenAI, any OpenAI-compatible service
// (OpenRouter, Groq, Mistral, Together, Gemini's OpenAI endpoint, LM Studio,
// vLLM, text-generation-webui...), or another Ollama server. Each has a name,
// which is the backend bots choose. Providers set with environment variables
// at startup (ANTHROPIC_API_KEY, ...) keep working; one added here with the
// same name takes its place.
//
// Every model call goes through a meter that counts tokens (per provider,
// bot and person, per day and month) and enforces the provider's daily and
// monthly limits, so a busy room can't run up an unexpected bill.

const providerPrefix = "provider."

var providerNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Provider is one place models run.
type Provider struct {
	Name         string   `json:"name"`            // what bots choose as their backend
	Kind         string   `json:"kind"`            // anthropic, openai (or compatible), ollama
	Label        string   `json:"label,omitempty"` // shown to people, e.g. "Anthropic"
	BaseURL      string   `json:"base_url,omitempty"`
	APIKey       string   `json:"api_key,omitempty"` // never sent back to the browser
	DefaultModel string   `json:"default_model,omitempty"`
	Models       []string `json:"models,omitempty"` // offered in the bot editor (from Check connection)
	// Cloud marks a service outside your network: conversations with its
	// bots are sent there, and people see a label saying so.
	Cloud bool `json:"cloud"`
	// Limits, in tokens (input + output); 0 = no limit.
	DailyTokens   int64 `json:"daily_tokens,omitempty"`
	MonthlyTokens int64 `json:"monthly_tokens,omitempty"`
	// Prices in dollars per million tokens, only for the usage estimate.
	PriceIn  float64 `json:"price_in,omitempty"`
	PriceOut float64 `json:"price_out,omitempty"`
	// Prompt caching (promptcache.go): "" off (the default), "on" (five
	// minutes), "long" (an hour, Anthropic). OpenAI caches on its own
	// either way; off only stops sending the cache marks and key.
	Cache string `json:"cache,omitempty"`
	// The prices of cached input, per million tokens; 0 = the usual share
	// of PriceIn (reads 10%, or 50% for OpenAI; writes 125%, or 200% for
	// an hour's Anthropic cache; OpenAI reports writes from GPT-5.6 on).
	PriceCacheRead  float64 `json:"price_cache_read,omitempty"`
	PriceCacheWrite float64 `json:"price_cache_write,omitempty"`
	// Reusing answers to identical requests (reuse.go): "" an hour, "10m",
	// "24h", "off"; kept in memory ("") or sealed in the database
	// ("stored").
	Reuse      string `json:"reuse,omitempty"`
	ReuseStore string `json:"reuse_store,omitempty"`
	// TimeoutSec is how long one request may take, in seconds (0 = the
	// default, 5 minutes). Slow local models on big prompts may need more;
	// a lower limit fails fast when a service hangs.
	TimeoutSec int `json:"timeout_seconds,omitempty"`
	// MaxConcurrent is how many requests may run on it at once (0 = no
	// limit). The rest wait in line here, where waiting doesn't count
	// against the time limit and people see that the bot is waiting.
	MaxConcurrent int `json:"max_concurrent,omitempty"`
	// ContextLength (Ollama) is the context window to load models with, in
	// tokens (num_ctx; 0 = the server's own, often 2048 or 4096, which a
	// bot's instructions plus a long conversation can overflow).
	ContextLength int       `json:"context_length,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

const (
	defaultProviderTimeout = 5 * time.Minute
	minProviderTimeout     = 10
	maxProviderTimeout     = 3600
)

// Timeout is how long one request to this provider may take.
func (p Provider) Timeout() time.Duration {
	if p.TimeoutSec <= 0 {
		return defaultProviderTimeout
	}
	return time.Duration(p.TimeoutSec) * time.Second
}

func (p *Provider) normalize() error {
	if err := netguard.CheckURL(p.BaseURL); err != nil {
		return inputErr("%v", err)
	}
	p.Name = strings.ToLower(strings.TrimSpace(p.Name))
	if !providerNameRe.MatchString(p.Name) || p.Name == "echo" {
		return inputErr("the name must be 1-40 lowercase letters, digits, - or _ (it's what bots choose)")
	}
	switch p.Kind {
	case llm.KindAnthropic, llm.KindOpenAI, llm.KindOllama, llm.KindOptillm:
	default:
		return inputErr("kind must be anthropic, openai, ollama or optillm")
	}
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if p.BaseURL != "" {
		u, err := url.Parse(p.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" {
			return inputErr("the address must look like https://api.example.com")
		}
		p.BaseURL = strings.TrimSuffix(p.BaseURL, "/v1") // the client adds /v1/...
	}
	p.APIKey = strings.TrimSpace(p.APIKey)
	switch {
	case p.Kind == llm.KindAnthropic && p.APIKey == "":
		return inputErr("enter the Anthropic API key (console.anthropic.com → API keys)")
	case p.Kind == llm.KindOpenAI && p.BaseURL == "" && p.APIKey == "":
		return inputErr("enter the OpenAI API key, or the address of an OpenAI-compatible server")
	case p.Kind == llm.KindOptillm && p.BaseURL == "":
		return inputErr("enter the optillm proxy's address, e.g. http://172.21.5.80:8000")
	case p.Kind == llm.KindOllama && p.BaseURL == "":
		return inputErr("enter the Ollama server's address, e.g. http://172.21.5.80:11434")
	}
	if strings.ContainsAny(p.APIKey, "\r\n ") || len(p.APIKey) > 500 {
		return inputErr("that API key doesn't look right")
	}
	p.Label = strings.TrimSpace(p.Label)
	if len(p.Label) > 60 || len(p.DefaultModel) > 200 {
		return inputErr("label or model name too long")
	}
	if p.DailyTokens < 0 || p.MonthlyTokens < 0 || p.PriceIn < 0 || p.PriceOut < 0 || p.PriceCacheRead < 0 || p.PriceCacheWrite < 0 {
		return inputErr("limits and prices can't be negative")
	}
	if p.Cache == providerCacheOldOff {
		p.Cache = ProviderCacheOff
	}
	switch p.Cache {
	case ProviderCacheOff, ProviderCacheOn, ProviderCacheLong:
	default:
		return inputErr("prompt caching must be on, long, or empty for off")
	}
	switch p.Reuse {
	case ReuseHour, ReuseShort, ReuseDay, ReuseOff:
	default:
		return inputErr("reusing answers must be 10m, 24h, off, or empty for an hour")
	}
	switch p.ReuseStore {
	case ReuseInMemory, ReuseStored:
	default:
		return inputErr("answers are kept in memory or stored")
	}
	if p.MaxConcurrent < 0 || p.MaxConcurrent > 64 {
		return inputErr("requests at once must be between 1 and 64 (or empty for no limit)")
	}
	if p.ContextLength != 0 && (p.ContextLength < 512 || p.ContextLength > 1<<20) {
		return inputErr("the context length must be between 512 and 1048576 tokens (or empty for the server's own)")
	}
	if p.ContextLength != 0 && p.Kind != "" && p.Kind != llm.KindOllama {
		p.ContextLength = 0 // other APIs set it on the server
	}
	if p.TimeoutSec != 0 && (p.TimeoutSec < minProviderTimeout || p.TimeoutSec > maxProviderTimeout) {
		return inputErr("the time limit must be between %d and %d seconds (or empty for the default, 300)", minProviderTimeout, maxProviderTimeout)
	}
	if len(p.Models) > 2000 {
		p.Models = p.Models[:2000]
	}
	return nil
}

// LooksCloud guesses whether an address is outside your network.
func LooksCloud(kind, baseURL string) bool {
	if baseURL == "" {
		return kind != llm.KindOllama // api.anthropic.com, api.openai.com
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return true
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
	}
	return !(host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".lan") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".home.arpa") || !strings.Contains(host, "."))
}

// Redacted is what admins see: no API key.
func (p Provider) Redacted() map[string]any {
	b, _ := json.Marshal(p)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	delete(out, "api_key")
	out["has_api_key"] = p.APIKey != ""
	out["managed"] = true
	return out
}

// Providers lists the providers added in the Lounge.
func (s *Service) Providers() []Provider {
	var out []Provider
	for k, v := range s.settingValues() {
		if !strings.HasPrefix(k, providerPrefix) || v == "" {
			continue
		}
		var p Provider
		if json.Unmarshal([]byte(v), &p) == nil && p.Name != "" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Service) provider(name string) (Provider, bool) {
	v := s.settingValues()[providerPrefix+name]
	if v == "" {
		return Provider{}, false
	}
	var p Provider
	return p, json.Unmarshal([]byte(v), &p) == nil
}

// SaveProvider adds or changes a provider. An empty API key keeps the saved one.
func (s *Service) SaveProvider(ctx context.Context, p Provider) (Provider, error) {
	old, had := s.provider(strings.ToLower(strings.TrimSpace(p.Name)))
	if had && p.APIKey == "" && old.Kind == p.Kind && sameServer(old.BaseURL, strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"), "/v1")) {
		p.APIKey = old.APIKey
	}
	if err := p.normalize(); err != nil {
		return Provider{}, err
	}
	p.UpdatedAt = time.Now().UTC()
	b, _ := json.Marshal(p)
	if err := s.store.SetSetting(ctx, providerPrefix+p.Name, string(b)); err != nil {
		return Provider{}, err
	}
	s.forgetSettings()
	if had && (old.Reuse != p.Reuse || old.ReuseStore != p.ReuseStore) {
		s.ClearReusedAnswers(ctx) // turned off, or kept elsewhere: none left behind (reuse.go)
	}
	return p, nil
}

// DeleteProvider removes a provider; bots still using it are refused.
func (s *Service) DeleteProvider(ctx context.Context, name string) error {
	if _, ok := s.provider(name); !ok {
		return ErrNotFound
	}
	bots, err := s.store.ListBots(ctx)
	if err != nil {
		return err
	}
	var users []string
	for _, b := range bots {
		if b.Backend == name {
			users = append(users, b.Label())
		}
	}
	if _, static := s.models[name]; len(users) > 0 && !static {
		verb := "uses"
		if len(users) > 1 {
			verb = "use"
		}
		return inputErr("%s still %s it; move them to another backend first", strings.Join(users, ", "), verb)
	}
	if err := s.store.SetSetting(ctx, providerPrefix+name, ""); err != nil {
		return err
	}
	s.forgetSettings()
	s.ClearReusedAnswers(ctx) // reuse.go
	return nil
}

// CheckProvider tests a provider's address and key by listing its models.
func (s *Service) CheckProvider(ctx context.Context, p Provider) ([]string, error) {
	if old, ok := s.provider(strings.ToLower(strings.TrimSpace(p.Name))); ok && p.APIKey == "" && old.Kind == p.Kind && sameServer(old.BaseURL, strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"), "/v1")) {
		p.APIKey = old.APIKey
	}
	if err := p.normalize(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return llm.ListModels(ctx, &http.Client{Timeout: 20 * time.Second}, p.Kind, p.BaseURL, p.APIKey)
}

// ---------------------------------------------------------------- backends

// Backend describes a backend bots can use, for the bot editor.
type Backend struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Label        string   `json:"label"`
	Cloud        bool     `json:"cloud"`
	DefaultModel string   `json:"default_model,omitempty"`
	Models       []string `json:"models,omitempty"`
	Managed      bool     `json:"managed"` // added in the Lounge (else set at startup)
}

// Backends lists every backend: providers added in the Lounge, and the ones
// set at startup (unless a provider with the same name replaced them).
func (s *Service) Backends() []Backend {
	seen := map[string]bool{}
	var out []Backend
	for _, p := range s.Providers() {
		seen[p.Name] = true
		out = append(out, Backend{Name: p.Name, Kind: p.Kind, Label: orLabel(p.Label, p.Kind), Cloud: p.Cloud,
			DefaultModel: p.DefaultModel, Models: p.Models, Managed: true})
	}
	for name, m := range s.models {
		if seen[name] {
			continue
		}
		if _, ok := m.(llm.ChatModel); !ok {
			continue
		}
		b := Backend{Name: name}
		switch v := m.(type) {
		case *llm.Anthropic:
			b.Kind, b.DefaultModel, b.Cloud = llm.KindAnthropic, v.Model, LooksCloud(llm.KindAnthropic, v.BaseURL)
		case *llm.OpenAI:
			b.Kind, b.DefaultModel, b.Cloud = llm.KindOpenAI, v.Model, LooksCloud(llm.KindOpenAI, v.BaseURL)
		case *llm.Ollama:
			b.Kind, b.DefaultModel, b.Cloud = llm.KindOllama, v.Model, LooksCloud(llm.KindOllama, v.BaseURL)
		default:
			b.Kind = "test"
		}
		b.Label = orLabel("", b.Kind)
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func orLabel(label, kind string) string {
	if label != "" {
		return label
	}
	return map[string]string{llm.KindAnthropic: "Anthropic", llm.KindOpenAI: "OpenAI-compatible", llm.KindOllama: "Ollama", llm.KindOptillm: "optillm proxy", "test": "Test (echo)"}[kind]
}

func (s *Service) backendNames() []string {
	var out []string
	for _, b := range s.Backends() {
		out = append(out, b.Name)
	}
	return out
}

// clientCache keeps one client per provider version.
var clientCache sync.Map // name|updated → llm.ChatModel

// providerClients: one HTTP client per time limit, shared by providers.
var providerClients sync.Map // time.Duration → *http.Client

func providerHTTP(d time.Duration) *http.Client {
	if c, ok := providerClients.Load(d); ok {
		return c.(*http.Client)
	}
	c, _ := providerClients.LoadOrStore(d, &http.Client{Timeout: d})
	return c.(*http.Client)
}

// modelTime is how long work that makes one model request to backend may
// run: at least floor, and longer if that provider's time limit is longer.
func (s *Service) modelTime(floor time.Duration, backends ...string) time.Duration {
	d := floor
	for _, b := range backends {
		if p, ok := s.provider(b); ok && p.Timeout()+30*time.Second > d {
			d = p.Timeout() + 30*time.Second
		}
	}
	return d
}

// replyTime bounds a whole background reply: ReplyTimeout, or longer when
// the bots' providers are allowed more time per request.
func (s *Service) replyTime(convID string, bots []Bot) time.Duration {
	names := make([]string, 0, len(bots))
	floor := s.ReplyTimeout
	for _, b := range bots {
		names = append(names, b.Backend)
		if s.codeActive(b, convID) && floor < codeReplyTime {
			floor = codeReplyTime // working in a code session: many commands
		}
	}
	return s.modelTime(floor, names...)
}

// codeReplyTime bounds a reply that works in a code session.
const codeReplyTime = 30 * time.Minute

// codeActive: the bot can work in this conversation's code session.
func (s *Service) codeActive(b Bot, convID string) bool {
	if !b.Code || !s.CodeOn() {
		return false
	}
	cs, ok := s.CodeSessionOf(convID)
	return ok && cs.Status != "failed"
}

// chatModel returns the model client for a backend, metered.
func (s *Service) chatModel(name string) (llm.ChatModel, bool) {
	if p, ok := s.provider(name); ok {
		key := name + "|" + p.UpdatedAt.String() + "|" + p.Timeout().String() + "|" + strconv.Itoa(p.ContextLength)
		c, ok := clientCache.Load(key)
		if !ok {
			switch p.Kind {
			case llm.KindAnthropic:
				c = &llm.Anthropic{APIKey: p.APIKey, Model: p.DefaultModel, BaseURL: p.BaseURL, Client: providerHTTP(p.Timeout())}
			case llm.KindOpenAI, llm.KindOptillm:
				c = &llm.OpenAI{APIKey: p.APIKey, Model: p.DefaultModel, BaseURL: p.BaseURL, Client: providerHTTP(p.Timeout())}
			default:
				c = &llm.Ollama{BaseURL: p.BaseURL, Model: p.DefaultModel, Client: providerHTTP(p.Timeout()), NumCtx: p.ContextLength}
			}
			clientCache.Store(key, c)
		}
		return &meter{svc: s, name: name, inner: c.(llm.ChatModel), limits: &p}, true
	}
	cm, ok := s.models[name].(llm.ChatModel)
	if !ok {
		return nil, false
	}
	return &meter{svc: s, name: name, inner: cm}, true
}

// ---------------------------------------------------------------- metering

type usageWhoKey struct{}

// withUsageWho records whose work model calls are, for the usage report.
func withUsageWho(ctx context.Context, who string) context.Context {
	return context.WithValue(ctx, usageWhoKey{}, who)
}

// ErrOverLimit is returned when a provider's token limit is used up.
var ErrOverLimit = errors.New("token limit reached")

// overLimitError reads as its own sentence but still matches ErrOverLimit.
type overLimitError struct{ msg string }

func (e overLimitError) Error() string        { return e.msg }
func (e overLimitError) Is(target error) bool { return target == ErrOverLimit }

func overLimit(format string, args ...any) error {
	return overLimitError{fmt.Sprintf(format, args...)}
}

type meter struct {
	svc    *Service
	name   string
	inner  llm.ChatModel
	limits *Provider
}

// Unload passes through to model servers that can drop a model.
func (m *meter) Unload(ctx context.Context, model string) error {
	if u, ok := m.inner.(llm.Unloader); ok {
		return u.Unload(ctx, model)
	}
	return errors.ErrUnsupported
}

// canUnload reports whether a metered model's server can drop a model.
func canUnload(cm llm.ChatModel) bool {
	if f, ok := cm.(*fallbackModel); ok {
		cm = f.current()
	}
	if m, ok := cm.(*meter); ok {
		_, ok = m.inner.(llm.Unloader)
		return ok
	}
	_, ok := cm.(llm.Unloader)
	return ok
}

// reloadedAt: when each backend|model was last reloaded after empty replies,
// so a model that's truly broken isn't reloaded over and over.
var reloadedAt sync.Map

const reloadCooldown = 3 * time.Minute

// reloadModel drops a model that keeps answering nothing, so the next
// request loads it afresh. False if it can't, or did so very recently.
func (s *Service) reloadModel(ctx context.Context, cm llm.ChatModel, backend, model string) bool {
	if !canUnload(cm) {
		return false
	}
	key := backend + "|" + model
	now := time.Now()
	if t, ok := reloadedAt.Load(key); ok && now.Sub(t.(time.Time)) < reloadCooldown {
		return false
	}
	reloadedAt.Store(key, now)
	uctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := cm.(llm.Unloader).Unload(uctx, model); err != nil {
		s.log.Printf("chat: couldn't unload %s on %s: %v", model, backend, err)
		return false
	}
	s.log.Printf("chat: unloaded %s on %s after empty replies; the next request loads it again", orStr(model, "the default model"), backend)
	return true
}

// Cost estimates what a usage row cost, in dollars: cached input at its own
// prices (promptcache.go).
func (p Provider) Cost(r UsageRow) float64 {
	read, write := p.PriceCacheRead, p.PriceCacheWrite
	if read == 0 {
		read = p.PriceIn * 0.1
		if p.Kind == llm.KindOpenAI {
			read = p.PriceIn * 0.5 // older models; newer ones charge less
		}
	}
	if write == 0 {
		write = p.PriceIn * 1.25 // OpenAI too, from GPT-5.6 on (earlier models report no writes)
		if p.Kind == llm.KindAnthropic && p.Cache == ProviderCacheLong {
			write = p.PriceIn * 2
		}
	}
	plain := max(r.InputTokens-r.CacheReadTokens-r.CacheWriteTokens, 0)
	return (float64(plain)*p.PriceIn + float64(r.CacheReadTokens)*read + float64(r.CacheWriteTokens)*write + float64(r.OutputTokens)*p.PriceOut) / 1e6
}

func periods(t time.Time) (day, month string) {
	t = t.UTC()
	return t.Format("2006-01-02"), t.Format("2006-01")
}

func (m *meter) Chat(ctx context.Context, req llm.ChatRequest) (resp llm.ChatResponse, err error) {
	if r, ok := m.reused(ctx, req); ok { // the same request again: no tokens (reuse.go)
		return r, nil
	}
	started := time.Now()
	defer func() {
		m.svc.observeModel(m.name, llmModelName(req.Model), started, resp.InputTokens, resp.OutputTokens, err, ctx)
	}()
	day, month := periods(time.Now())
	scope := "provider:" + m.name
	if p := m.limits; p != nil && (p.DailyTokens > 0 || p.MonthlyTokens > 0) {
		label := orLabel(p.Label, p.Kind)
		if p.DailyTokens > 0 {
			if u, err := m.svc.store.GetUsage(ctx, scope, day); err == nil && u.InputTokens+u.OutputTokens >= p.DailyTokens {
				return llm.ChatResponse{}, overLimit("%s's daily limit of %s tokens is used up (it resets at midnight UTC; an admin can raise it under Model providers)", label, thousands(p.DailyTokens))
			}
		}
		if p.MonthlyTokens > 0 {
			if u, err := m.svc.store.GetUsage(ctx, scope, month); err == nil && u.InputTokens+u.OutputTokens >= p.MonthlyTokens {
				return llm.ChatResponse{}, overLimit("%s's monthly limit of %s tokens is used up (an admin can raise it under Model providers)", label, thousands(p.MonthlyTokens))
			}
		}
	}
	if req.Cache == nil {
		who, _ := ctx.Value(usageWhoKey{}).(string)
		req.Cache = cacheOptions(ctx, m.limits, who, req) // promptcache.go
	}
	resp, err = m.call(ctx, req)
	if err != nil && m.limits != nil && ctx.Err() == nil && isTimeout(err) {
		// The provider's own time limit, not someone pressing stop. People
		// see the plain sentence; the details go to the log.
		m.svc.log.Printf("chat: provider %s timed out after %s: %v", m.name, m.limits.Timeout(), err)
		return resp, timeoutError{msg: fmt.Sprintf("%s didn't answer within %s (an admin can raise its time limit under Model providers)",
			orLabel(m.limits.Label, m.limits.Kind), friendlyDuration(m.limits.Timeout())), err: err}
	}
	if err == nil {
		m.keepAnswer(ctx, req, resp)
	}
	if err == nil && (resp.InputTokens > 0 || resp.OutputTokens > 0) {
		rec, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		scopes := []string{scope}
		if who, _ := ctx.Value(usageWhoKey{}).(string); who != "" {
			scopes = append(scopes, who)
		}
		for _, sc := range scopes {
			for _, per := range []string{day, month} {
				if err := m.svc.store.AddUsage(rec, sc, per, TokenCount{In: resp.InputTokens, Out: resp.OutputTokens,
					CacheRead: resp.CacheReadTokens, CacheWrite: resp.CacheWriteTokens}); err != nil {
					m.svc.log.Printf("chat: recording usage: %v", err)
				}
			}
		}
	}
	return resp, err
}

// ---------------------------------------------------------------- queueing and retries

// Pauses before retrying a request the service refused as busy (unless it
// says how long to wait), and the longest wait it may ask for.
var (
	retryDelays  = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second}
	maxRetryWait = time.Minute
)

// queueNoticeKey: a func(waiting bool) that shows people a bot is waiting
// for its model (queued behind other requests, or pausing after "busy").
type queueNoticeKey struct{}

func withQueueNotice(ctx context.Context, f func(waiting bool)) context.Context {
	return context.WithValue(ctx, queueNoticeKey{}, f)
}

func queueNotice(ctx context.Context, waiting bool) {
	if f, ok := ctx.Value(queueNoticeKey{}).(func(bool)); ok {
		f(waiting)
	}
}

// providerSlots limits how many requests run at once on each provider.
type providerSlots struct {
	size int
	ch   chan struct{}
}

var (
	slotsMu sync.Mutex
	slots   = map[string]*providerSlots{}
)

// slotsFor returns the provider's slots, or nil when it has no limit. A new
// size takes effect for new requests; ones already running finish on the old.
func slotsFor(name string, size int) *providerSlots {
	if size <= 0 {
		return nil
	}
	slotsMu.Lock()
	defer slotsMu.Unlock()
	if sl := slots[name]; sl != nil && sl.size == size {
		return sl
	}
	sl := &providerSlots{size: size, ch: make(chan struct{}, size)}
	slots[name] = sl
	return sl
}

// call runs one request: waiting for a free slot first if the provider
// limits requests at once, and retrying if the service says it's busy.
func (m *meter) call(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	var sl *providerSlots
	label := m.name
	if p := m.limits; p != nil {
		sl = slotsFor(m.name, p.MaxConcurrent)
		label = orLabel(p.Label, p.Kind)
	}
	waiting := false
	wait := func(on bool) {
		if on != waiting {
			waiting = on
			queueNotice(ctx, on)
		}
	}
	defer wait(false)
	for attempt := 0; ; attempt++ {
		if sl != nil {
			select {
			case sl.ch <- struct{}{}:
			default: // all in use: wait in line
				wait(true)
				start := time.Now()
				select {
				case sl.ch <- struct{}{}:
					m.svc.log.Printf("chat: provider %s: waited %s for a free slot (%d at once)", m.name, time.Since(start).Round(time.Millisecond), sl.size)
				case <-ctx.Done():
					if errors.Is(ctx.Err(), context.DeadlineExceeded) {
						return llm.ChatResponse{}, fmt.Errorf("%s was busy with other people's requests the whole time (it takes %d at once); try again in a moment", label, sl.size)
					}
					return llm.ChatResponse{}, ctx.Err()
				}
			}
			wait(false)
		}
		resp, err := m.inner.Chat(ctx, req)
		if sl != nil {
			<-sl.ch
		}
		var he *llm.HTTPError
		if err == nil || !errors.As(err, &he) || !he.Busy() || ctx.Err() != nil {
			return resp, err
		}
		if attempt >= len(retryDelays) {
			m.svc.log.Printf("chat: provider %s still busy after %d tries: %v", m.name, attempt+1, err)
			msg := fmt.Sprintf("%s is busy right now (it asked to slow down) and still was after %d tries; try again in a minute", label, attempt+1)
			if m.limits != nil {
				msg += ", or an admin can lower its requests at once under Model providers"
			}
			return resp, busyError{msg: msg, err: err}
		}
		delay := retryDelays[attempt]
		if he.RetryAfter > 0 {
			delay = min(he.RetryAfter, maxRetryWait)
		}
		delay += time.Duration(rand.Int64N(int64(delay)/5 + 1)) // so waiting requests don't all return at once
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < delay {
			return resp, busyError{msg: fmt.Sprintf("%s is busy right now (it asked to slow down); try again in a minute", label), err: err}
		}
		m.svc.log.Printf("chat: provider %s busy (HTTP %d); trying again in %s", m.name, he.Status, delay.Round(100*time.Millisecond))
		wait(true)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return resp, ctx.Err()
		}
	}
}

// busyError reads as its own sentence but still unwraps to the cause.
type busyError struct {
	msg string
	err error
}

func (e busyError) Error() string { return e.msg }
func (e busyError) Unwrap() error { return e.err }

// timeoutError reads as its own sentence but still unwraps to the cause.
type timeoutError struct {
	msg string
	err error
}

func (e timeoutError) Error() string { return e.msg }
func (e timeoutError) Unwrap() error { return e.err }

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()
}

func friendlyDuration(d time.Duration) string {
	switch {
	case d%time.Minute == 0 && d >= time.Minute:
		if d == time.Minute {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", int(d/time.Minute))
	default:
		return fmt.Sprintf("%d seconds", int(d/time.Second))
	}
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// UsageReport is token usage for today and this month, with estimated cost
// where the provider has prices.
type UsageReport struct {
	Day     string      `json:"day"`
	Month   string      `json:"month"`
	Today   []UsageLine `json:"today"`
	ThisMon []UsageLine `json:"this_month"`
}

type UsageLine struct {
	UsageRow
	Cost float64 `json:"cost,omitempty"` // dollars, providers with prices only
}

func (s *Service) Usage(ctx context.Context) (UsageReport, error) {
	day, month := periods(time.Now())
	prices := map[string]Provider{}
	for _, p := range s.Providers() {
		prices["provider:"+p.Name] = p
	}
	rep := UsageReport{Day: day, Month: month}
	for _, per := range []string{day, month} {
		rows, err := s.store.ListUsage(ctx, per)
		if err != nil {
			return rep, err
		}
		var lines []UsageLine
		for _, r := range rows {
			l := UsageLine{UsageRow: r}
			if p, ok := prices[r.Scope]; ok {
				l.Cost = p.Cost(r)
			}
			lines = append(lines, l)
		}
		if per == day {
			rep.Today = lines
		} else {
			rep.ThisMon = lines
		}
	}
	return rep, nil
}

// ---------------------------------------------------------------- live model lists

type modelList struct {
	at     time.Time
	models []llm.ModelInfo
}

var modelLists sync.Map // backend name + its settings -> modelList

const modelListTTL = 30 * time.Second

// BackendModels asks a backend which models it has right now (for Ollama:
// the ones pulled on that machine). Answers are kept briefly; fresh asks
// again.
func (s *Service) BackendModels(ctx context.Context, name string, fresh bool) ([]llm.ModelInfo, error) {
	var kind, base, key, id string
	if p, ok := s.provider(name); ok {
		kind, base, key, id = p.Kind, p.BaseURL, p.APIKey, name+"|"+p.UpdatedAt.String()
	} else {
		switch v := s.models[name].(type) {
		case *llm.Ollama:
			kind, base = llm.KindOllama, v.BaseURL
		case *llm.OpenAI:
			kind, base, key = llm.KindOpenAI, v.BaseURL, v.APIKey
		case *llm.Anthropic:
			kind, base, key = llm.KindAnthropic, v.BaseURL, v.APIKey
		case nil:
			return nil, inputErr("there's no backend called %q", name)
		default:
			return []llm.ModelInfo{}, nil // echo and test models have no list
		}
		id = name + "|startup"
	}
	if c, ok := modelLists.Load(id); ok && !fresh && time.Since(c.(modelList).at) < modelListTTL {
		return c.(modelList).models, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	list, err := llm.ListModelInfo(ctx, &http.Client{Timeout: 15 * time.Second}, kind, base, key)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []llm.ModelInfo{}
	}
	modelLists.Store(id, modelList{at: time.Now(), models: list})
	return list, nil
}

// backendKind is a backend's kind (anthropic, openai, ollama, optillm).
func (s *Service) backendKind(name string) string {
	if p, ok := s.provider(name); ok {
		return p.Kind
	}
	switch s.models[name].(type) {
	case *llm.Anthropic:
		return llm.KindAnthropic
	case *llm.OpenAI:
		return llm.KindOpenAI
	case *llm.Ollama:
		return llm.KindOllama
	}
	return ""
}

// techniqueExtra: what optillm needs to apply a bot's technique. Only sent
// to optillm proxies; other servers would reject the extra fields.
func (s *Service) techniqueExtra(b Bot) map[string]any {
	if b.Technique == "" || s.backendKind(b.Backend) != llm.KindOptillm {
		return nil
	}
	extra := map[string]any{"optillm_approach": b.Technique}
	if b.TechniqueLearning && strings.Contains(b.Technique, "spl") {
		extra["spl_learning"] = true
	}
	return extra
}

// ClearUsage resets token counts: one scope ("provider:claude", "bot:kai",
// "user:ann") or, with "", everything. Clearing a provider also restarts its
// daily and monthly limits.
func (s *Service) ClearUsage(ctx context.Context, scope string) error {
	return s.store.DeleteUsage(ctx, scope)
}

// PruneUsage removes counts for bots and people that no longer exist. It
// returns the scopes removed.
func (s *Service) PruneUsage(ctx context.Context) ([]string, error) {
	scopes, err := s.store.UsageScopes(ctx)
	if err != nil {
		return nil, err
	}
	var gone []string
	for _, sc := range scopes {
		kind, id, _ := strings.Cut(sc, ":")
		var missing bool
		switch kind {
		case "bot":
			_, err := s.store.GetBot(ctx, id)
			missing = errors.Is(err, ErrNotFound)
		case "user":
			_, err := s.store.GetUser(ctx, id)
			missing = errors.Is(err, ErrNotFound)
		}
		if missing {
			if err := s.store.DeleteUsage(ctx, sc); err != nil {
				return gone, err
			}
			gone = append(gone, sc)
		}
	}
	return gone, nil
}
