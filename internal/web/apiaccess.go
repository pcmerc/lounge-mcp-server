package web

// API access for agents: personal tokens (Your profile → API access), the
// admins' overview, agent accounts, the check every API request goes
// through, and agents' webhooks. The endpoints themselves are in
// agentmcp.go (/lounge/mcp) and openai.go (/v1/…). chat/apitokens.go keeps
// the tokens.
//
// A request with a token acts as the token's owner, exactly as if they'd
// made it in the Lounge (same permission checks, rate limits and activity
// log), limited further by the token's scopes. Never more: a token isn't a
// fresh sign-in, so the admin actions that ask for your password again are
// refused, and an admin's token only reaches admin methods with the admin
// scope. Tokens work only over HTTPS (or from this machine), and only while
// Settings → API access for agents is on.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/netguard"
)

func init() {
	methods["apiTokens"] = (*Gateway).apiTokens
	methods["createApiToken"] = (*Gateway).createAPIToken
	methods["deleteApiToken"] = (*Gateway).deleteAPIToken
	methods["adminApiAccess"] = adminMethod((*Gateway).adminAPIAccess)
	methods["adminDeleteApiToken"] = adminMethod((*Gateway).adminDeleteAPIToken)
	methods["adminCreateAgent"] = adminMethod((*Gateway).adminCreateAgent)
	methods["adminSaveAgent"] = adminMethod((*Gateway).adminSaveAgent)
	methods["adminCreateAgentToken"] = adminMethod((*Gateway).adminCreateAgentToken)
	methods["adminTestAgentWebhook"] = adminMethod((*Gateway).adminTestAgentWebhook)
	setLimit("createApiToken", 10, time.Hour)
	// A token outlasts the session that makes it: someone with a stolen
	// session cookie mustn't be able to make one without the password.
	sensitiveMethods["createApiToken"] = true
	sensitiveMethods["adminCreateAgentToken"] = true
	setLimit("adminCreateAgentToken", 20, time.Hour)
	setLimit("adminTestAgentWebhook", 10, time.Minute)
}

func (g *Gateway) apiOn() bool { return g.chat.FeatureOn(chat.FeatureAPI) }

// apiBase is the address agents connect to, as this request reached us.
func (g *Gateway) apiBase(ctx context.Context) string {
	if r, ok := ctx.Value(requestKey{}).(*http.Request); ok && r != nil {
		scheme := "http"
		if g.requestIsHTTPS(r) {
			scheme = "https"
		}
		return scheme + "://" + r.Host
	}
	return ""
}

type requestKey struct{}

func (g *Gateway) apiTokens(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	list := g.chat.APITokens(me.ID)
	if list == nil {
		list = []chat.APIToken{}
	}
	return map[string]any{"tokens": list, "on": g.apiOn(), "scopes": chat.Scopes, "admin": me.IsAdmin}, nil
}

type tokenParams struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
	Days   int      `json:"days"`
	User   string   `json:"user"` // admins: an agent account
}

func (g *Gateway) createAPIToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p tokenParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if !g.apiOn() {
		return nil, forbidden("API access is off on this server: an admin turns it on under Settings.")
	}
	if g.chat.IsAgent(me.ID) {
		return nil, forbidden("Agent accounts get their tokens from an admin.")
	}
	secret, t, err := g.chat.CreateAPIToken(ctx, *me, me.ID, p.Name, p.Scopes, p.Days)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s made API token %s (%s)", me.ID, t.ID, strings.Join(t.Scopes, ", "))
	expires := "It doesn't expire."
	if !t.ExpiresAt.IsZero() {
		expires = "It expires on " + t.ExpiresAt.Format("2 January 2006") + "."
	}
	g.notifySecurity(*me, "A Lounge API token was made", fmt.Sprintf("An API token, %q, was just made for your Lounge account (%s). It can: %s. %s\n\nIf you didn't make it, revoke it under Your profile → API access, and change your password (that revokes all your tokens).",
		t.Name, me.ID, strings.Join(t.Scopes, ", "), expires))
	return map[string]any{"token": t, "secret": secret}, nil
}

