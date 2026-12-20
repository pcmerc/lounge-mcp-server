package chat

// API access for agents (Hermes, other MCP clients, anything that speaks
// the OpenAI API). People make personal tokens (Your profile → API access):
// a token acts as its owner, with the owner's permissions, limited further
// to what it's allowed (its scopes) and until it expires. Only a hash of the
// secret is kept; the secret is shown once. Admins can see and revoke
// every token, and make agent accounts: members with no password that only
// work through tokens, which people @mention in rooms like anyone else.
// The web package does the HTTP side (web/apiaccess.go).

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/ids"
)

const (
	recToken = "apitoken" // token id → APIToken
	recAgent = "agent"    // user id → Agent

	FeatureAPI = "api"

	tokenPrefix    = "lng_"
	maxUserTokens  = 20
	tokenTouchEach = time.Minute // how often last-used is saved
)

// Scopes: what a token may do.
const (
	ScopeRead  = "read"  // read conversations, search, mentions
	ScopePost  = "post"  // send messages, create rooms
	ScopeBots  = "bots"  // ask bots, use them as models (/v1)
	ScopeAdmin = "admin" // admin methods, for admins' tokens only
)

// Scopes lists them in the order the token screen shows them.
var Scopes = []string{ScopeRead, ScopePost, ScopeBots, ScopeAdmin}

// APIToken is a token as kept (never the secret).
type APIToken struct {
	ID        string    `json:"id"`
	User      string    `json:"user"`
	Name      string    `json:"name"`
	Scopes    []string  `json:"scopes"`
	Hash      string    `json:"hash,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at,omitempty"` // zero: never
	LastUsed  time.Time `json:"last_used,omitempty"`
	LastIP    string    `json:"last_ip,omitempty"`
}

