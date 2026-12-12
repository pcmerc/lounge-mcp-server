package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

// fakeOpenAI is an OpenAI-compatible server that reports token usage.
func fakeOpenAI(t *testing.T, key string, calls *atomic.Int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			if err := json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "fast-1"}, map[string]any{"id": "big-2"}}}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		case "/v1/chat/completions":
			calls.Add(1)
			var req struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"model": req.Model,
				"choices": []any{map[string]any{"message": map[string]any{"content": "hi from " + req.Model}}},
				"usage":   map[string]any{"prompt_tokens": 600, "completion_tokens": 100}}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProviders(t *testing.T) {
	var calls atomic.Int32
	srv := fakeOpenAI(t, "sk-test", &calls)
	svc, ctx := newService(t, &scripted{})

	for _, bad := range []Provider{{Name: "Bad Name", Kind: "openai", APIKey: "k"}, {Name: "x", Kind: "gemini"}, {Name: "x", Kind: "anthropic"},
		{Name: "echo", Kind: "openai", APIKey: "k"}, {Name: "x", Kind: "openai", BaseURL: "ftp://x"}} {
		if _, err := svc.SaveProvider(ctx, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// Check connection lists models (the address may end in /v1).
	models, err := svc.CheckProvider(ctx, Provider{Name: "router", Kind: llm.KindOpenAI, BaseURL: srv.URL + "/v1", APIKey: "sk-test"})
	if err != nil || strings.Join(models, ",") != "big-2,fast-1" {
		t.Fatalf("check: %v %v", models, err)
	}
	if _, err := svc.CheckProvider(ctx, Provider{Name: "router", Kind: llm.KindOpenAI, BaseURL: srv.URL, APIKey: "wrong"}); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("bad key: %v", err)
	}
	p, err := svc.SaveProvider(ctx, Provider{Name: "router", Kind: llm.KindOpenAI, Label: "OpenRouter", BaseURL: srv.URL + "/v1", APIKey: "sk-test",
		DefaultModel: "fast-1", Models: models, Cloud: true, DailyTokens: 1500, PriceIn: 3, PriceOut: 15})
	if err != nil || p.BaseURL != srv.URL {
		t.Fatalf("save: %+v %v", p, err)
	}
	// Saving again without the key keeps it.
	if p, _ = svc.SaveProvider(ctx, Provider{Name: "router", Kind: llm.KindOpenAI, Label: "OpenRouter", BaseURL: srv.URL, DefaultModel: "fast-1", Cloud: true, DailyTokens: 1500, PriceIn: 3, PriceOut: 15}); p.APIKey != "sk-test" {
		t.Fatal("key lost")
	}
	if b, _ := json.Marshal(p.Redacted()); strings.Contains(string(b), "sk-test") {
		t.Fatal("key in the redacted view")
	}
	var found Backend
	for _, b := range svc.Backends() {
		if b.Name == "router" {
			found = b
		}
	}
	if !found.Managed || !found.Cloud || found.Label != "OpenRouter" || found.DefaultModel != "fast-1" {
		t.Fatalf("backends %+v", svc.Backends())
	}

	// A bot on it: replies come from the provider; usage is counted; the limit holds.
	if _, err := svc.SaveBot(ctx, Bot{Name: "ivy", Backend: "router"}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "ivy"})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hello"})
	if err != nil || res.Replies[0].Content != "hi from fast-1" {
		t.Fatalf("reply %+v %v", res.Replies, err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "again"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	} // 1400 tokens now
	rep, _ := svc.Usage(ctx)
	var prov, bot UsageLine
	for _, l := range rep.Today {
		switch l.Scope {
		case "provider:router":
			prov = l
		case "bot:ivy":
			bot = l
		}
	}
	if prov.InputTokens != 1200 || prov.OutputTokens != 200 || prov.Calls != 2 || bot.Calls != 2 {
		t.Fatalf("usage %+v / %+v", prov, bot)
	}
	if want := (1200*3.0 + 200*15.0) / 1e6; prov.Cost != want {
		t.Fatalf("cost %v, want %v", prov.Cost, want)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "third"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	} // goes over 1500
	_, err = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "fourth"})
	if !errors.Is(err, ErrOverLimit) || !strings.Contains(err.Error(), "daily limit of 1,500 tokens") {
		t.Fatalf("limit: %v", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("%d calls reached the provider", calls.Load())
	}

	// It can't be deleted while a bot uses it.
	if err := svc.DeleteProvider(ctx, "router"); err == nil || !strings.Contains(err.Error(), "ivy") {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "ivy", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if err := svc.DeleteProvider(ctx, "router"); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.chatModel("router"); ok {
		t.Fatal("still usable after deleting")
	}
}

func TestLooksCloud(t *testing.T) {
	for _, c := range []struct {
		kind, url string
		cloud     bool
	}{
		{llm.KindAnthropic, "", true}, {llm.KindOpenAI, "", true}, {llm.KindOpenAI, "https://openrouter.ai/api", true},
		{llm.KindOpenAI, "http://192.168.1.20:5000", false}, {llm.KindOpenAI, "http://tgw.local:5000", false},
		{llm.KindOllama, "http://172.21.5.80:11434", false}, {llm.KindOllama, "", false},
	} {
		if got := LooksCloud(c.kind, c.url); got != c.cloud {
			t.Errorf("%s %s: %v", c.kind, c.url, got)
		}
	}
}

type timeoutModel struct{}

func (timeoutModel) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, &url.Error{Op: "Post", URL: "http://x", Err: timeoutErr{}}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "Client.Timeout exceeded while awaiting headers" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestProviderTimeout(t *testing.T) {
	var calls atomic.Int32
	srv := fakeOpenAI(t, "sk-test", &calls)
	svc, ctx := newService(t, &scripted{})

	for _, secs := range []int{5, -1, 4000} {
		if _, err := svc.SaveProvider(ctx, Provider{Name: "slow", Kind: llm.KindOpenAI, BaseURL: srv.URL, APIKey: "sk-test", TimeoutSec: secs}); err == nil {
			t.Errorf("accepted a time limit of %d", secs)
		}
	}
	p, err := svc.SaveProvider(ctx, Provider{Name: "slow", Kind: llm.KindOpenAI, Label: "Slow box", BaseURL: srv.URL, APIKey: "sk-test", TimeoutSec: 900})
	if err != nil || p.Timeout() != 15*time.Minute {
		t.Fatalf("saved %+v, %v", p, err)
	}
	if (Provider{}).Timeout() != 5*time.Minute {
		t.Fatal("default isn't 5 minutes")
	}
	cm, _ := svc.chatModel("slow")
	if got := cm.(*meter).inner.(*llm.OpenAI).Client.Timeout; got != 15*time.Minute {
		t.Fatalf("client timeout = %v", got)
	}
	// The whole reply (and other work) gets room for one long request.
	bots := []Bot{{Name: "a", Backend: "slow"}, {Name: "b", Backend: "echo"}}
	if d := svc.replyTime("c1", bots); d != 15*time.Minute+30*time.Second {
		t.Fatalf("reply time = %v", d)
	}
	if d := svc.replyTime("c1", []Bot{{Backend: "echo"}}); d != svc.ReplyTimeout {
		t.Fatalf("reply time without providers = %v", d)
	}
	if d := svc.modelTime(time.Hour, "slow"); d != time.Hour {
		t.Fatalf("modelTime lowered the floor: %v", d)
	}
	// Changing the limit makes a new client.
	p.TimeoutSec = 60
	if _, err := svc.SaveProvider(ctx, p); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	cm, _ = svc.chatModel("slow")
	if got := cm.(*meter).inner.(*llm.OpenAI).Client.Timeout; got != time.Minute {
		t.Fatalf("client timeout after edit = %v", got)
	}
	if _, err := cm.Chat(ctx, llm.ChatRequest{Messages: []llm.ChatMessage{{Role: "user", Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	// Running out of time says so, and who to ask.
	m := &meter{svc: svc, name: "slow", inner: timeoutModel{}, limits: &p}
	_, err = m.Chat(ctx, llm.ChatRequest{})
	if err == nil || !strings.Contains(err.Error(), "Slow box didn't answer within 1 minute") || !strings.Contains(err.Error(), "time limit") {
		t.Fatalf("timeout error = %v", err)
	}
	// Stopping (the caller's own deadline) isn't reported as the provider's.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = m.Chat(cctx, llm.ChatRequest{}); err != nil && strings.Contains(err.Error(), "didn't answer within") {
		t.Fatalf("cancelled call blamed the provider: %v", err)
	}
}

// busyServer is an OpenAI-compatible server that counts requests in flight
// and refuses the first `refuse` requests with 429.
func busyServer(t *testing.T, refuse int32, hold time.Duration, inflight, peak, calls *atomic.Int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n <= refuse {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			if _, err := w.Write([]byte(`{"error":{"message":"rate limited"}}`)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		cur := inflight.Add(1)
		defer inflight.Add(-1)
		for {
			old := peak.Load()
			if cur <= old || peak.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(hold)
		if err := json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "ok"}}}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProviderQueue(t *testing.T) {
	var inflight, peak, calls atomic.Int32
	srv := busyServer(t, 0, 150*time.Millisecond, &inflight, &peak, &calls)
	svc, ctx := newService(t, &scripted{})
	if _, err := svc.SaveProvider(ctx, Provider{Name: "q", Kind: llm.KindOpenAI, BaseURL: srv.URL, MaxConcurrent: 65}); err == nil {
		t.Fatal("accepted 65 at once")
	}
	if _, err := svc.SaveProvider(ctx, Provider{Name: "q", Kind: llm.KindOpenAI, BaseURL: srv.URL, MaxConcurrent: 2}); err != nil {
		t.Fatal(err)
	}
	cm, _ := svc.chatModel("q")
	var waited atomic.Int32
	nctx := withQueueNotice(ctx, func(w bool) {
		if w {
			waited.Add(1)
		}
	})
	errs := make(chan error, 6)
	for range 6 {
		go func() {
			_, err := cm.Chat(nctx, llm.ChatRequest{Model: "m", Messages: []llm.ChatMessage{{Role: "user", Content: "hi"}}})
			errs <- err
		}()
	}
	for range 6 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if peak.Load() != 2 || calls.Load() != 6 {
		t.Fatalf("peak %d at once, %d calls", peak.Load(), calls.Load())
	}
	if waited.Load() < 3 {
		t.Fatalf("only %d requests said they were waiting", waited.Load())
	}

	// Stopping while in line returns at once.
	sl := slotsFor("q", 2)
	sl.ch <- struct{}{}
	sl.ch <- struct{}{}
	cctx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	start := time.Now()
	if _, err := cm.Chat(cctx, llm.ChatRequest{Model: "m"}); !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatalf("stopped while waiting: %v after %v", err, time.Since(start))
	}
	// Running out of time in line says the provider was busy.
	tctx, tcancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer tcancel()
	if _, err := cm.Chat(tctx, llm.ChatRequest{Model: "m"}); err == nil || !strings.Contains(err.Error(), "busy with other people's requests") {
		t.Fatalf("timed out in line: %v", err)
	}
	<-sl.ch
	<-sl.ch
	// No limit: everything at once.
	peak.Store(0)
	if _, err := svc.SaveProvider(ctx, Provider{Name: "q", Kind: llm.KindOpenAI, BaseURL: srv.URL}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	cm, _ = svc.chatModel("q")
	for range 4 {
		go func() { _, err := cm.Chat(ctx, llm.ChatRequest{Model: "m"}); errs <- err }()
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if peak.Load() < 3 {
		t.Fatalf("without a limit only %d ran at once", peak.Load())
	}
}

func TestProviderBusyRetry(t *testing.T) {
	old := retryDelays
	retryDelays = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 30 * time.Millisecond}
	t.Cleanup(func() { retryDelays = old })
	var inflight, peak, calls atomic.Int32
	srv := busyServer(t, 2, 0, &inflight, &peak, &calls)
	svc, ctx := newService(t, &scripted{})
	if _, err := svc.SaveProvider(ctx, Provider{Name: "r", Kind: llm.KindOpenAI, Label: "Router", BaseURL: srv.URL}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	cm, _ := svc.chatModel("r")
	resp, err := cm.Chat(ctx, llm.ChatRequest{Model: "m"})
	if err != nil || resp.Content != "ok" || calls.Load() != 3 {
		t.Fatalf("after two refusals: %q, %v, %d calls", resp.Content, err, calls.Load())
	}
	// Always busy: gives up after 4 tries with a plain sentence.
	var c2 atomic.Int32
	srv2 := busyServer(t, 1000, 0, &inflight, &peak, &c2)
	if _, err := svc.SaveProvider(ctx, Provider{Name: "r", Kind: llm.KindOpenAI, Label: "Router", BaseURL: srv2.URL}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	cm, _ = svc.chatModel("r")
	_, err = cm.Chat(ctx, llm.ChatRequest{Model: "m"})
	var he *llm.HTTPError
	if err == nil || c2.Load() != 4 || !strings.Contains(err.Error(), "Router is busy right now") || !errors.As(err, &he) || he.Status != 429 {
		t.Fatalf("always busy: %v after %d calls", err, c2.Load())
	}
	// Other errors aren't retried.
	var c3 atomic.Int32
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { c3.Add(1); w.WriteHeader(400) }))
	defer srv3.Close()
	if _, err := svc.SaveProvider(ctx, Provider{Name: "r", Kind: llm.KindOpenAI, BaseURL: srv3.URL}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	cm, _ = svc.chatModel("r")
	if _, err := cm.Chat(ctx, llm.ChatRequest{Model: "m"}); err == nil || c3.Load() != 1 {
		t.Fatalf("bad request retried: %d calls", c3.Load())
	}
}
