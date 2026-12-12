package chat

// Monitoring: the tokens Prometheus (or another scraper) uses to read
// /metrics (web/metrics.go), and a hook that tells the metrics about each
// call to a model.
//
// A token is shown once, when it's made; only its SHA-256 is kept, so a
// copy of the database doesn't give anyone a working token.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

const (
	recMetricsToken  = "metricstoken" // sha256(token) hex → MetricsToken
	maxMetricsTokens = 20
	metricsPrefix    = "lmt_"
)

// MetricsToken is what's kept about a token (never the token itself).
type MetricsToken struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  time.Time `json:"last_used,omitempty"`
	LastIP    string    `json:"last_ip,omitempty"`
}

func metricsHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// MetricsTokens lists the tokens, newest first.
func (s *Service) MetricsTokens() []MetricsToken {
	var out []MetricsToken
	for _, v := range s.recEntries(recMetricsToken, "") {
		var t MetricsToken
		if json.Unmarshal([]byte(v), &t) == nil {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// MakeMetricsToken makes a token and returns it (the only time it's seen).
func (s *Service) MakeMetricsToken(ctx context.Context, name, by string) (MetricsToken, string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len([]rune(name)) > 60 {
		return MetricsToken{}, "", errors.New("give the token a name (up to 60 characters)")
	}
	if len(s.recEntries(recMetricsToken, "")) >= maxMetricsTokens {
		return MetricsToken{}, "", errors.New("that's the most monitoring tokens there can be: delete one first")
	}
	raw := make([]byte, 32)
	idb := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return MetricsToken{}, "", err
	}
	if _, err := rand.Read(idb); err != nil {
		return MetricsToken{}, "", err
	}
	secret := metricsPrefix + base64.RawURLEncoding.EncodeToString(raw)
	t := MetricsToken{ID: hex.EncodeToString(idb), Name: name, CreatedBy: by, CreatedAt: time.Now().UTC()}
	b, _ := json.Marshal(t)
	if err := s.recPut(ctx, recMetricsToken, metricsHash(secret), string(b)); err != nil {
		return MetricsToken{}, "", err
	}
	return t, secret, nil
}

// DeleteMetricsToken removes a token by its id. It stops working at once.
func (s *Service) DeleteMetricsToken(ctx context.Context, id string) (MetricsToken, error) {
	for k, v := range s.recEntries(recMetricsToken, "") {
		var t MetricsToken
		if json.Unmarshal([]byte(v), &t) == nil && t.ID == id {
			return t, s.recDel(ctx, recMetricsToken, k)
		}
	}
	return MetricsToken{}, ErrNotFound
}

// CheckMetricsToken says whether a token is one of ours, and notes its use
// (at most once a minute, so scrapes don't write all the time).
func (s *Service) CheckMetricsToken(ctx context.Context, token, ip string) bool {
	if !strings.HasPrefix(token, metricsPrefix) || len(token) > 100 {
		return false
	}
	key := metricsHash(token) // (a lookup by hash: the token itself is never compared)
	v, ok := s.recGet(recMetricsToken, key)
	if !ok {
		return false
	}
	var t MetricsToken
	if json.Unmarshal([]byte(v), &t) != nil {
		return false
	}
	if time.Since(t.LastUsed) > time.Minute || t.LastIP != ip {
		t.LastUsed, t.LastIP = time.Now().UTC(), ip
		b, _ := json.Marshal(t)
		_ = s.recPut(context.WithoutCancel(ctx), recMetricsToken, key, string(b))
	}
	return true
}

// ModelCall is one call to a model, for the metrics.
type ModelCall struct {
	Provider string // the admin's name for the backend
	Model    string
	Took     time.Duration
	In, Out  int    // tokens
	Outcome  string // ok, error, timeout, limit, canceled
}

// SetModelObserver sets what's told about each call to a model.
func (s *Service) SetModelObserver(f func(ModelCall)) { s.modelObserver = f }

func (s *Service) observeModel(name string, req llmModelName, started time.Time, in, out int, err error, ctx context.Context) {
	f := s.modelObserver
	if f == nil {
		return
	}
	outcome := "ok"
	var te timeoutError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		outcome = "canceled"
	case errors.Is(err, ErrOverLimit):
		outcome = "limit"
	case errors.As(err, &te) || isTimeout(err):
		outcome = "timeout"
	default:
		outcome = "error"
	}
	f(ModelCall{Provider: name, Model: string(req), Took: time.Since(started), In: in, Out: out, Outcome: outcome})
}

type llmModelName string

// BusySlots: plugin downloads and skill-script containers running now.
func BusySlots() (fetches, scripts int) { return len(fetchSlots), len(scriptSlots) }

// Ping checks the database can be reached (the health check).
func (s *Service) Ping(ctx context.Context) error {
	if p, ok := s.store.(interface{ Ping(context.Context) error }); ok {
		return p.Ping(ctx)
	}
	_, err := s.store.Settings(ctx)
	return err
}
