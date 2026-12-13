package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

func reuseReq(temp *float64, text string) llm.ChatRequest {
	return llm.ChatRequest{Temperature: temp, Messages: []llm.ChatMessage{{Role: llm.RoleUser, Content: text}}}
}

func calls(m *scripted) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reqs)
}

func TestReuseAnswers(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if lastUser(req) == "empty" {
			return llm.ChatResponse{}
		}
		return llm.ChatResponse{Content: "answer " + lastUser(req), InputTokens: 10, OutputTokens: 5, Thinking: "hmm"}
	}}
	svc, ctx := newService(t, model)
	cm, _ := svc.chatModel("fake")
	zero, warm := 0.0, 0.7
	ann := WithReuse(ctx, "user:ann")

	first, _ := cm.Chat(ann, reuseReq(&zero, "q"))
	streamed := ""
	req := reuseReq(&zero, "q")
	req.OnText = func(s string) { streamed = s }
	again, err := cm.Chat(ann, req)
	if err != nil || calls(model) != 1 || again.Content != first.Content || again.InputTokens != 0 || again.OutputTokens != 0 || again.Thinking != "" || streamed != "answer q" {
		t.Fatalf("not reused: %d calls, %+v, streamed %q", calls(model), again, streamed)
	}
	for _, c := range []struct {
		name string
		ctx  context.Context
		req  llm.ChatRequest
	}{
		{"another person", WithReuse(ctx, "user:bo"), reuseReq(&zero, "q")},
		{"no scope", ctx, reuseReq(&zero, "q")},
		{"temperature above 0", ann, reuseReq(&warm, "q")},
		{"the model's own temperature", ann, reuseReq(nil, "q")},
		{"another request", ann, reuseReq(&zero, "q2")},
	} {
		before := calls(model)
		if _, err := cm.Chat(c.ctx, c.req); err != nil || calls(model) != before+1 {
			t.Errorf("%s: reused (or failed: %v)", c.name, err)
		}
	}
	// Empty answers aren't kept.
	_, _ = cm.Chat(ann, reuseReq(&zero, "empty"))
	before := calls(model)
	_, _ = cm.Chat(ann, reuseReq(&zero, "empty"))
	if calls(model) != before+1 {
		t.Error("an empty answer was reused")
	}
	// They expire, and can be cleared.
	r := svc.reuse()
	r.mu.Lock()
	for k, a := range r.mem {
		a.Expires = time.Now().Add(-time.Second)
		r.mem[k] = a
	}
	r.mu.Unlock()
	before = calls(model)
	_, _ = cm.Chat(ann, reuseReq(&zero, "q"))
	if calls(model) != before+1 {
		t.Error("an expired answer was reused")
	}
	svc.ClearReusedAnswers(ctx)
	before = calls(model)
	_, _ = cm.Chat(ann, reuseReq(&zero, "q"))
	if calls(model) != before+1 {
		t.Error("a cleared answer was reused")
	}
	// Memory holds a bounded number.
	for i := 0; i < reuseMemMax+20; i++ {
		_, _ = cm.Chat(ann, reuseReq(&zero, strings.Repeat("x", i%7)+string(rune('a'+i%26))+strings.Repeat("y", i)))
	}
	if n := len(svc.reuse().mem); n > reuseMemMax || len(svc.reuse().order) != n {
		t.Errorf("memory holds %d (order %d)", n, len(svc.reuse().order))
	}
}