// revokeTokensFor revokes someone's API tokens when their password is set
// (signing out everywhere does it in chat.EndSessions). It returns how many.
func (g *Gateway) revokeTokensFor(ctx context.Context, userID, why string) int {
	n, err := g.chat.RevokeAPITokensOf(ctx, userID)
	if err != nil {
		g.log.Printf("web: revoking %s's API tokens (%s): %v", userID, why, err)
	}
	if n > 0 {
		g.log.Printf("web: revoked %d API token(s) of %s: %s", n, userID, why)
	}
	return n
}

// ownTokens: how many API tokens of their own someone has (not an agent's).
func (g *Gateway) ownTokens(userID string) int {
	if g.chat.IsAgent(userID) {
		return 0
	}
	return len(g.chat.APITokens(userID))
}

func (g *Gateway) deleteAPIToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.RevokeAPIToken(ctx, p.ID, me.ID); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That token is already gone.")
	}
	return g.apiTokens(ctx, me, nil)
}

func (g *Gateway) adminAPIAccess(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	tokens := g.chat.AllAPITokens()
	if tokens == nil {
		tokens = []chat.APIToken{}
	}
	agents := []map[string]any{}
	for _, a := range g.chat.Agents() {
		u, err := g.chat.Store().GetUser(ctx, a.User)
		if err != nil {
			continue
		}
		agents = append(agents, map[string]any{"user": a.User, "display_name": u.Label(), "about": a.About, "webhook": a.Webhook,
			"secret": a.Secret, "created_at": a.CreatedAt, "created_by": a.CreatedBy})
	}
	return map[string]any{"tokens": tokens, "agents": agents, "on": g.apiOn(), "scopes": chat.Scopes}, nil
}

func (g *Gateway) adminDeleteAPIToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.RevokeAPIToken(ctx, p.ID, ""); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That token is already gone.")
	}
	return g.adminAPIAccess(ctx, me, nil)
}

type agentParams struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	About       string `json:"about"`
	Webhook     string `json:"webhook"`
	Owner       string `json:"owner"`
}

// adminCreateAgent makes an account with no password, marked as an agent.
func (g *Gateway) adminCreateAgent(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p agentParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if !handleRe.MatchString(id) {
		return nil, badParams("Usernames are 2-32 characters: lowercase letters, numbers, dots, dashes and underscores.")
	}
	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = id
	}
	about := strings.TrimSpace(p.About)
	bio := "An AI agent connected through the Lounge's API."
	if about != "" {
		bio = about
	}
	u, err := g.chat.CreateUser(ctx, chat.User{ID: id, DisplayName: name,
		Profile: chat.Profile{Avatar: "⚙", Color: pickColor(id), Bio: truncateRunes(bio, 300)}})
	var ie *chat.InputError
	switch {
	case errors.Is(err, chat.ErrExists):
		return nil, badParams("That username is taken.")
	case errors.As(err, &ie):
		return nil, badParams(ie.Msg)
	case err != nil:
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	pol := chat.DefaultAgentPolicy()
	a, err := g.chat.SaveAgent(ctx, chat.Agent{User: u.ID, CreatedBy: me.ID, About: about, Policy: &pol})
	if err != nil {
		return nil, inputOrInternal(err)
	}
	if p.Owner != "" {
		if a, err = g.chat.SetAgentOwner(ctx, u.ID, strings.ToLower(strings.TrimSpace(p.Owner))); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	if p.Webhook != "" {
		if err := netguard.CheckURL(p.Webhook); err != nil {
			return nil, badParams(capitalize(err.Error()) + ".")
		}
		if a, err = g.chat.SetAgentWebhook(ctx, u.ID, p.Webhook, true); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	g.log.Printf("web: %s made agent account %s", me.ID, u.ID)
	return map[string]any{"agent": a}, nil
}

func (g *Gateway) adminSaveAgent(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p agentParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	old, ok := g.chat.AgentOf(p.ID)
	if !ok {
		return nil, mcp.NewError(mcp.CodeNotFound, "That isn't an agent account.")
	}
	old.About = strings.TrimSpace(p.About)
	if _, err := g.chat.SaveAgent(ctx, old); err != nil {
		return nil, inputOrInternal(err)
	}
	if p.Webhook != old.Webhook {
		if p.Webhook != "" {
			if err := netguard.CheckURL(p.Webhook); err != nil {
				return nil, badParams(capitalize(err.Error()) + ".")
			}
		}
		if _, err := g.chat.SetAgentWebhook(ctx, old.User, p.Webhook, true); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	return g.adminAPIAccess(ctx, me, nil)
}

func (g *Gateway) adminCreateAgentToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p tokenParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if !g.chat.IsAgent(p.User) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That isn't an agent account.")
	}
	u, err := g.chat.Store().GetUser(ctx, p.User)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That account is gone.")
	}
	secret, t, err := g.chat.CreateAPIToken(ctx, *g.decorate(&u), me.ID, p.Name, p.Scopes, p.Days)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"token": t, "secret": secret}, nil
}

