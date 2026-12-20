package web

// Managing agents (chat/agentmgmt.go): the Agents screen's methods (for
// admins and each agent's owner), the limits every token request from an
// agent goes through, webhook deliveries with retries, and alerts (Lounge
// activity, push, email).

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/netguard"
	"mcpserver/internal/oidc"
)

func init() {
	for name, fn := range map[string]method{
		"agents":            (*Gateway).agentsList,
		"agentDetail":       (*Gateway).agentDetail,
		"agentSave":         (*Gateway).agentSave,
		"agentPause":        (*Gateway).agentPause,
		"agentNewToken":     (*Gateway).agentNewToken,
		"agentRevokeToken":  (*Gateway).agentRevokeToken,
		"agentRotateSecret": (*Gateway).agentRotateSecret,
		"agentTestWebhook":  (*Gateway).agentTestWebhook,
		"agentDecide":       (*Gateway).agentDecide,
		"agentEvents":       (*Gateway).agentEvents,
	} {
		methods[name] = fn
	}
	methods["adminAgentSettings"] = adminMethod((*Gateway).adminAgentSettings)
	setLimit("agentNewToken", 20, time.Hour)
	sensitiveMethods["agentNewToken"] = true // like createApiToken (apiaccess.go)
	setLimit("agentTestWebhook", 10, time.Minute)
	setLimit("agentRotateSecret", 20, time.Hour)
}

// managedAgent: an agent I may manage.
func (g *Gateway) managedAgent(ctx context.Context, me *chat.User, id string) (chat.Agent, chat.User, *mcp.Error) {
	a, ok := g.chat.AgentOf(id)
	if !ok || !chat.CanManageAgent(*me, a) {
		return chat.Agent{}, chat.User{}, mcp.NewError(mcp.CodeNotFound, "That agent isn't one you manage.")
	}
	u, err := g.chat.Store().GetUser(ctx, id)
	if err != nil {
		return chat.Agent{}, chat.User{}, mcp.NewError(mcp.CodeNotFound, "That agent's account is gone.")
	}
	return a, u, nil
}

// agentView is an agent as the Agents screen shows it (the webhook secret
// only to its managers, which everyone seeing this is).
func (g *Gateway) agentView(ctx context.Context, a chat.Agent, u chat.User) map[string]any {
	owner := ""
	if a.Owner != "" {
		if o, err := g.chat.Store().GetUser(ctx, a.Owner); err == nil {
			owner = o.Label()
		}
	}
	return map[string]any{"user": a.User, "display_name": u.Label(), "about": a.About, "owner": a.Owner, "owner_name": owner,
		"webhook": a.Webhook, "webhook_lan": a.WebhookLAN(), "paused": a.Paused, "paused_by": a.PausedBy, "paused_at": a.PausedAt,
		"policy": a.Rules(), "legacy": a.Policy == nil, "created_at": a.CreatedAt, "created_by": a.CreatedBy,
		"health": g.chat.HealthOf(a), "usage": g.chat.AgentUsage(a.User)}
}

func (g *Gateway) agentsList(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	list := []map[string]any{}
	for _, a := range g.chat.AgentsFor(*me) {
		u, err := g.chat.Store().GetUser(ctx, a.User)
		if err != nil {
			continue
		}
		list = append(list, g.agentView(ctx, a, u))
	}
	return map[string]any{"agents": list, "admin": me.IsAdmin, "api_on": g.apiOn(), "log_days": g.chat.AgentLogDays(), "base": g.apiBase(ctx)}, nil
}