// Can reports whether the token has a scope.
func (t APIToken) Can(scope string) bool {
	for _, s := range t.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// Expired reports whether it no longer works.
func (t APIToken) Expired() bool { return !t.ExpiresAt.IsZero() && time.Now().After(t.ExpiresAt) }

// Public is the token as shown (no hash).
func (t APIToken) Public() APIToken { t.Hash = ""; return t }

// Agent marks an account as an outside agent.
type Agent struct {
	User      string    `json:"user"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	About     string    `json:"about,omitempty"`   // what it is ("Hermes on the office server")
	Webhook   string    `json:"webhook,omitempty"` // where mentions are sent (optional)
	Secret    string    `json:"secret,omitempty"`  // signs webhook calls (X-Lounge-Signature)
	// Managing it (agentmgmt.go).
	Owner          string       `json:"owner,omitempty"` // a person who manages it, besides admins
	Paused         bool         `json:"paused,omitempty"`
	PausedBy       string       `json:"paused_by,omitempty"`
	PausedAt       time.Time    `json:"paused_at,omitzero"`
	Policy         *AgentPolicy `json:"policy,omitempty"` // nil: made before policies (no limits)
	WebhookByAdmin bool         `json:"webhook_by_admin,omitempty"`
}

var errBadToken = errors.New("invalid or expired token")

func hashSecret(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])
}

func randomSecret(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return strings.ToLower(strings.TrimRight(base32.StdEncoding.EncodeToString(b), "="))
}

// CreateAPIToken makes a token for user (made by `by`, the user or an
// admin). days 0: never expires. It returns the secret, shown once.
func (s *Service) CreateAPIToken(ctx context.Context, user User, by, name string, scopes []string, days int) (string, APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return "", APIToken{}, inputErr("give the token a name (up to 60 characters), like \"Hermes on my laptop\"")
	}
	if days < 0 || days > 3650 {
		return "", APIToken{}, inputErr("a token can last up to 10 years")
	}
	seen := map[string]bool{}
	var keep []string
	for _, sc := range Scopes {
		for _, want := range scopes {
			if want == sc && !seen[sc] {
				seen[sc] = true
				keep = append(keep, sc)
			}
		}
	}
	for _, want := range scopes {
		if !seen[want] {
			return "", APIToken{}, inputErr("unknown permission %q", want)
		}
	}
	if len(keep) == 0 {
		return "", APIToken{}, inputErr("choose at least one thing the token may do")
	}
	if seen[ScopeAdmin] && !user.IsAdmin {
		return "", APIToken{}, inputErr("only admins' tokens can use admin features")
	}
	if len(s.APITokens(user.ID)) >= maxUserTokens {
		return "", APIToken{}, inputErr("that's %d tokens: revoke one you don't use first", maxUserTokens)
	}
	t := APIToken{ID: strings.ReplaceAll(ids.New(), "-", "")[:12], User: user.ID, Name: name, Scopes: keep, CreatedBy: by, CreatedAt: time.Now().UTC()}
	if days > 0 {
		t.ExpiresAt = t.CreatedAt.AddDate(0, 0, days)
	}
	secret := randomSecret(24)
	t.Hash = hashSecret(secret)
	if err := s.recPut(ctx, recToken, t.ID, jsonString(t)); err != nil {
		return "", APIToken{}, err
	}
	return tokenPrefix + t.ID + "_" + secret, t.Public(), nil
}

func (s *Service) token(id string) (APIToken, bool) {
	v, ok := s.recGet(recToken, id)
	if !ok {
		return APIToken{}, false
	}
	var t APIToken
	if jsonUnmarshal(v, &t) != nil {
		return APIToken{}, false
	}
	return t, true
}

// APITokens lists a person's tokens, newest first.
func (s *Service) APITokens(user string) []APIToken {
	var out []APIToken
	for _, t := range s.AllAPITokens() {
		if t.User == user {
			out = append(out, t)
		}
	}
	return out
}

// AllAPITokens lists every token, newest first (no hashes).
func (s *Service) AllAPITokens() []APIToken {
	var out []APIToken
	for id := range s.recEntries(recToken, "") {
		if t, ok := s.token(id); ok {
			out = append(out, t.Public())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// RevokeAPIToken deletes a token. user "" means any (admins).
func (s *Service) RevokeAPIToken(ctx context.Context, id, user string) error {
	t, ok := s.token(id)
	if !ok || (user != "" && t.User != user) {
		return ErrNotFound
	}
	return s.recDel(ctx, recToken, id)
}

// RevokeAPITokensOf deletes all of someone's own tokens, and returns how
// many there were: a new password and signing out everywhere do this, so a
// token made with a stolen password or session stops working too. An
// agent's tokens are left alone: its owner manages them (Agents screen).
func (s *Service) RevokeAPITokensOf(ctx context.Context, user string) (int, error) {
	if s.IsAgent(user) {
		return 0, nil
	}
	n := 0
	for _, t := range s.APITokens(user) {
		if err := s.recDel(ctx, recToken, t.ID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// revokeUserTokens: an account is gone.
func (s *Service) revokeUserTokens(ctx context.Context, user string) {
	for _, t := range s.APITokens(user) {
		_ = s.recDel(ctx, recToken, t.ID)
	}
	_ = s.recDel(ctx, recAgent, user)
}

var touched sync.Map // token id → time last-used was saved

// CheckAPIToken finds the token a request carries (lng_<id>_<secret>) and
// notes its use. Every failure is the same error.
func (s *Service) CheckAPIToken(ctx context.Context, raw, ip string) (APIToken, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, tokenPrefix) {
		return APIToken{}, errBadToken
	}
	id, secret, ok := strings.Cut(strings.TrimPrefix(raw, tokenPrefix), "_")
	if !ok || id == "" || secret == "" || len(id) > 40 {
		return APIToken{}, errBadToken
	}
	t, ok := s.token(id)
	if !ok || subtle.ConstantTimeCompare([]byte(t.Hash), []byte(hashSecret(secret))) != 1 || t.Expired() {
		return APIToken{}, errBadToken
	}
	if last, ok := touched.Load(id); !ok || time.Since(last.(time.Time)) > tokenTouchEach || t.LastIP != ip {
		touched.Store(id, time.Now())
		t.LastUsed, t.LastIP = time.Now().UTC(), ip
		_ = s.recPut(ctx, recToken, id, jsonString(t))
	}
	return t.Public(), nil
}

// ---------------------------------------------------------------- agents

// Agents lists the agent accounts.
func (s *Service) Agents() []Agent {
	var out []Agent
	for id := range s.recEntries(recAgent, "") {
		if a, ok := s.AgentOf(id); ok {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].User < out[j].User })
	return out
}

// AgentOf reports whether an account is an agent.
func (s *Service) AgentOf(user string) (Agent, bool) {
	v, ok := s.recGet(recAgent, user)
	if !ok {
		return Agent{}, false
	}
	var a Agent
	if jsonUnmarshal(v, &a) != nil {
		return Agent{}, false
	}
	return a, true
}

// IsAgent: a quick check for profiles.
func (s *Service) IsAgent(user string) bool {
	_, ok := s.recGet(recAgent, user)
	return ok
}

// SaveAgent records (or changes) an agent account. A webhook gets a signing
// secret the first time.
func (s *Service) SaveAgent(ctx context.Context, a Agent) (Agent, error) {
	if len(a.About) > 300 {
		return Agent{}, inputErr("keep the description under 300 characters")
	}
	a.Webhook = strings.TrimSpace(a.Webhook)
	if a.Webhook != "" && !strings.HasPrefix(a.Webhook, "https://") && !strings.HasPrefix(a.Webhook, "http://") {
		return Agent{}, inputErr("the webhook must be an http:// or https:// address")
	}
	if old, ok := s.AgentOf(a.User); ok {
		a.CreatedAt, a.CreatedBy = old.CreatedAt, old.CreatedBy
		if a.Secret == "" {
			a.Secret = old.Secret
		}
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	if a.Secret == "" {
		a.Secret = randomSecret(20)
	}
	if err := s.recPut(ctx, recAgent, a.User, jsonString(a)); err != nil {
		return Agent{}, err
	}
	s.directoryChanged() // the agent badge
	return a, nil
}

// OnActivity is called (in its own goroutine) for each new "Mentions &
// replies" entry: the web side sends agents' entries to their webhooks.
func (s *Service) OnActivity(fn func(user string, a Activity)) { s.onActivity = fn }