func (g *Gateway) adminTestAgentWebhook(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, ok := g.chat.AgentOf(p.ID)
	if !ok || a.Webhook == "" {
		return nil, badParams("That agent has no webhook.")
	}
	d := g.deliver(ctx, a, "test", map[string]any{"type": "test", "agent": a.User, "at": time.Now().UTC()}, 1)
	if !d.OK {
		return map[string]any{"ok": false, "status": d.Status, "error": d.Error}, nil
	}
	return map[string]any{"ok": true, "status": d.Status}, nil
}

func setLimit(method string, max int, window time.Duration) {
	actionLimits[method] = struct {
		max    int
		window time.Duration
	}{max, window}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ---------------------------------------------------------------- checking a request

// apiCaller is who an API request acts as.
type apiCaller struct {
	user  *chat.User
	token chat.APIToken
}

// apiAuth finds the caller, or writes the error. The error says what to fix
// without saying whether a token exists.
func (g *Gateway) apiAuth(w http.ResponseWriter, r *http.Request) (*apiCaller, bool) {
	fail := func(status int, msg string) (*apiCaller, bool) {
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Bearer realm="lounge"`)
		}
		writeJSON(w, status, map[string]any{"error": map[string]string{"message": msg, "type": "invalid_request_error"}})
		return nil, false
	}
	if !g.apiOn() {
		return fail(http.StatusForbidden, "API access is off on this server (an admin turns it on under Settings → API access for agents).")
	}
	if !g.requestIsHTTPS(r) && !fromThisMachine(r) {
		return fail(http.StatusForbidden, "API tokens only work over HTTPS.")
	}
	ip := g.clientIP(r)
	if g.authIPs.blocked(g.limitKey(r)) {
		w.Header().Set("Retry-After", "300")
		return fail(http.StatusTooManyRequests, "Too many failed attempts from your network. Try again in a few minutes.")
	}
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		raw = r.Header.Get("X-Api-Key")
	}
	t, err := g.chat.CheckAPIToken(r.Context(), raw, ip)
	if err != nil {
		g.authIPs.fail(g.limitKey(r))
		g.chat.NoteAPIRefused("bad_auth") // the dashboard
		return fail(http.StatusUnauthorized, "Invalid or expired API token. Make one under Your profile → API access.")
	}
	u, err := g.chat.Store().GetUser(r.Context(), t.User)
	if err != nil {
		return fail(http.StatusUnauthorized, "Invalid or expired API token. Make one under Your profile → API access.")
	}
	me := g.decorate(&u)
	if !t.Can(chat.ScopeAdmin) {
		me.IsAdmin = false // an admin's token without the admin scope is an ordinary member
	}
	if g.needsVerify(me) {
		return fail(http.StatusForbidden, "Confirm your account's email address first.")
	}
	if !g.apiLimit.allow(t.ID) {
		g.chat.NoteAPIRefused("limited")
		w.Header().Set("Retry-After", "60")
		return fail(http.StatusTooManyRequests, "That's a lot of requests: wait a minute.")
	}
	if ag, isAgent := g.chat.AgentOf(me.ID); isAgent {
		if ag.Paused {
			g.chat.NoteAgentEvent(me.ID, chat.AgentEvent{Action: "refused", OK: false, Error: "paused", IP: ip})
			return fail(http.StatusForbidden, "This agent is paused: its owner or an admin resumes it on the Agents screen.")
		}
		g.chat.NoteAgentSeen(me.ID, ip)
	}
	g.chat.NoteAPIRequest(t.ID, false)
	return &apiCaller{user: me, token: t}, true
}

// apiContext is the request's context for methods called through a token.
func (g *Gateway) apiContext(r *http.Request, c *apiCaller) context.Context {
	ctx := r.Context()
	if !c.user.IsAdmin {
		ctx = chat.WithUntrusted(ctx)
	}
	ctx = context.WithValue(ctx, requestKey{}, r)
	return context.WithValue(ctx, apiCallerKey{}, c)
}

type apiCallerKey struct{}

// apiLogged: through a token, posting is logged too (not in the browser).
var apiLogged = map[string]bool{"send": true, "createRoom": true, "openDirect": true}

// isAPIPath: the endpoints for API tokens.
func isAPIPath(p string) bool { return p == "/lounge/mcp" || strings.HasPrefix(p, "/v1/") }

func fromThisMachine(r *http.Request) bool {
	a, ok := remoteAddr(r)
	return ok && a.IsLoopback() && r.Header.Get("X-Forwarded-For") == ""
}

// callAs runs a Lounge method as the caller: the same checks, limits and
// activity log as in the browser.
func (g *Gateway) callAs(r *http.Request, c *apiCaller, method string, params any) (json.RawMessage, *mcp.Error) {
	fn, ok := methods[method]
	if !ok {
		return nil, mcp.NewError(mcp.CodeMethodNotFound, "unknown method %s", method)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "%v", err)
	}
	if sensitiveMethods[method] {
		return nil, forbidden("That needs a fresh sign-in in the Lounge; it can't be done with an API token.")
	}
	if g.limitHit(c.user, method) {
		return nil, mcp.NewError(codeTooMany, "That's a lot in a short time. Wait a moment and try again.")
	}
	ctx := g.apiContext(r, c)
	if held, e := g.agentGate(ctx, c, method, params); e != nil { // an agent's limits (agents.go)
		return nil, e
	} else if held != nil {
		out, _ := json.Marshal(held)
		return out, nil
	}
	res, e := g.safeCall(ctx, fn, c.user, raw, method)
	if e == nil && method == "send" {
		g.chat.NoteAPIPost(c.token.ID) // the dashboard
	}
	if audited(method) || apiLogged[method] {
		target, detail := paramsNote(raw)
		errText := ""
		if e != nil {
			errText = e.Message
		}
		g.note(r, c.user.ID, method, target, e == nil, errText, append(detail, "via", "API token "+c.token.Name)...)
	}
	if e != nil {
		return nil, e
	}
	out, err := json.Marshal(res)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return out, nil
}

// apiLimiter: requests per token per minute.
type apiLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

const apiPerMinute = 240

func (l *apiLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string][]time.Time{}
	}
	now := time.Now()
	keep := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	if len(keep) >= apiPerMinute {
		l.hits[key] = keep
		return false
	}
	l.hits[key] = append(keep, now)
	return true
}
