package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"mcpserver/internal/llm"
)

func layoutInput() []llm.ChatMessage {
	return []llm.ChatMessage{
		sysFixed:      {Role: llm.RoleSystem, Content: "You are kai."},
		sysSummary:    {Role: llm.RoleSystem, Content: "Summary: earlier."},
		sysTurn:       {Role: llm.RoleSystem, Content: ""},
		sysBackground: {Role: llm.RoleSystem, Content: "\n\nRecalled: older."},
		{Role: llm.RoleUser, Content: "Ann: hi"},
		{Role: llm.RoleAssistant, Content: "hello"},
		{Role: llm.RoleUser, Content: "Ann: more?", CacheBreak: true},
	}
}

func TestCacheLayout(t *testing.T) {
	svc, _ := newService(t, &scripted{})
	conv := &Conversation{ID: "c1"}

	// The default: nothing cached.
	for _, b := range []Bot{{}, {PromptCache: promptCacheOldOff}} {
		if out, cached := svc.cacheLayout(conv, b, layoutInput()); cached || out[0].CachePrefix != 0 || out[0].CacheBreak || out[3].CacheBreak {
			t.Fatalf("default %q: %+v", b.PromptCache, out)
		}
	}

	// "system": background with the instructions; only the fixed part is marked.
	out, cached := svc.cacheLayout(conv, Bot{PromptCache: PromptCacheSystem}, layoutInput())
	if !cached || len(out) != 4 || out[0].Content != "You are kai.\n\nSummary: earlier.\n\nRecalled: older." ||
		out[0].CachePrefix != len("You are kai.") || out[0].CacheBreak || out[3].CacheBreak {
		t.Fatalf("system layout: %+v", out)
	}

	// "latest": the background after the conversation, which is cached to its end.
	out, cached = svc.cacheLayout(conv, Bot{PromptCache: PromptCacheLatest}, layoutInput())
	if !cached || len(out) != 5 || out[0].Content != "You are kai.\n\nSummary: earlier." || out[0].CachePrefix != len("You are kai.") {
		t.Fatalf("latest layout: %+v", out)
	}
	if !out[3].CacheBreak || out[4].Role != llm.RoleUser || !strings.HasPrefix(out[4].Content, backgroundLead) || !strings.HasSuffix(out[4].Content, "Recalled: older.") {
		t.Fatalf("latest: the history's end and the background: %+v", out[3:])
	}

	// "off": as before, one system message, no marks.
	out, cached = svc.cacheLayout(conv, Bot{PromptCache: PromptCacheOff}, layoutInput())
	if cached || len(out) != 4 || out[0].CachePrefix != 0 || out[0].CacheBreak || out[3].CacheBreak {
		t.Fatalf("off: %+v", out)
	}
	if !strings.Contains(out[0].Content, "Recalled: older.") {
		t.Fatalf("off: background lost: %q", out[0].Content)
	}

	// Nothing but the fixed part: the whole system message is marked.
	in := layoutInput()
	in[sysSummary].Content, in[sysBackground].Content = "", ""
	out, _ = svc.cacheLayout(conv, Bot{PromptCache: PromptCacheSystem}, in)
	if !out[0].CacheBreak || out[0].CachePrefix != 0 {
		t.Fatalf("fixed only: %+v", out[0])
	}
}

