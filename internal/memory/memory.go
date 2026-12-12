// Package memory provides session-scoped memory with vector search.
//
// The MemoryStore interface is the seam from the article: swap InMemory for a
// MySQL- or Qdrant-backed implementation without touching the server. The
// built-in store uses a dependency-free feature-hashing embedder, so semantic
// quality is "keyword-ish"; plug in a real Embedder for true embeddings.
package memory

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"mcpserver/internal/ids"
)

type Item struct {
	ID        string            `json:"id"`
	SessionID string            `json:"session_id"`
	Content   string            `json:"content"`
	Tags      []string          `json:"tags,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	Timestamp time.Time         `json:"timestamp"`
	Score     float64           `json:"score,omitempty"`
	Vector    []float32         `json:"-"`
}

type Store interface {
	AddMemory(ctx context.Context, sessionID string, item Item) (Item, error)
	// Search ranks items by similarity to query. All tags must match.
	// An empty query returns the most recent matching items.
	Search(ctx context.Context, sessionID, query string, tags []string, limit int) ([]Item, error)
	Recent(ctx context.Context, sessionID string, limit int) ([]Item, error)
	// DeleteSession removes every item in a session and reports how many.
	DeleteSession(ctx context.Context, sessionID string) (int, error)
}

type Embedder interface {
	Embed(text string) []float32
}

// ---------------------------------------------------------------- embedder

// HashEmbedder maps tokens into a fixed-size vector via FNV hashing and
// L2-normalizes it, so cosine similarity is a dot product.
type HashEmbedder struct{ Dims int }

func (h HashEmbedder) Embed(text string) []float32 {
	dims := h.Dims
	if dims <= 0 {
		dims = 512
	}
	v := make([]float32, dims)
	for _, tok := range Tokenize(text) {
		f := fnv.New32a()
		f.Write([]byte(tok))
		v[f.Sum32()%uint32(dims)]++
	}
	var norm float64
	for _, x := range v {
		norm += float64(x * x)
	}
	if norm > 0 {
		n := float32(math.Sqrt(norm))
		for i := range v {
			v[i] /= n
		}
	}
	return v
}

var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and are as at be but by for from has have i in is it its
		of on or that the this to was were will with you your we our my me what which who how`) {
		stopwords[w] = true
	}
}

func Tokenize(text string) []string {
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fields[:0]
	for _, f := range fields {
		if len(f) > 1 && !stopwords[f] {
			out = append(out, f)
		}
	}
	return out
}

// Cosine is the dot product of two L2-normalized vectors.
func Cosine(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i] * b[i])
	}
	return s
}

// ---------------------------------------------------------------- store

type InMemory struct {
	mu       sync.RWMutex
	sessions map[string][]Item
	embedder Embedder
	path     string
}

// NewInMemory creates a store. If path is non-empty, memory is loaded from and
// saved to that JSON file.
func NewInMemory(e Embedder, path string) (*InMemory, error) {
	if e == nil {
		e = HashEmbedder{}
	}
	m := &InMemory{sessions: map[string][]Item{}, embedder: e, path: path}
	if path == "" {
		return m, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &m.sessions); err != nil {
			return nil, err
		}
	}
	for sid, items := range m.sessions {
		for i := range items {
			items[i].Vector = e.Embed(items[i].Content)
		}
		m.sessions[sid] = items
	}
	return m, nil
}

func (m *InMemory) AddMemory(_ context.Context, sessionID string, item Item) (Item, error) {
	if sessionID == "" {
		return Item{}, errors.New("session_id is required")
	}
	if strings.TrimSpace(item.Content) == "" {
		return Item{}, errors.New("content is required")
	}
	tags, err := normalizeTags(item.Tags)
	if err != nil {
		return Item{}, err
	}
	item.Tags = tags
	if item.ID == "" {
		item.ID = ids.New()
	}
	if item.Timestamp.IsZero() {
		item.Timestamp = time.Now().UTC()
	}
	item.SessionID = sessionID
	item.Score = 0
	item.Vector = m.embedder.Embed(item.Content)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[sessionID] = append(m.sessions[sessionID], item)
	if err := m.saveLocked(); err != nil {
		return Item{}, err
	}
	return public(item), nil
}

func (m *InMemory) Recent(_ context.Context, sessionID string, limit int) ([]Item, error) {
	return m.filter(sessionID, nil, limit), nil
}

func (m *InMemory) DeleteSession(_ context.Context, sessionID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.sessions[sessionID])
	if n == 0 {
		return 0, nil
	}
	delete(m.sessions, sessionID)
	return n, m.saveLocked()
}

func (m *InMemory) Search(_ context.Context, sessionID, query string, tags []string, limit int) ([]Item, error) {
	if strings.TrimSpace(query) == "" {
		return m.filter(sessionID, tags, limit), nil
	}
	if limit <= 0 {
		limit = 10
	}
	q := m.embedder.Embed(query)

	m.mu.RLock()
	var candidates []Item
	for _, it := range m.sessions[sessionID] {
		if hasAll(it.Tags, tags) {
			candidates = append(candidates, it)
		}
	}
	m.mu.RUnlock()
	return rank(q, candidates, limit), nil
}

// rank scores candidates (which must carry Vectors) against q and returns the
// top `limit` with a positive score, best first, newest first on ties.
func rank(q []float32, candidates []Item, limit int) []Item {
	hits := []Item{}
	for _, it := range candidates {
		if s := Cosine(q, it.Vector); s > 0 {
			c := public(it)
			c.Score = math.Round(s*1000) / 1000
			hits = append(hits, c)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Timestamp.After(hits[j].Timestamp)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// filter returns newest-first items with all tags.
func (m *InMemory) filter(sessionID string, tags []string, limit int) []Item {
	if limit <= 0 {
		limit = 20
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := m.sessions[sessionID]
	out := []Item{}
	for i := len(items) - 1; i >= 0 && len(out) < limit; i-- {
		if hasAll(items[i].Tags, tags) {
			out = append(out, public(items[i]))
		}
	}
	return out
}

func (m *InMemory) saveLocked() error {
	if m.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(m.sessions, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(m.path), ".memory-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), m.path)
}

func public(it Item) Item {
	it.Vector = nil
	it.Tags = append([]string(nil), it.Tags...)
	if it.Metadata != nil {
		md := make(map[string]string, len(it.Metadata))
		for k, v := range it.Metadata {
			md[k] = v
		}
		it.Metadata = md
	}
	return it
}

func hasAll(have, want []string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			if strings.EqualFold(h, w) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
