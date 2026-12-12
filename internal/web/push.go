package web

// Notifications on people's devices (Web Push): a browser that allows them
// gets one when, while its owner isn't looking, someone messages them
// directly, @mentions them, a bot answers in their direct chat, or their
// video is done. The same kinds as email notifications, chosen in Your
// profile. The service worker (/sw.js) shows them, and skips one for the
// conversation already open in front of you.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/webpush"
)

const (
	pushSeenWindow = 45 * time.Second // a page of theirs checked in this recently: they're looking
	pushGap        = 20 * time.Second // one notification per conversation per person this often
)

func init() {
	methods["pushInfo"] = (*Gateway).pushInfo
	methods["pushSubscribe"] = (*Gateway).pushSubscribe
	methods["pushUnsubscribe"] = (*Gateway).pushUnsubscribe
	methods["pushTest"] = (*Gateway).pushTest
}

type pushState struct {
	mu   sync.Mutex
	last map[string]time.Time // user|conversation → last notification
}

func (g *Gateway) pushInfo(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	k, err := g.chat.PushKeys(ctx)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "Couldn't set up notifications: %v", err)
	}
	devices := []map[string]any{}
	for _, s := range g.chat.PushSubs(me.ID) {
		devices = append(devices, map[string]any{"endpoint": s.Endpoint, "agent": s.Agent, "created_at": s.CreatedAt})
	}
	return map[string]any{"public_key": k.Public, "devices": devices, "notify": me.Profile.Notify}, nil
}

func (g *Gateway) pushSubscribe(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Subscription webpush.Subscription `json:"subscription"`
		Agent        string               `json:"agent"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	device, _ := ctx.Value(deviceKey{}).(string)
	if err := g.chat.AddPushSub(ctx, me.ID, p.Subscription, agentOf(p.Agent), device); err != nil {
		return nil, inputOrInternal(err)
	}
	return g.pushInfo(ctx, me, nil)
}

func (g *Gateway) pushUnsubscribe(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Endpoint string `json:"endpoint"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.RemovePushSub(ctx, me.ID, p.Endpoint); err != nil {
		return nil, inputOrInternal(err)
	}
	return g.pushInfo(ctx, me, nil)
}

// pushTest sends a notification to each of my devices now.
func (g *Gateway) pushTest(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	subs := g.chat.PushSubs(me.ID)
	if len(subs) == 0 {
		return nil, badParams("Turn notifications on in this browser first.")
	}
	sent, failed := g.pushTo(ctx, me.ID, pushPayload{Title: "Lounge", Body: "Notifications work on this device.", Tag: "test", URL: "/"})
	if sent == 0 {
		return nil, mcp.NewError(mcp.CodeInternal, "No device took it: %s", strings.Join(failed, "; "))
	}
	return map[string]any{"sent": sent, "failed": failed}, nil
}

type pushPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Conv  string `json:"conv,omitempty"`
	Tag   string `json:"tag,omitempty"`
	URL   string `json:"url"`
}

// sender is the Web Push sender, with the server's keys.
func (g *Gateway) sender(ctx context.Context) (*webpush.Sender, error) {
	k, err := g.chat.PushKeys(ctx)
	if err != nil {
		return nil, err
	}
	subject := "mailto:lounge@localhost"
	if g.pushContact != "" {
		subject = g.pushContact
	} else if c, ok := g.mailConfig(ctx); ok && c.From != "" {
		subject = "mailto:" + c.From
	} else if g.passkeyOrigin != "" {
		subject = g.passkeyOrigin
	}
	return &webpush.Sender{Keys: k, Subject: subject, Client: g.pushClient}, nil
}

// pushTo sends to every device of a person; subscriptions that are gone
// are forgotten.
func (g *Gateway) pushTo(ctx context.Context, userID string, p pushPayload) (sent int, failed []string) {
	if g.testCopy {
		return 0, []string{errTestCopy.Error()}
	}
	g.prunePushSubs(ctx, userID)
	subs := g.chat.PushSubs(userID)
	if len(subs) == 0 {
		return 0, nil
	}
	s, err := g.sender(ctx)
	if err != nil {
		return 0, []string{err.Error()}
	}
	payload, _ := json.Marshal(p)
	for _, sub := range subs {
		err := s.Send(ctx, sub.Subscription, webpush.Message{Payload: payload, Topic: topicOf(p.Tag), Urgency: "high", TTL: 12 * time.Hour})
		switch {
		case err == nil:
			sent++
		case errors.Is(err, webpush.ErrGone):
			_ = g.chat.RemovePushSub(ctx, userID, sub.Endpoint)
		default:
			g.log.Printf("web: notification to %s (%s): %v", userID, sub.Agent, err)
			failed = append(failed, sub.Agent+": "+err.Error())
		}
	}
	return sent, failed
}

// topicOf: push services allow only base64url characters, up to 32.
func topicOf(tag string) string {
	var b strings.Builder
	for _, r := range tag {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() == 32 {
			break
		}
	}
	return b.String()
}

// pushNote sends one notification about a conversation, unless the person
// is looking or just got one about it.
func (g *Gateway) pushNote(ctx context.Context, u chat.User, convID, title, body string) {
	if g.notify.seenWithin(u.ID, pushSeenWindow) {
		return
	}
	key := u.ID + "|" + convID
	g.push.mu.Lock()
	if g.push.last == nil {
		g.push.last = map[string]time.Time{}
	}
	if time.Since(g.push.last[key]) < pushGap {
		g.push.mu.Unlock()
		return
	}
	g.push.last[key] = time.Now()
	g.push.mu.Unlock()
	g.pushTo(ctx, u.ID, pushPayload{Title: title, Body: body, Conv: convID, Tag: convID, URL: "/#" + convID})
}

// handleServiceWorker serves /sw.js from the site's root, so it can show
// notifications for the whole site.
func (g *Gateway) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := staticFS.ReadFile("static/sw.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

func (g *Gateway) handleManifest(w http.ResponseWriter, r *http.Request) {
	b, err := staticFS.ReadFile("static/manifest.webmanifest")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

// prunePushSubs drops notifications for devices that are signed out (by
// signing out, from another device, a password change or going unused).
func (g *Gateway) prunePushSubs(ctx context.Context, userID string) {
	u, err := g.chat.Store().GetUser(ctx, userID)
	if err != nil {
		return
	}
	live := map[string]bool{}
	for _, d := range g.chat.Devices(u.ID, passMark(u.PasswordHash)) {
		live[d.ID] = true
	}
	_ = g.chat.RemovePushSubsOf(ctx, u.ID, func(device string) bool { return live[device] })
}