func TestReuseSettings(t *testing.T) {
	for v, want := range map[string]time.Duration{"": time.Hour, "10m": 10 * time.Minute, "24h": 24 * time.Hour, "off": 0} {
		if got := reuseTTL(&Provider{Reuse: v}); got != want {
			t.Errorf("%q: %s", v, got)
		}
	}
	if reuseTTL(nil) != time.Hour {
		t.Error("default")
	}
	for _, p := range []Provider{{Name: "a", Kind: llm.KindOllama, BaseURL: "http://x", Reuse: "1w"}, {Name: "b", Kind: llm.KindOllama, BaseURL: "http://x", ReuseStore: "disk"}} {
		if err := p.normalize(); err == nil {
			t.Errorf("accepted %+v", p)
		}
	}
	// Off: never reused.
	model := &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{Content: "a"} }}
	svc, ctx := newService(t, model)
	m := &meter{svc: svc, name: "p", inner: model, limits: &Provider{Reuse: ReuseOff}}
	zero := 0.0
	ctx = WithReuse(ctx, "user:ann")
	_, _ = m.Chat(ctx, reuseReq(&zero, "q"))
	_, _ = m.Chat(ctx, reuseReq(&zero, "q"))
	if calls(model) != 2 {
		t.Error("reused with it off")
	}
	// A saved change to the provider starts afresh.
	p := &Provider{UpdatedAt: time.Now()}
	m = &meter{svc: svc, name: "p", inner: model, limits: p}
	_, _ = m.Chat(ctx, reuseReq(&zero, "q"))
	p.UpdatedAt = p.UpdatedAt.Add(time.Second)
	before := calls(model)
	_, _ = m.Chat(ctx, reuseReq(&zero, "q"))
	if calls(model) != before+1 {
		t.Error("reused across a change to the provider")
	}
}

func TestReuseStored(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, int2 int) llm.ChatResponse {
		return llm.ChatResponse{Content: "secret answer " + lastUser(req)}
	}}
	store := NewMemStore(nil)
	key := []byte(strings.Repeat("k", 32))
	newSvc := func() *Service {
		svc := NewService(store, map[string]llm.Model{"fake": model}, nil, nil, nil)
		if err := svc.SetSecretKey(key); err != nil {
			t.Fatal(err)
		}
		return svc
	}
	prov := &Provider{ReuseStore: ReuseStored}
	ctx := WithReuse(context.Background(), "key:t1")
	zero := 0.0
	svc := newSvc()
	_, _ = (&meter{svc: svc, name: "p", inner: model, limits: prov}).Chat(ctx, reuseReq(&zero, "q"))
	recs, _ := store.Records(context.Background(), recReuse, "")
	if len(recs) != 2 { // the answer and the key
		t.Fatalf("records: %d", len(recs))
	}
	for k, v := range recs {
		if strings.Contains(v, "secret answer") || strings.Contains(k, "key:t1") || !strings.HasPrefix(v, sealedPrefix) {
			t.Errorf("not sealed: %q → %q", k, v)
		}
	}
	// After a restart, still there.
	svc = newSvc()
	before := calls(model)
	resp, _ := (&meter{svc: svc, name: "p", inner: model, limits: prov}).Chat(ctx, reuseReq(&zero, "q"))
	if calls(model) != before || resp.Content != "secret answer q" {
		t.Errorf("not reused after a restart: %+v", resp)
	}
	// Expired ones are pruned.
	old, _ := json.Marshal(reusedAnswer{Expires: time.Now().Add(-time.Minute), Resp: llm.ChatResponse{Content: "old"}})
	if err := svc.recPut(context.Background(), recReuse, "x/expired", svc.sealer.seal(string(old))); err != nil {
		t.Fatal(err)
	}
	svc.pruneStoredAnswers(context.Background())
	if _, ok := svc.recGet(recReuse, "x/expired"); ok {
		t.Error("an expired answer survived pruning")
	}
	if recs, _ := store.Records(context.Background(), recReuse, ""); len(recs) != 2 {
		t.Errorf("pruning took live ones too: %d", len(recs))
	}
	svc.ClearReusedAnswers(context.Background())
	if recs, _ := store.Records(context.Background(), recReuse, ""); len(recs) != 1 {
		t.Errorf("left after clearing: %d", len(recs))
	}
	// Without a secret key: memory only, nothing in the database.
	store2 := NewMemStore(nil)
	plain := NewService(store2, map[string]llm.Model{"fake": model}, nil, nil, nil)
	_, _ = (&meter{svc: plain, name: "p", inner: model, limits: prov}).Chat(ctx, reuseReq(&zero, "q"))
	if recs, _ := store2.Records(context.Background(), recReuse, ""); len(recs) != 0 {
		t.Errorf("stored without a key: %v", recs)
	}
}
