package chat

// Reusing answers: when a request is sent again exactly as before, within
// a while, the answer it got is returned without asking the model again,
// so it costs no tokens.
//
// Only where it's asked for (WithReuse): the OpenAI-style endpoint and a
// bot asked privately over the agent API (per API token), and background
// work: draft translations (per person), feed summaries (per bot) and the
// evaluation grader (per evaluation set). Never a reply in a conversation,
// so Regenerate and "try again" always get a new answer. And only at
// temperature 0, where the caller asked for the same answer to the same
// input: a request that wants variety always reaches the model.
//
// Per provider (Provider.Reuse): an hour unless set, ten minutes, a day,
// or off; kept in memory, or (Provider.ReuseStore "stored") sealed in the
// database so it outlasts a restart. Stored needs the server's secret key;
// without one answers stay in memory.
//
// Safety: the key is a keyed hash (HMAC-SHA256) of the provider, the
// scope and the whole request, so an answer is only ever reused for the
// same caller's identical request: nobody can tell from a quick, free
// reply that someone else asked the same thing. Answers in the database
// are sealed (AES-256-GCM, sealed.go) and expire with their time; memory
// holds at most reuseMemMax of them.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/llm"
)

// Provider.Reuse values.
const (
	ReuseHour  = ""    // the default
	ReuseShort = "10m" // ten minutes
	ReuseDay   = "24h"
	ReuseOff   = "off"
)

// Provider.ReuseStore values.
const (
	ReuseInMemory = ""
	ReuseStored   = "stored"
)

const (
	recReuse        = "reuse" // scope hash/request hash → sealed reusedAnswer; "salt" → sealed key
	reuseMemMax     = 4000    // answers in memory
	reuseMemBytes   = 32 << 20
	reuseStoredMax  = 4000 // answers in the database
	reusePruneEvery = 50   // puts
)

type reuseKey struct{}

// WithReuse lets this context's model calls reuse an earlier answer to the
// same request from the same scope ("key:<token>", "user:<id>", …).
func WithReuse(ctx context.Context, scope string) context.Context {
	if scope == "" {
		return ctx
	}
	return context.WithValue(ctx, reuseKey{}, scope)
}

func reuseScope(ctx context.Context) string {
	s, _ := ctx.Value(reuseKey{}).(string)
	return s
}

// reuseTTL: how long a provider's answers are reused; 0 = not at all.
func reuseTTL(p *Provider) time.Duration {
	v := ReuseHour
	if p != nil {
		v = p.Reuse
	}
	switch v {
	case ReuseShort:
		return 10 * time.Minute
	case ReuseDay:
		return 24 * time.Hour
	case ReuseOff:
		return 0
	}
	return time.Hour
}

type reusedAnswer struct {
	Expires time.Time        `json:"expires"`
	Resp    llm.ChatResponse `json:"resp"`
}

// reuseFingerprint: what decides the answer, as JSON.
func reuseFingerprint(provider string, p *Provider, req llm.ChatRequest) ([]byte, bool) {
	version := "" // a saved change to the provider (its model, address) starts afresh
	if p != nil {
		version = p.UpdatedAt.String()
	}
	b, err := json.Marshal(struct {
		Provider    string            `json:"p"`
		Version     string            `json:"v"`
		Model       string            `json:"m"`
		Messages    []llm.ChatMessage `json:"msgs"`
		Tools       []llm.ToolDef     `json:"tools,omitempty"`
		Temperature *float64          `json:"t"`
		MaxTokens   int               `json:"max"`
		Extra       map[string]any    `json:"x,omitempty"`
		Speakers    []string          `json:"s,omitempty"`
	}{provider, version, req.Model, req.Messages, req.Tools, req.Temperature, req.MaxTokens, req.Extra, req.Speakers})
	return b, err == nil
}

// reusable: whether this call may use (and leave) a reused answer.
func reusable(ctx context.Context, p *Provider, req llm.ChatRequest) bool {
	return reuseScope(ctx) != "" && req.Temperature != nil && *req.Temperature == 0 && reuseTTL(p) > 0
}

// reuseStore: the answers, in memory and in the database.
type reuseStore struct {
	mu      sync.Mutex
	mem     map[string]reusedAnswer
	order   []string // oldest first
	bytes   int
	memSalt []byte
	puts    int
}

var reuseMemSalt = func() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}()

func (s *Service) reuse() *reuseStore {
	s.reuseOnce.Do(func() { s.reuses = &reuseStore{mem: map[string]reusedAnswer{}, memSalt: reuseMemSalt} })
	return s.reuses
}

// stored: whether a provider's answers go in the database (it needs the
// secret key, so they're sealed).
func (s *Service) reuseStoredOn(p *Provider) bool {
	return p != nil && p.ReuseStore == ReuseStored && s.sealer.get() != nil
}

// reuseSalt: the key for the database's hashes, made once and kept sealed.
func (s *Service) reuseSalt(ctx context.Context) ([]byte, bool) {
	if v, ok := s.recGet(recReuse, "salt"); ok {
		if raw, err := s.sealer.open(v); err == nil {
			if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
				return b, true
			}
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, false
	}
	if err := s.recPut(context.WithoutCancel(ctx), recReuse, "salt", s.sealer.seal(hex.EncodeToString(b))); err != nil {
		s.log.Printf("chat: reuse: saving its key: %v", err)
		return nil, false
	}
	return b, true
}

// reuseKeyFor: the record key, scope hash/request hash.
func reuseKeyFor(salt []byte, scope string, fp []byte) string {
	h := hmac.New(sha256.New, salt)
	h.Write([]byte("scope\x00" + scope))
	sc := hex.EncodeToString(h.Sum(nil))[:24]
	h.Reset()
	h.Write([]byte("req\x00" + scope + "\x00"))
	h.Write(fp)
	return sc + "/" + hex.EncodeToString(h.Sum(nil))
}