// A bot on an Anthropic provider: the request carries cache marks, usage
// records the cached tokens, and the estimate prices them apart.
func TestPromptCacheEndToEnd(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		bodies = append(bodies, m)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"hello"}],"usage":{"input_tokens":100,"output_tokens":10,"cache_read_input_tokens":800,"cache_creation_input_tokens":100}}`)
	}))
	defer srv.Close()
	svc, ctx := newService(t, &scripted{})
	if _, err := svc.SaveProvider(ctx, Provider{Name: "claude", Kind: llm.KindAnthropic, BaseURL: srv.URL, APIKey: "k", DefaultModel: "m", Cloud: true,
		PriceIn: 3, PriceOut: 15, Cache: ProviderCacheLong}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "claude", SystemPrompt: "Be brief.", PromptCache: PromptCacheLatest}); err != nil {
		t.Fatal(err)
	}
	conv, err := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}, Bots: []string{"kai"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	body := bodies[len(bodies)-1]
	mu.Unlock()
	raw, _ := json.Marshal(body)
	if !strings.Contains(string(raw), `"cache_control":{"ttl":"1h","type":"ephemeral"}`) {
		t.Fatalf("no cache marks: %s", raw)
	}
	if _, isString := body["system"].(string); isString {
		t.Fatalf("system should be blocks: %v", body["system"])
	}
	day, month := periods(now())
	u, _ := svc.Store().GetUsage(ctx, "provider:claude", day)
	if u.InputTokens != 1000 || u.CacheReadTokens != 800 || u.CacheWriteTokens != 100 || u.OutputTokens != 10 {
		t.Fatalf("usage: %+v", u)
	}
	if b, _ := svc.Store().GetUsage(ctx, "bot:kai", month); b.CacheReadTokens != 800 {
		t.Fatalf("bot usage: %+v", b)
	}
	// 100 plain at $3, 800 read at $0.30, 100 written at $6 (an hour's cache), 10 out at $15.
	p, _ := svc.provider("claude")
	if got, want := p.Cost(u), (100*3+800*0.3+100*6+10*15)/1e6; abs(got-want) > 1e-12 {
		t.Errorf("cost %v, want %v", got, want)
	}

	// Caching off for the provider: no marks.
	p.Cache = ProviderCacheOff
	p.APIKey = "k"
	if _, err := svc.SaveProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "again"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	raw, _ = json.Marshal(bodies[len(bodies)-1])
	mu.Unlock()
	if strings.Contains(string(raw), "cache_control") {
		t.Fatalf("marks with caching off: %s", raw)
	}
	if got, _ := svc.provider("claude"); got.Cache != ProviderCacheOff {
		t.Errorf("off by default: %q", got.Cache)
	}
	// "off", as saved before Off was the default, still reads as off.
	p.Cache = providerCacheOldOff
	if saved, err := svc.SaveProvider(ctx, p); err != nil || saved.Cache != ProviderCacheOff {
		t.Fatalf("old off: %q %v", saved.Cache, err)
	}
	// On: five minutes.
	p.Cache = ProviderCacheOn
	if _, err := svc.SaveProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "once more"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	raw, _ = json.Marshal(bodies[len(bodies)-1])
	mu.Unlock()
	if !strings.Contains(string(raw), `"cache_control":{"type":"ephemeral"}`) {
		t.Fatalf("no five-minute marks with caching on: %s", raw)
	}
}

func TestPromptCacheSettingsChecked(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	if _, err := svc.SaveBot(ctx, Bot{Name: "b", Backend: "echo", PromptCache: "always"}); err == nil {
		t.Error("an unknown prompt_cache was accepted")
	}
	if _, err := svc.SaveProvider(ctx, Provider{Name: "c", Kind: llm.KindAnthropic, APIKey: "k", Cache: "forever"}); err == nil {
		t.Error("an unknown cache setting was accepted")
	}
	if _, err := svc.SaveProvider(ctx, Provider{Name: "c", Kind: llm.KindAnthropic, APIKey: "k", PriceCacheRead: -1}); err == nil {
		t.Error("a negative price was accepted")
	}
}

// The OpenAI cache key says nothing about whose it is.
func TestCacheKeyOpaque(t *testing.T) {
	k := cacheKey("openai", "bot:kai", "c1")
	if !strings.HasPrefix(k, "lounge-") || strings.Contains(k, "kai") || k != cacheKey("openai", "bot:kai", "c1") {
		t.Errorf("key %q", k)
	}
	if k == cacheKey("openai", "bot:ada", "c1") || k == cacheKey("openai", "bot:kai", "c2") {
		t.Error("two bots, or two conversations, share a cache key") // OpenAI: keeps one conversation from probing another's cache
	}
	ctx := withCacheScope(t.Context(), "c1")
	marked := llm.ChatRequest{Messages: []llm.ChatMessage{{CacheBreak: true}}}
	if o := cacheOptions(ctx, &Provider{Name: "openai", Kind: llm.KindOpenAI, Cache: ProviderCacheOn}, "bot:kai", marked); o == nil || o.Key != k {
		t.Errorf("options %+v", o)
	}
	if o := cacheOptions(ctx, &Provider{Name: "openai", Kind: llm.KindOpenAI}, "bot:kai", marked); o != nil {
		t.Errorf("cached with the default (off): %+v", o)
	}
	if cacheOptions(ctx, &Provider{Kind: llm.KindOllama, Cache: ProviderCacheOn}, "bot:kai", marked) != nil {
		t.Error("Ollama doesn't cache")
	}
	if cacheOptions(ctx, &Provider{Kind: llm.KindOpenAI, Cache: ProviderCacheOn}, "bot:kai", llm.ChatRequest{Messages: []llm.ChatMessage{{Content: "x"}}}) != nil {
		t.Error("no marks, no caching")
	}
	// OpenAI writes (GPT-5.6 on) are priced at 1.25× by default.
	p := Provider{Kind: llm.KindOpenAI, PriceIn: 2}
	if got, want := p.Cost(UsageRow{InputTokens: 1000, CacheReadTokens: 500, CacheWriteTokens: 300}), (200*2+500*1.0+300*2.5)/1e6; abs(got-want) > 1e-12 {
		t.Errorf("OpenAI cost %v, want %v", got, want)
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
