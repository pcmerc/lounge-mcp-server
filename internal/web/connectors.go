package web

// Connected apps (chat/connectors.go, internal/connectors).
//
//	GET /ui/connectors/start?app=google[&shared=1]  → the app's sign-in
//	GET /ui/connectors/callback?code&state          → stored; back to the page
//
// The sign-in's state and PKCE verifier ride in a signed, HTTP-only cookie
// for 10 minutes, with who started it; the callback must come back to the
// same signed-in person. Shared connections are an admin's, and need a
// recent password (like other sensitive changes).

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/connectors"
	"mcpserver/internal/mcp"
)

const connCookie = "lounge_conn"

func init() {
	methods["myConnections"] = (*Gateway).myConnections
	methods["setConnectionBots"] = (*Gateway).setConnectionBots
	methods["deleteConnection"] = (*Gateway).deleteConnection
	methods["adminConnectors"] = adminMethod((*Gateway).adminConnectors)
	methods["adminSaveConnectors"] = adminMethod((*Gateway).adminSaveConnectors)
	sensitiveMethods["adminSaveConnectors"] = true
	// Before connecting a shared account: asks for the password if it's
	// not fresh (the connect page itself is a plain link).
	methods["adminFreshAuth"] = adminMethod(func(*Gateway, context.Context, *chat.User, json.RawMessage) (any, *mcp.Error) {
		return map[string]any{"ok": true}, nil
	})
	sensitiveMethods["adminFreshAuth"] = true
	setLimit("setConnectionBots", 120, time.Hour)
}

type connFlow struct {
	connectors.Start
	App    string `json:"a"`
	User   string `json:"u"`
	Shared bool   `json:"sh,omitempty"`
	Exp    int64  `json:"e"`
}

func (g *Gateway) connFail(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/#connect-error="+code, http.StatusSeeOther)
}

func (g *Gateway) handleConnStart(w http.ResponseWriter, r *http.Request, me *chat.User) {
	app := r.URL.Query().Get("app")
	shared := r.URL.Query().Get("shared") == "1"
	cfg, ok := g.chat.ConnectorOn(app)
	switch {
	case !ok:
		g.connFail(w, r, "off")
		return
	case shared && !me.IsAdmin:
		g.connFail(w, r, "admin")
		return
	case shared && !recentlyAuthenticated(r.Context()):
		g.connFail(w, r, "confirm")
		return
	}
	f := connFlow{Start: connectors.NewStart(), App: app, User: me.ID, Shared: shared, Exp: time.Now().Add(10 * time.Minute).Unix()}
	payload, _ := json.Marshal(f)
	value := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(g.sess.sign(append([]byte("lounge-conn:"), payload...)))
	http.SetCookie(w, &http.Cookie{Name: connCookie, Value: value, Path: "/ui/connectors/", MaxAge: 600, HttpOnly: true,
		Secure: g.sess.secure || (g.sess.https != nil && g.sess.https(r)), SameSite: http.SameSiteLaxMode})
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, connectors.Providers[app].AuthCodeURL(cfg, g.chat.ConnectorRedirect(), f.Start), http.StatusFound)
}

func (g *Gateway) handleConnCallback(w http.ResponseWriter, r *http.Request, me *chat.User) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.SetCookie(w, &http.Cookie{Name: connCookie, Value: "", Path: "/ui/connectors/", MaxAge: -1, HttpOnly: true,
		Secure: g.sess.secure || (g.sess.https != nil && g.sess.https(r)), SameSite: http.SameSiteLaxMode})
	var f connFlow
	ck, err := r.Cookie(connCookie)
	if err == nil {
		p64, s64, _ := strings.Cut(ck.Value, ".")
		payload, e1 := base64.RawURLEncoding.DecodeString(p64)
		sig, e2 := base64.RawURLEncoding.DecodeString(s64)
		if e1 != nil || e2 != nil || subtle.ConstantTimeCompare(sig, g.sess.sign(append([]byte("lounge-conn:"), payload...))) != 1 || json.Unmarshal(payload, &f) != nil {
			err = errors.New("bad cookie")
		}
	}
	q := r.URL.Query()
	switch {
	case err != nil || time.Now().Unix() > f.Exp || f.User != me.ID:
		g.connFail(w, r, "expired")
		return
	case subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(f.State)) != 1:
		g.connFail(w, r, "expired")
		return
	case q.Get("error") != "":
		g.connFail(w, r, "denied")
		return
	case f.Shared && !me.IsAdmin:
		g.connFail(w, r, "admin")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	c, err := g.chat.FinishConnection(ctx, f.App, me.ID, f.Shared, q.Get("code"), f.Start)
	if err != nil {
		g.log.Printf("connectors: %s connecting %s: %v", me.ID, f.App, err)
		g.note(r, me.ID, "connectApp", f.App, false, clipText(err.Error(), 200))
		var ie *chat.InputError
		if errors.As(err, &ie) {
			http.Redirect(w, r, "/#connect-error=limit", http.StatusSeeOther)
			return
		}
		g.connFail(w, r, "failed")
		return
	}
	g.note(r, me.ID, "connectApp", f.App, true, "", "account", c.Account, "shared", map[bool]string{true: "yes", false: "no"}[f.Shared])
	http.Redirect(w, r, "/#connected="+c.ID, http.StatusSeeOther)
}

type appInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (g *Gateway) appsOn() []appInfo {
	out := []appInfo{}
	for _, id := range connectors.Order {
		if _, ok := g.chat.ConnectorOn(id); ok {
			out = append(out, appInfo{ID: id, Label: connectors.Providers[id].Label})
		}
	}
	return out
}

func (g *Gateway) myConnections(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	list := g.chat.Connections(me.ID)
	if list == nil {
		list = []chat.Connection{}
	}
	return map[string]any{"apps": g.appsOn(), "connections": list}, nil
}

// connFor: a connection I may change (mine, or a shared one if I'm an admin).
func (g *Gateway) connFor(me *chat.User, id string) (chat.Connection, *mcp.Error) {
	c, err := g.chat.Connection(id)
	if err != nil || (c.Shared && !me.IsAdmin) || (!c.Shared && c.Owner != me.ID) {
		return chat.Connection{}, mcp.NewError(mcp.CodeNotFound, "That connection doesn't exist.")
	}
	return c, nil
}

func (g *Gateway) setConnectionBots(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID   string   `json:"id"`
		Bots []string `json:"bots"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if len(p.Bots) > 200 {
		return nil, badParams("That's too many bots.")
	}
	c, e := g.connFor(me, p.ID)
	if e != nil {
		return nil, e
	}
	if c.Shared && !recentlyAuthenticated(ctx) {
		return nil, reauthError()
	}
	out, err := g.chat.SetConnectionBots(ctx, c.ID, p.Bots, func(b chat.Bot) bool {
		if c.Shared {
			return true // an admin's choice
		}
		// Bots that can run commands or reach admin-only tools never get a
		// person's files, nor bots they can't use.
		return g.canUseBot(me, &b) && (me.IsAdmin || !b.HasRestrictedTools())
	})
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"connection": out}, nil
}

func (g *Gateway) deleteConnection(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.connFor(me, p.ID)
	if e != nil {
		return nil, e
	}
	if err := g.chat.DeleteConnection(ctx, c.ID); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"ok": true}, nil
}

type connectorsView struct {
	BaseURL string                    `json:"base_url"`
	Apps    map[string]map[string]any `json:"apps"`
}

func (g *Gateway) adminConnectors(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	c := g.chat.Connectors()
	v := connectorsView{BaseURL: c.BaseURL, Apps: map[string]map[string]any{}}
	for _, id := range connectors.Order {
		a := c.Apps[id]
		p := connectors.Providers[id]
		v.Apps[id] = map[string]any{"label": p.Label, "help": p.Help, "enabled": a.Enabled, "client_id": a.ClientID, "has_secret": a.ClientSecret != "",
			"tenant": a.Tenant, "base_url": a.BaseURL, "scopes": p.Scopes}
	}
	suggested := ""
	if mc, ok := g.mailConfig(ctx); ok {
		suggested = strings.TrimRight(mc.BaseURL, "/")
	}
	shared := g.chat.Connections("")
	if shared == nil {
		shared = []chat.Connection{}
	}
	return map[string]any{"config": v, "order": connectors.Order, "suggested_base": suggested, "redirect": g.chat.ConnectorRedirect(), "shared": shared, "on": g.appsOn()}, nil
}

func (g *Gateway) adminSaveConnectors(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Config chat.ConnectorsConfig `json:"config"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, err := g.chat.SaveConnectors(ctx, p.Config); err != nil {
		return nil, inputOrInternal(err)
	}
	var on []string
	for id, a := range p.Config.Apps {
		if a.Enabled {
			on = append(on, id)
		}
	}
	slices.Sort(on)
	g.log.Printf("web: %s saved connected apps (on: %v)", me.ID, on)
	return g.adminConnectors(ctx, me, nil)
}