// reused returns an earlier answer to this request, if there is one.
func (m *meter) reused(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, bool) {
	if !reusable(ctx, m.limits, req) {
		return llm.ChatResponse{}, false
	}
	fp, ok := reuseFingerprint(m.name, m.limits, req)
	if !ok {
		return llm.ChatResponse{}, false
	}
	s, scope := m.svc, reuseScope(ctx)
	var a reusedAnswer
	found := false
	if s.reuseStoredOn(m.limits) {
		salt, ok := s.reuseSalt(ctx)
		if !ok {
			return llm.ChatResponse{}, false
		}
		key := reuseKeyFor(salt, scope, fp)
		if v, ok := s.recGet(recReuse, key); ok {
			if raw, err := s.sealer.open(v); err == nil && json.Unmarshal([]byte(raw), &a) == nil {
				found = true
			}
			if found && time.Now().After(a.Expires) {
				_ = s.recDel(context.WithoutCancel(ctx), recReuse, key)
				found = false
			}
		}
	} else {
		r := s.reuse()
		key := reuseKeyFor(r.memSalt, scope, fp)
		r.mu.Lock()
		a, found = r.mem[key]
		if found && time.Now().After(a.Expires) {
			r.drop(key)
			found = false
		}
		r.mu.Unlock()
	}
	if !found {
		return llm.ChatResponse{}, false
	}
	resp := a.Resp
	resp.InputTokens, resp.OutputTokens, resp.CacheReadTokens, resp.CacheWriteTokens = 0, 0, 0, 0 // nothing was spent
	if req.OnText != nil && resp.Content != "" {
		req.OnText(resp.Content)
	}
	s.log.Printf("chat: provider %s: reused an earlier answer to the same request", m.name)
	return resp, true
}

// keepAnswer stores an answer for the same request again.
func (m *meter) keepAnswer(ctx context.Context, req llm.ChatRequest, resp llm.ChatResponse) {
	if !reusable(ctx, m.limits, req) || (strings.TrimSpace(resp.Content) == "" && len(resp.ToolCalls) == 0) || resp.RanOn || resp.WroteForOthers {
		return
	}
	fp, ok := reuseFingerprint(m.name, m.limits, req)
	if !ok {
		return
	}
	s, scope := m.svc, reuseScope(ctx)
	a := reusedAnswer{Expires: time.Now().Add(reuseTTL(m.limits)), Resp: resp}
	a.Resp.Thinking = "" // not needed again
	b, err := json.Marshal(a)
	if err != nil {
		return
	}
	if s.reuseStoredOn(m.limits) {
		salt, ok := s.reuseSalt(ctx)
		if !ok {
			return
		}
		if err := s.recPut(context.WithoutCancel(ctx), recReuse, reuseKeyFor(salt, scope, fp), s.sealer.seal(string(b))); err != nil {
			s.log.Printf("chat: reuse: saving an answer: %v", err)
			return
		}
		r := s.reuse()
		r.mu.Lock()
		r.puts++
		prune := r.puts%reusePruneEvery == 0
		r.mu.Unlock()
		if prune {
			s.pruneStoredAnswers(context.WithoutCancel(ctx))
		}
		return
	}
	r := s.reuse()
	key := reuseKeyFor(r.memSalt, scope, fp)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.mem[key]; ok {
		r.drop(key)
	}
	r.mem[key] = a
	r.order = append(r.order, key)
	r.bytes += len(b)
	now := time.Now()
	for len(r.order) > 0 && (len(r.mem) > reuseMemMax || r.bytes > reuseMemBytes || now.After(r.mem[r.order[0]].Expires)) {
		r.drop(r.order[0])
	}
}

// drop forgets an answer in memory (r.mu held).
func (r *reuseStore) drop(key string) {
	if a, ok := r.mem[key]; ok {
		if b, err := json.Marshal(a); err == nil {
			r.bytes -= len(b)
		}
		delete(r.mem, key)
	}
	for i, k := range r.order {
		if k == key {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
}

// pruneStoredAnswers deletes expired answers in the database, and the
// oldest when there are too many.
func (s *Service) pruneStoredAnswers(ctx context.Context) {
	type entry struct {
		key     string
		expires time.Time
	}
	var live []entry
	now := time.Now()
	for k, v := range s.recEntries(recReuse, "") {
		if k == "salt" {
			continue
		}
		var a reusedAnswer
		raw, err := s.sealer.open(v)
		if err != nil || json.Unmarshal([]byte(raw), &a) != nil || now.After(a.Expires) {
			_ = s.recDel(ctx, recReuse, k)
			continue
		}
		live = append(live, entry{k, a.Expires})
	}
	if len(live) <= reuseStoredMax {
		return
	}
	// The ones that expire soonest go first.
	for i := 1; i < len(live); i++ {
		for j := i; j > 0 && live[j].expires.Before(live[j-1].expires); j-- {
			live[j], live[j-1] = live[j-1], live[j]
		}
	}
	for _, e := range live[:len(live)-reuseStoredMax] {
		_ = s.recDel(ctx, recReuse, e.key)
	}
}

// ClearReusedAnswers forgets every stored answer (memory and database),
// e.g. when an admin turns reuse off or changes where answers are kept.
func (s *Service) ClearReusedAnswers(ctx context.Context) {
	r := s.reuse()
	r.mu.Lock()
	r.mem, r.order, r.bytes = map[string]reusedAnswer{}, nil, 0
	r.mu.Unlock()
	for k := range s.recEntries(recReuse, "") {
		if k != "salt" {
			_ = s.recDel(ctx, recReuse, k)
		}
	}
}