func (g *Gateway) agentDetail(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, u, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	v := g.agentView(ctx, a, u)
	v["secret"] = a.Secret
	tokens := g.chat.APITokens(a.User)
	if tokens == nil {
		tokens = []chat.APIToken{}
	}
	v["tokens"] = tokens
	// Its rooms (titles only), to choose from.
	rooms := []map[string]any{}
	if convs, err := g.chat.Store().ListConversations(ctx, chat.ConversationFilter{ParticipantKind: chat.KindUser, ParticipantID: a.User, Limit: 500}); err == nil {
		for _, c := range convs {
			title := c.Title
			if c.Kind == chat.ConvDirect {
				title = "Direct chat"
				for _, m := range c.Participants {
					if m.ID != a.User {
						title = "Direct chat with " + m.ID
					}
				}
			}
			rooms = append(rooms, map[string]any{"id": c.ID, "title": title, "kind": c.Kind})
		}
	}
	v["rooms"] = rooms
	held := []map[string]any{}
	for _, h := range g.chat.HeldPosts(a.User) {
		title := ""
		if c, err := g.chat.Store().GetConversation(ctx, h.Conv); err == nil {
			title = c.Title
		}
		held = append(held, map[string]any{"id": h.ID, "conversation_id": h.Conv, "conversation": title, "text": h.Text, "bot": h.Bot, "at": h.At})
	}
	v["held"] = held
	v["deliveries"] = g.chat.Deliveries(a.User)
	v["events"] = g.chat.AgentEvents(a.User, time.Time{}, 100)
	v["base"] = g.apiBase(ctx)
	v["admin"] = me.IsAdmin
	return v, nil
}

func (g *Gateway) agentSave(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID          string            `json:"id"`
		DisplayName string            `json:"display_name"`
		About       string            `json:"about"`
		Webhook     string            `json:"webhook"`
		Owner       *string           `json:"owner"` // admins only
		Policy      *chat.AgentPolicy `json:"policy"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, u, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	if p.Owner != nil && *p.Owner != a.Owner {
		if !me.IsAdmin {
			return nil, forbidden("Only an admin can change who owns an agent.")
		}
		if _, err := g.chat.SetAgentOwner(ctx, a.User, strings.ToLower(strings.TrimSpace(*p.Owner))); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	if p.Webhook != a.Webhook {
		if p.Webhook != "" {
			if err := netguard.CheckURL(p.Webhook); err != nil {
				return nil, badParams(capitalize(err.Error()) + ".")
			}
		}
		if _, err := g.chat.SetAgentWebhook(ctx, a.User, p.Webhook, me.IsAdmin); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	if p.Policy != nil {
		if _, err := g.chat.SaveAgentPolicy(ctx, a.User, *p.Policy); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	if cur, ok := g.chat.AgentOf(a.User); ok {
		cur.About = truncateRunes(strings.TrimSpace(p.About), 300)
		if _, err := g.chat.SaveAgent(ctx, cur); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	if name := strings.TrimSpace(p.DisplayName); name != "" && name != u.DisplayName {
		u.DisplayName = truncateRunes(name, 60)
		if _, err := g.chat.Store().UpdateUser(ctx, u); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	g.chat.NoteAgentEvent(a.User, chat.AgentEvent{Action: "settings", OK: true, Note: "changed by " + me.ID})
	g.log.Printf("web: %s changed agent %s", me.ID, a.User)
	return g.agentDetail(ctx, me, rawJSON(map[string]string{"id": a.User}))
}

func rawJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func (g *Gateway) agentPause(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID     string `json:"id"`
		Paused bool   `json:"paused"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, _, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	if _, err := g.chat.SetAgentPaused(ctx, a.User, me.ID, p.Paused); err != nil {
		return nil, inputOrInternal(err)
	}
	g.note(requestOf(ctx), me.ID, map[bool]string{true: "agentPause", false: "agentResume"}[p.Paused], a.User, true, "")
	return g.agentDetail(ctx, me, rawJSON(map[string]string{"id": a.User}))
}

func requestOf(ctx context.Context) *http.Request {
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	return r
}

func (g *Gateway) agentNewToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p tokenParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if !g.apiOn() {
		return nil, forbidden("API access is off on this server: an admin turns it on under Settings.")
	}
	_, u, e := g.managedAgent(ctx, me, p.User)
	if e != nil {
		return nil, e
	}
	for _, s := range p.Scopes {
		if s == chat.ScopeAdmin {
			return nil, badParams("Agents' tokens can't have the admin permission.")
		}
	}
	secret, t, err := g.chat.CreateAPIToken(ctx, u, me.ID, p.Name, p.Scopes, p.Days)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.chat.NoteAgentEvent(u.ID, chat.AgentEvent{Action: "token_made", OK: true, Note: t.Name + " by " + me.ID})
	return map[string]any{"token": t, "secret": secret, "base": g.apiBase(ctx)}, nil
}

