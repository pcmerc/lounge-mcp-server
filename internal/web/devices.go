package web

// Your profile → Where you're signed in, and the admins' activity log.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"mcpserver/internal/activity"
	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

type deviceKey struct{}

func init() {
	methods["myDevices"] = (*Gateway).myDevices
	methods["signOutDevice"] = (*Gateway).signOutDevice
	methods["adminUserDevices"] = adminMethod((*Gateway).adminUserDevices)
	methods["adminActivity"] = adminMethod((*Gateway).adminActivity)
	sensitiveMethods["adminActivity"] = true // it shows where people sign in from
}

func (g *Gateway) devicesView(ctx context.Context, u *chat.User) []map[string]any {
	this, _ := ctx.Value(deviceKey{}).(string)
	out := []map[string]any{}
	for _, d := range g.chat.Devices(u.ID, passMark(u.PasswordHash)) {
		v := map[string]any{"id": d.ID, "agent": d.Agent, "ip": d.IP, "how": d.How, "created_at": d.CreatedAt, "last_seen": d.LastSeen}
		if d.ID == this {
			v["this"] = true
		}
		out = append(out, v)
	}
	return out
}

func (g *Gateway) myDevices(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	u, err := g.chat.Store().GetUser(ctx, me.ID) // with the password hash
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return map[string]any{"devices": g.devicesView(ctx, &u)}, nil
}

func (g *Gateway) signOutDevice(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if this, _ := ctx.Value(deviceKey{}).(string); this == p.ID {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "That's this device: use Sign out instead.")
	}
	if err := g.chat.RemoveDevice(ctx, me.ID, p.ID); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That device is already signed out.")
	}
	return g.myDevices(ctx, me, nil)
}

func (g *Gateway) adminUserDevices(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	_, u, e := g.target(ctx, raw)
	if e != nil {
		return nil, e
	}
	full, err := g.chat.Store().GetUser(ctx, u.ID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "No such account.")
	}
	return map[string]any{"devices": g.devicesView(ctx, &full)}, nil
}

// agentOf names a browser and system from a User-Agent, roughly.
func agentOf(ua string) string {
	browser := "A browser"
	for _, b := range []struct{ token, name string }{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser", "Samsung Internet"}, {"Firefox/", "Firefox"},
		{"FxiOS", "Firefox"}, {"CriOS", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(ua, b.token) {
			browser = b.name
			break
		}
	}
	system := ""
	for _, o := range []struct{ token, name string }{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"},
		{"Mac OS X", "Mac"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(ua, o.token) {
			system = o.name
			break
		}
	}
	if ua == "" {
		return "Unknown"
	}
	if system == "" {
		return browser
	}
	return browser + " on " + system
}

// ---------------------------------------------------------------- activity log

// note records something in the activity log. detail is key, value pairs.
func (g *Gateway) note(r *http.Request, who, action, target string, ok bool, errText string, detail ...string) {
	if action == "sign-in" {
		how := ""
		for i := 0; i+1 < len(detail); i += 2 {
			if detail[i] == "how" {
				how = detail[i+1]
			}
		}
		g.metrics.signIn(how, ok)
	}
	if g.activity == nil {
		return
	}
	e := activity.Entry{Who: who, Action: action, Target: target, OK: ok, Error: errText}
	if r != nil {
		e.IP = g.clientIP(r)
	}
	for i := 0; i+1 < len(detail); i += 2 {
		if e.Detail == nil {
			e.Detail = map[string]string{}
		}
		e.Detail[detail[i]] = detail[i+1]
	}
	if err := g.activity.Add(e); err != nil {
		g.log.Printf("web: activity log: %v", err)
	}
}

// Which RPCs go in the log: everything sensitive, every admin change, and
// the account and publishing changes people make. Lists and reads don't.
var (
	auditedRe  = regexp.MustCompile(`^(admin)?(Save|Delete|Remove|Set|Reset|End|Make|Create|Publish|Unpublish|Update|Free|Pull|Invite|Disable|Enable|Rename|Turn|Grant|Revoke|Start|Stop|Test|Send|Check|Probe|Import|Add|Change|Confirm|Fix)|^(save|delete|remove|set|reset|publish|unpublish|update|make|create|disable|enable|change|signOut|passkey|mfa|backup|invite|add|share|review|import|pluginInstall|pluginUpdate|pluginUninstall|pluginBrowse)`)
	notAudited = map[string]bool{"deleteMessage": true, "saveMessage": true, "createPoll": true, "createRoom": true, "deleteRoom": false, "setReadAloud": true, "updateMe": true,
		"adminCheckDocker": true, "createConversation": true, "setAutoReply": true, "saveDraft": true, "removeBot": true,
		"mfaStatus": true, "passkeyStatus": true, "setMute": true, "adminCheckModels": true} // only look (or too small to note)
)

func audited(method string) bool {
	return sensitiveMethods[method] || (auditedRe.MatchString(method) && !notAudited[method])
}

// paramsNote keeps the identifying parts of an RPC's parameters (never
// secrets).
func paramsNote(raw json.RawMessage) (target string, detail []string) {
	var p map[string]any
	if json.Unmarshal(raw, &p) != nil {
		return "", nil
	}
	for _, k := range []string{"id", "user_id", "name", "bot", "conversation_id", "message_id", "kind", "visibility", "preset", "url", "base_url", "source", "plugin"} {
		v, ok := p[k]
		if !ok {
			continue
		}
		s, ok := v.(string)
		if !ok || s == "" || len(s) > 200 {
			continue
		}
		if target == "" && (k == "id" || k == "user_id" || k == "name" || k == "bot") {
			target = s
			continue
		}
		if u, err := url.Parse(s); err == nil && u.User != nil { // never a password or token typed into a link
			u.User = nil
			s = u.String()
		}
		detail = append(detail, k, s)
	}
	if vals, ok := p["values"].(map[string]any); ok { // settings: which switches
		for k, v := range vals {
			if b, ok := v.(bool); ok && len(detail) < 40 {
				detail = append(detail, k, map[bool]string{true: "on", false: "off"}[b])
			}
		}
	}
	return target, detail
}

func (g *Gateway) adminActivity(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Who    string `json:"who"`
		Text   string `json:"text"`
		Failed bool   `json:"failed"`
		Before string `json:"before"`
		Limit  int    `json:"limit"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if g.activity == nil {
		return map[string]any{"entries": []any{}, "off": true}, nil
	}
	f := activity.Filter{Who: p.Who, Text: p.Text, Failed: p.Failed, Limit: p.Limit}
	if p.Before != "" {
		f.Before, _ = time.Parse(time.RFC3339Nano, p.Before)
	}
	list, err := g.activity.Read(f)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "Couldn't read the activity log: %v", err)
	}
	if list == nil {
		list = []activity.Entry{}
	}
	return map[string]any{"entries": list, "file": g.activity.Path}, nil
}