func (g *Gateway) agentRevokeToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, _, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	if err := g.chat.RevokeAPIToken(ctx, p.Token, a.User); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That token is already gone.")
	}
	g.chat.NoteAgentEvent(a.User, chat.AgentEvent{Action: "token_revoked", OK: true, Note: "by " + me.ID})
	return g.agentDetail(ctx, me, rawJSON(map[string]string{"id": a.User}))
}

func (g *Gateway) agentRotateSecret(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, _, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	if _, err := g.chat.RotateAgentSecret(ctx, a.User); err != nil {
		return nil, inputOrInternal(err)
	}
	g.chat.NoteAgentEvent(a.User, chat.AgentEvent{Action: "secret_rotated", OK: true, Note: "by " + me.ID})
	return g.agentDetail(ctx, me, rawJSON(map[string]string{"id": a.User}))
}

func (g *Gateway) agentTestWebhook(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, _, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	if a.Webhook == "" {
		return nil, badParams("That agent has no webhook.")
	}
	d := g.deliver(ctx, a, "test", map[string]any{"type": "test", "agent": a.User, "at": time.Now().UTC()}, 1)
	return map[string]any{"ok": d.OK, "status": d.Status, "error": d.Error}, nil
}

// agentDecide approves (posts, as the agent) or rejects a waiting post.
func (g *Gateway) agentDecide(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID      string `json:"id"`
		Post    string `json:"post"`
		Approve bool   `json:"approve"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, u, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	h, err := g.chat.TakeHeldPost(ctx, a.User, p.Post)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That post isn't waiting any more.")
	}
	if !p.Approve {
		g.chat.NoteAgentEvent(a.User, chat.AgentEvent{Action: "rejected", Conv: h.Conv, OK: true, Note: "by " + me.ID})
		return g.agentDetail(ctx, me, rawJSON(map[string]string{"id": a.User}))
	}
	params := map[string]any{"conversation_id": h.Conv, "content": h.Text, "reply_to": h.ReplyTo, "thread": h.Thread}
	if h.Bot != "" {
		params["bot"] = h.Bot
	}
	agent := g.decorate(&u)
	agent.IsAdmin = false
	actx := chat.WithUntrusted(context.WithValue(ctx, approvedKey{}, true)) // posted as the agent, with its permissions
	if _, e := g.safeCall(actx, methods["send"], agent, rawJSON(params), "send"); e != nil {
		g.chat.NoteAgentEvent(a.User, chat.AgentEvent{Action: "approved", Conv: h.Conv, OK: false, Error: e.Message, Note: "by " + me.ID})
		return nil, mcp.NewError(e.Code, "Couldn't post it: %s", e.Message)
	}
	g.chat.NoteAgentEvent(a.User, chat.AgentEvent{Action: "approved", Conv: h.Conv, OK: true, Note: "by " + me.ID})
	return g.agentDetail(ctx, me, rawJSON(map[string]string{"id": a.User}))
}

type approvedKey struct{}

func (g *Gateway) agentEvents(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID     string    `json:"id"`
		Before time.Time `json:"before"`
		Limit  int       `json:"limit"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	a, _, e := g.managedAgent(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	return map[string]any{"events": g.chat.AgentEvents(a.User, p.Before, p.Limit), "days": g.chat.AgentLogDays()}, nil
}

func (g *Gateway) adminAgentSettings(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		LogDays int `json:"log_days"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SetAgentLogDays(ctx, p.LogDays); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"log_days": g.chat.AgentLogDays()}, nil
}

// ---------------------------------------------------------------- the limits on every request

// agentGate applies an agent's policy to a method it's calling. held is
// the answer for a post that now waits for approval.
func (g *Gateway) agentGate(ctx context.Context, c *apiCaller, method string, params any) (held any, e *mcp.Error) {
	a, ok := g.chat.AgentOf(c.user.ID)
	if !ok {
		return nil, nil
	}
	p := a.Rules()
	var args map[string]any
	_ = json.Unmarshal(rawJSON(params), &args)
	str := func(k string) string { v, _ := args[k].(string); return v }
	switch method {
	case "createRoom":
		if !p.AllowCreateRooms {
			return nil, forbidden("This agent isn't allowed to create rooms (its owner can allow it on the Agents screen).")
		}
	case "openDirect":
		if (str("user") != "" || str("kind") == chat.KindUser) && !p.AllowDirect {
			return nil, forbidden("This agent isn't allowed to start direct chats with people.")
		}
	case "send":
		conv := str("conversation_id")
		cv, err := g.chat.Store().GetConversation(ctx, conv)
		if err != nil {
			return nil, mcp.NewError(mcp.CodeNotFound, "That conversation doesn't exist.")
		}
		if cv.Kind == chat.ConvDirect {
			if !p.AllowDirect {
				for _, m := range cv.Participants {
					if m.Kind == chat.KindUser && m.ID != a.User {
						return nil, forbidden("This agent isn't allowed to post in direct chats with people.")
					}
				}
			}
		} else if !p.MayPostIn(conv) {
			return nil, forbidden("This agent isn't allowed to post in that room (its owner chooses its rooms on the Agents screen).")
		}
		if err := g.chat.UseAgentAllowance(ctx, a.User, "post"); err != nil {
			return nil, mcp.NewError(codeTooMany, "%s", err.Error())
		}
		if p.NeedsApproval(conv) && ctx.Value(approvedKey{}) == nil {
			if _, err := g.chat.Store().GetConversation(ctx, conv); err != nil {
				return nil, mcp.NewError(mcp.CodeNotFound, "That conversation doesn't exist.")
			}
			if _, e := g.readable(ctx, c.user, conv); e != nil { // it must be able to post there at all
				return nil, e
			}
			h, err := g.chat.HoldAgentPost(ctx, chat.HeldPost{Agent: a.User, Conv: conv, Text: truncateRunes(str("content"), 20000), ReplyTo: str("reply_to"), Thread: str("thread"), Bot: str("bot")})
			if err != nil {
				return nil, inputOrInternal(err)
			}
			return map[string]any{"held": map[string]any{"id": h.ID, "conversation_id": conv,
				"note": "Your message is waiting for a person to approve it before it appears. Don't send it again."}}, nil
		}
	}
	return nil, nil
}

// agentNote logs a call an agent made (never what it wrote).
func (g *Gateway) agentNote(r *http.Request, c *apiCaller, action, conv string, e *mcp.Error) {
	if !g.chat.IsAgent(c.user.ID) {
		return
	}
	ev := chat.AgentEvent{Action: action, Conv: conv, OK: e == nil, IP: g.clientIP(r)}
	if e != nil {
		ev.Error = e.Message
	}
	g.chat.NoteAgentEvent(c.user.ID, ev)
}

// ---------------------------------------------------------------- webhooks

// deliver posts to an agent's webhook, signed, trying up to tries times
// (waiting 2 and then 8 seconds) on network errors and 5xx answers, and
// keeps the outcome.
func (g *Gateway) deliver(ctx context.Context, a chat.Agent, kind string, body any, tries int) chat.Delivery {
	start := time.Now()
	d := chat.Delivery{At: start.UTC(), Kind: kind}
	waits := []time.Duration{2 * time.Second, 8 * time.Second}
	for d.Tries = 1; ; d.Tries++ {
		status, err := g.sendWebhook(ctx, a, body)
		d.Status, d.Error = status, ""
		if err != nil {
			d.Error = err.Error()
		} else if status >= 300 {
			d.Error = fmt.Sprintf("it answered %d", status)
		}
		d.OK = err == nil && status < 300
		if d.OK || (err == nil && status < 500) || d.Tries >= tries {
			break
		}
		select {
		case <-ctx.Done():
			d.Error = "gave up: " + d.Error
			d.Millis = int(time.Since(start).Milliseconds())
			g.chat.NoteDelivery(ctx, a.User, d)
			return d
		case <-time.After(waits[min(d.Tries-1, len(waits)-1)]):
		}
	}
	d.Millis = int(time.Since(start).Milliseconds())
	g.chat.NoteDelivery(ctx, a.User, d)
	g.chat.NoteWebhook(a.User, d.OK) // the dashboard
	return d
}

// webhookClient: no redirects; an owner's webhook can't reach private
// addresses (only an admin's can), and never link-local or metadata ones.
func webhookClient(lan bool) *http.Client {
	cl := oidc.SafeClient(lan)
	cl.Timeout = 10 * time.Second
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return cl
}

// sendWebhook posts JSON, signed: X-Lounge-Signature: sha256=HMAC(secret, body).
func (g *Gateway) sendWebhook(ctx context.Context, a chat.Agent, body any) (int, error) {
	if err := netguard.CheckURL(a.Webhook); err != nil {
		return 0, err
	}
	data, _ := json.Marshal(body)
	mac := hmac.New(sha256.New, []byte(a.Secret))
	mac.Write(data)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Webhook, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Lounge-webhook")
	req.Header.Set("X-Lounge-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := webhookClient(a.WebhookLAN()).Do(req)
	if err != nil {
		var ue interface{ Unwrap() error }
		if errors.As(err, &ue) && ue.Unwrap() != nil {
			err = ue.Unwrap()
		}
		return 0, fmt.Errorf("couldn't reach it: %v", err)
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

// agentActivity sends an agent's new mention or reply to its webhook; a
// paused agent's mentions get a note to the person instead.
func (g *Gateway) agentActivity(user string, a chat.Activity) {
	ag, ok := g.chat.AgentOf(user)
	if !ok || !g.apiOn() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if ag.Paused {
		if a.Kind == chat.ActMention || a.Kind == chat.ActThread {
			g.chat.NotePausedMention(ctx, ag, a)
		}
		return
	}
	if ag.Webhook == "" {
		return
	}
	body := map[string]any{"type": a.Kind, "agent": user, "activity": a}
	if m, err := g.chat.Store().GetMessage(ctx, a.ConversationID, a.MessageID); err == nil && m.Data["e2e"] == nil {
		body["message"] = agentMessage(m)
	}
	if c, err := g.chat.Store().GetConversation(ctx, a.ConversationID); err == nil {
		body["conversation"] = map[string]any{"id": c.ID, "kind": c.Kind, "title": c.Title}
	}
	if d := g.deliver(ctx, ag, a.Kind, body, 3); !d.OK {
		g.log.Printf("web: agent %s's webhook: %s", user, d.Error)
	}
}

// ---------------------------------------------------------------- alerts

// agentAlert tells an agent's owner and the admins: in the Lounge, by push,
// and by email (to a confirmed address, when the server can send email).
func (g *Gateway) agentAlert(a chat.Agent, kind, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	who := map[string]chat.User{}
	if a.Owner != "" {
		if u, err := g.chat.Store().GetUser(ctx, a.Owner); err == nil {
			who[u.ID] = u
		}
	}
	if users, err := g.chat.Store().ListUsers(ctx, 10000); err == nil {
		for _, u := range users {
			if g.decorate(&u).IsAdmin {
				who[u.ID] = u
			}
		}
	}
	title := map[string]string{chat.AlertSilent: "An agent has gone quiet", chat.AlertWebhook: "An agent's webhook is failing",
		chat.AlertLimit: "An agent hit a limit", chat.AlertApproval: "An agent's post needs approval"}[kind]
	mc, mailOK := g.mailConfig(ctx)
	for _, u := range who {
		g.chat.AddAgentNotice(ctx, u.ID, a, text)
		g.pushTo(ctx, u.ID, pushPayload{Title: title, Body: text, Tag: "agent-" + a.User + "-" + kind, URL: "/#agents/" + a.User})
		if mailOK && u.Email != "" && u.EmailVerified {
			_ = g.sendMail(ctx, mc, u.Email, u.Label(), "Lounge: "+title, text+"\n\nOpen the Agents screen in the Lounge to see more.")
		}
	}
	g.log.Printf("web: agent alert (%s) for %s to %d people", kind, a.User, len(who))
}
