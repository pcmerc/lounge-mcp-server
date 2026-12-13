package web

// Lounge Code in the browser: starting and using a conversation's code
// session, its live session page, and the admin settings.
//
// Who may do what: starting a session follows the admins' setting (admins,
// some groups, or everyone). Once a conversation has one, its members can
// use it (run commands, read files, download the workspace), as they could
// by asking a bot with the Code skill. Stopping and deleting it is for
// whoever started it and admins.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["codeStatus"] = (*Gateway).codeStatus
	methods["codeEvents"] = (*Gateway).codeEvents
	methods["startCode"] = (*Gateway).startCode
	methods["codeRun"] = (*Gateway).codeRun
	methods["codeRead"] = (*Gateway).codeRead
	methods["codeList"] = (*Gateway).codeList
	methods["codeStop"] = (*Gateway).codeStop
	methods["codeResume"] = (*Gateway).codeResume
	methods["codeDelete"] = (*Gateway).codeDelete
	methods["codeChangeImage"] = (*Gateway).codeChangeImage
	methods["codeSetMode"] = (*Gateway).codeSetMode
	methods["codeDecide"] = (*Gateway).codeDecide
	methods["codeCheckpoints"] = (*Gateway).codeCheckpoints
	methods["codeCheckpointDiff"] = (*Gateway).codeCheckpointDiff
	methods["codeUndo"] = (*Gateway).codeUndo
	methods["publishCodePage"] = (*Gateway).publishCodePage
	methods["adminCodeConfig"] = adminMethod((*Gateway).adminCodeConfig)
	methods["adminSaveCodeConfig"] = adminMethod((*Gateway).adminSaveCodeConfig)
	methods["adminCheckDocker"] = adminMethod((*Gateway).adminCheckDocker)
	methods["adminPullCodeImage"] = adminMethod((*Gateway).adminPullCodeImage)
	methods["adminCodeSessions"] = adminMethod((*Gateway).adminCodeSessions)
	sensitiveMethods["adminSaveCodeConfig"] = true // it decides where commands run
	sensitiveMethods["adminPullCodeImage"] = true
}

type codeParams struct {
	ConversationID string `json:"conversation_id"`
}

// codeConv: the conversation, which I must belong to, and its session.
func (g *Gateway) codeConv(ctx context.Context, me *chat.User, convID string) (chat.Conversation, chat.CodeSession, *mcp.Error) {
	if !g.chat.CodeOn() {
		return chat.Conversation{}, chat.CodeSession{}, forbidden("Code sessions are turned off on this server.")
	}
	c, e := g.membership(ctx, me, convID)
	if e != nil {
		return c, chat.CodeSession{}, e
	}
	cs, ok := g.chat.CodeSessionOf(c.ID)
	if !ok {
		return c, cs, mcp.NewError(mcp.CodeNotFound, "This conversation has no code session.")
	}
	return c, cs, nil
}

func (g *Gateway) codeView(ctx context.Context, me *chat.User, cs chat.CodeSession) map[string]any {
	starter := cs.StartedBy
	if u, err := g.chat.Store().GetUser(ctx, cs.StartedBy); err == nil {
		starter = orStr(u.DisplayName, u.ID)
	}
	cfg := g.chat.CodeConfig()
	return map[string]any{
		"id": cs.ID, "status": cs.Status, "error": cs.Error, "image": cs.Image, "network": cs.Network, "source": cs.Source,
		"report": cs.Report, "created_at": cs.CreatedAt, "last_used": cs.LastUsed, "started_by": starter,
		"can_manage": me.IsAdmin || cs.StartedBy == me.ID, "command_seconds": cfg.CommandSec, "idle_minutes": cfg.IdleMinutes,
		"mode": codeModeOrAuto(cs.Mode), "allowed": cs.Allowed,
	}
}

// codePageLink: a fresh link to the live session page on the preview address.
func (g *Gateway) codePageLink(convID, msgMark, userID string) map[string]any {
	tok := g.previewToken(convID, msgMark, userID, time.Now().Add(previewLifetime))
	pv := map[string]any{"path": "/ui/preview/" + tok + "/_lounge/session", "separate": g.previewsSeparate()}
	switch {
	case g.preview.URL != "":
		pv["url"] = strings.TrimRight(g.preview.URL, "/") + "/p/" + tok + "/_lounge/session"
	case g.preview.Port != 0:
		pv["port"] = g.preview.Port
		pv["path"] = "/p/" + tok + "/_lounge/session"
	}
	return pv
}

// codeStatus: whether this conversation has a session (and may get one).
func (g *Gateway) codeStatus(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p codeParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if !g.chat.CodeOn() {
		return map[string]any{"enabled": false}, nil
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	member := c.IsMember(chat.KindUser, me.ID)
	cfg := g.chat.CodeConfig()
	mine := g.chat.CodeImagesFor(me.ID, me.IsAdmin)
	images := make([]map[string]string, 0, len(mine))
	for _, im := range mine { // not who else may use them
		images = append(images, map[string]string{"name": im.Name, "image": im.Image})
	}
	out := map[string]any{"enabled": true, "member": member, "can_start": member && len(mine) > 0 && g.chat.CanStartCode(me.ID, me.IsAdmin),
		"image": chat.DefaultCodeImage(cfg, mine), "images": images, "network": cfg.Network, "files": g.chat.FilesOn()}
	cs, ok := g.chat.CodeSessionOf(c.ID)
	if !ok || !member {
		return out, nil
	}
	out["session"] = g.codeView(ctx, me, cs)
	out["page"] = g.codePageLink(c.ID, "code", me.ID)
	evs, last := g.chat.CodeEvents(cs, 0, 300)
	out["events"], out["last"] = evs, last
	out["diff"] = g.chat.CodeDiff(cs)
	out["approvals"] = g.chat.CodeApprovals(c.ID)
	return out, nil
}

// codeEvents: what happened after event n.
func (g *Gateway) codeEvents(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		After          int    `json:"after"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	_, cs, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	evs, last := g.chat.CodeEvents(cs, p.After, 300)
	return map[string]any{"session": g.codeView(ctx, me, cs), "events": evs, "last": last, "diff": g.chat.CodeDiff(cs)}, nil
}

func (g *Gateway) startCode(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string          `json:"conversation_id"`
		Source         chat.CodeSource `json:"source"`
		Token          string          `json:"token"`
		Image          string          `json:"image"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if !g.chat.CodeOn() {
		return nil, forbidden("Code sessions are turned off on this server.")
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !g.chat.CanStartCode(me.ID, me.IsAdmin) {
		return nil, forbidden("An admin decides who can start code sessions, and you aren't one of them (yet).")
	}
	if c.ArchivedAt != nil {
		return nil, forbidden("This conversation is archived.")
	}
	if p.Source.Kind == "project" {
		if _, _, e := g.projectAt(ctx, me, c.ID, p.Source.MessageID); e != nil {
			return nil, e
		}
	}
	if len(p.Token) > 500 {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "That access token is too long.")
	}
	cs, err := g.chat.StartCode(ctx, chat.StartCodeParams{UserID: me.ID, UserName: me.Label(), Admin: me.IsAdmin,
		ConversationID: c.ID, Source: p.Source, Token: p.Token, Image: p.Image})
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s started code session %s in %s (%s, %s)", me.ID, cs.ID, c.ID, cs.Source.Kind, cs.Image)
	return map[string]any{"session": g.codeView(ctx, me, cs)}, nil
}

func (g *Gateway) codeRun(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Command        string `json:"command"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if g.codeRuns.blocked(me.ID) {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "That's a lot of commands in a short time; wait a minute.")
	}
	g.codeRuns.fail(me.ID) // counts commands, not failures
	ev, err := g.chat.CodeRun(ctx, c.ID, me.Label(), false, p.Command, 0)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"event": ev}, nil
}

func (g *Gateway) codeRead(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Path           string `json:"path"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	data, full, err := g.chat.CodeReadFile(ctx, c.ID, p.Path)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	if isBinary(data) {
		return map[string]any{"path": full, "binary": true, "size": len(data)}, nil
	}
	return map[string]any{"path": full, "text": string(data), "size": len(data)}, nil
}

func isBinary(b []byte) bool {
	for _, c := range b[:min(len(b), 8000)] {
		if c == 0 {
			return true
		}
	}
	return false
}

func (g *Gateway) codeList(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Path           string `json:"path"`
		Depth          int    `json:"depth"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if p.Depth == 0 {
		p.Depth = 6
	}
	list, more, err := g.chat.CodeList(ctx, c.ID, p.Path, p.Depth)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"entries": list, "more": more}, nil
}

// codeManage: the session's starter or an admin.
func (g *Gateway) codeManage(ctx context.Context, me *chat.User, raw json.RawMessage) (chat.Conversation, chat.CodeSession, *mcp.Error) {
	var p codeParams
	if e := decode(raw, &p); e != nil {
		return chat.Conversation{}, chat.CodeSession{}, e
	}
	var c chat.Conversation
	var cs chat.CodeSession
	var e *mcp.Error
	if me.IsAdmin { // admins manage sessions from Admin → Code sessions, member or not
		var ok bool
		if cs, ok = g.chat.CodeSessionOf(p.ConversationID); !ok {
			return c, cs, mcp.NewError(mcp.CodeNotFound, "That conversation has no code session.")
		}
		c.ID = p.ConversationID
	} else if c, cs, e = g.codeConv(ctx, me, p.ConversationID); e != nil {
		return c, cs, e
	}
	if !me.IsAdmin && cs.StartedBy != me.ID {
		return c, cs, forbidden("Only whoever started this session (or an admin) can stop, delete or change it.")
	}
	return c, cs, nil
}

func (g *Gateway) codeStop(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	c, _, e := g.codeManage(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	if err := g.chat.StopCode(ctx, c.ID, me.Label()); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"stopped": true}, nil
}

func (g *Gateway) codeResume(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p codeParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if err := g.chat.ResumeCode(ctx, c.ID); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"running": true}, nil
}

func (g *Gateway) codeDelete(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	c, cs, e := g.codeManage(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	if err := g.chat.DeleteCode(ctx, c.ID); err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s deleted code session %s (%s)", me.ID, cs.ID, c.ID)
	return map[string]any{"deleted": true}, nil
}

// codeChangeImage makes the session's container again on another image,
// keeping /workspace. Whoever started the session, or an admin.
func (g *Gateway) codeChangeImage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Image          string `json:"image"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, cs, e := g.codeManage(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	if c.ArchivedAt != nil {
		return nil, forbidden("This conversation is archived.")
	}
	cs, err := g.chat.ChangeCodeImage(ctx, c.ID, me.ID, me.Label(), me.IsAdmin, p.Image)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s is changing the image of code session %s (%s) to %s", me.ID, cs.ID, c.ID, p.Image)
	return map[string]any{"session": g.codeView(ctx, me, cs)}, nil
}

// handleCodeDownload streams the workspace: GET /ui/code/{conv}/workspace.tar.
func (g *Gateway) handleCodeDownload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	c, cs, e := g.codeConv(r.Context(), me, r.PathValue("conv"))
	if e != nil {
		http.Error(w, e.Message, http.StatusNotFound)
		return
	}
	rc, err := g.chat.CodeArchive(r.Context(), c.ID)
	if err != nil {
		http.Error(w, "Couldn't read the workspace.", http.StatusBadGateway)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="workspace-%s.tar"`, cs.ID))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, rc)
}

// ---------------------------------------------------------------- the live session page

// The page lives on the preview address, like every artifact. Its link
// names the conversation and a mark instead of a message: "code" for the
// Lounge's own panel, or "code:<publication>" for a published link, which
// stops working when the publication is taken down.

func codeMark(msgID string) (pubID string, ok bool) {
	if msgID == "code" {
		return "", true
	}
	if id, found := strings.CutPrefix(msgID, "code:"); found && id != "" {
		return id, true
	}
	return "", false
}

// serveCodePage handles _lounge/session (the page) and
// _lounge/session.json (its updates) for a session link.
func (g *Gateway) serveCodePage(w http.ResponseWriter, r *http.Request, convID, msgID, userID, file, prefix string) {
	notFound := func(msg string) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, msg)
	}
	ctx := r.Context()
	pubID, _ := codeMark(msgID)
	if pubID != "" {
		pub, ok := g.chat.Publication(pubID)
		if !ok || pub.ConversationID != convID || pub.Kind != chat.PublishCode ||
			pub.Visibility == chat.VisibilityPublic && !g.chat.FeatureOn(chat.FeaturePublicLinks) {
			notFound("This page was taken down.")
			return
		}
	}
	u, err := g.chat.Store().GetUser(ctx, userID)
	if err != nil {
		notFound("This page isn't available.")
		return
	}
	if _, e := g.membership(ctx, g.decorate(&u), convID); e != nil || !g.chat.CodeOn() {
		notFound("This page isn't available.")
		return
	}
	cs, ok := g.chat.CodeSessionOf(convID)
	if !ok {
		notFound("This code session was deleted.")
		return
	}
	switch file {
	case "_lounge/session.json":
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		evs, last := g.chat.CodeEvents(cs, after, 500)
		out := map[string]any{"session": g.pageView(ctx, cs), "events": evs, "last": last, "diff": g.chat.CodeDiff(cs)}
		// Hand the page a fresh link before this one runs out (access is
		// checked again each time).
		tok := r.PathValue("token")
		if _, _, _, exp, ok := g.readPreviewTokenExp(tok); ok && time.Until(exp) < previewLifetime/2 {
			next := g.previewToken(convID, msgID, userID, time.Now().Add(previewLifetime))
			out["next"] = strings.Replace(prefix, tok, next, 1)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	case "_lounge/session", "":
		evs, last := g.chat.CodeEvents(cs, 0, 500)
		blob, _ := json.Marshal(map[string]any{"session": g.pageView(ctx, cs), "events": evs, "last": last, "diff": g.chat.CodeDiff(cs)})
		lib := artifactLibPath(prefix)
		script := func(name string) string {
			return fmt.Sprintf(`<script src="%s%s"></script>`, html.EscapeString(lib), name)
		}
		title := orStr(cs.Report.Title, "Code session")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>%s</style></head>
<body><div id="app"></div><script type="application/json" id="lounge-session">%s</script>%s%s<script>window.LOUNGE_LIB=%q</script>%s</body></html>`,
			html.EscapeString(title), markdownCSS+sessionCSS, blob, script("marked.min.js"), script("hljs.min.js"), lib, script("session.js"))
	default:
		notFound("Not found.")
	}
}

// pageView: what the page shows about the session (no ids that matter).
func (g *Gateway) pageView(ctx context.Context, cs chat.CodeSession) map[string]any {
	starter := ""
	if u, err := g.chat.Store().GetUser(ctx, cs.StartedBy); err == nil {
		starter = orStr(u.DisplayName, u.ID)
	}
	src := cs.Source
	src.MessageID = ""
	return map[string]any{"status": cs.Status, "error": cs.Error, "image": cs.Image, "source": src, "report": cs.Report,
		"created_at": cs.CreatedAt, "last_used": cs.LastUsed, "started_by": starter, "network": cs.Network}
}

// readPreviewTokenExp is readPreviewToken that also returns the expiry.
func (g *Gateway) readPreviewTokenExp(tok string) (convID, msgID, userID string, exp time.Time, ok bool) {
	convID, msgID, userID, ok = g.readPreviewToken(tok)
	if !ok {
		return
	}
	payloadB64, _, _ := strings.Cut(tok, ".")
	payload, _ := base64.RawURLEncoding.DecodeString(payloadB64)
	parts := strings.Split(string(payload), "|")
	if n, err := strconv.ParseInt(parts[len(parts)-1], 36, 64); err == nil {
		exp = time.Unix(n, 0)
	}
	return
}

// publishCodePage publishes the live session page.
func (g *Gateway) publishCodePage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Visibility     string `json:"visibility"`
		Title          string `json:"title"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	pub, err := g.chat.PublishCodePage(ctx, me.ID, c.ID, p.Visibility, p.Title)
	if e := g.publishErr(err); e != nil {
		return nil, e
	}
	g.log.Printf("web: %s published the code session page of %s as %s (%s)", me.ID, c.ID, pub.ID, pub.Visibility)
	return g.pubView(ctx, me, pub), nil
}

// ---------------------------------------------------------------- admin

func (g *Gateway) adminCodeConfig(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	groups, _ := g.chat.Groups(ctx)
	return map[string]any{"config": g.chat.CodeConfig(), "enabled": g.chat.FeatureOn(chat.FeatureCode), "media": g.chat.FilesOn() || g.chat.CodeOn(), "groups": groups}, nil
}

func (g *Gateway) adminSaveCodeConfig(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Config  chat.CodeConfig `json:"config"`
		Enabled *bool           `json:"enabled"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	cfg, err := g.chat.SaveCodeConfig(ctx, p.Config)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	if p.Enabled != nil {
		if _, err := g.chat.SetFeatures(ctx, map[string]bool{chat.FeatureCode: *p.Enabled}); err != nil {
			return nil, inputOrInternal(err)
		}
	}
	g.log.Printf("web: %s saved the code session settings (docker %s, image %s of %d, network %s, who %s)", me.ID, cfg.Endpoint, cfg.Image, len(cfg.Images), cfg.Network, cfg.Who)
	return map[string]any{"config": cfg, "enabled": g.chat.FeatureOn(chat.FeatureCode)}, nil
}

func (g *Gateway) adminCheckDocker(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Config chat.CodeConfig `json:"config"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	out, err := g.chat.CheckDocker(ctx, p.Config)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return out, nil
}

func (g *Gateway) adminPullCodeImage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Image string `json:"image"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.PullCodeImage(ctx, p.Image); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true}, nil
}

func (g *Gateway) adminCodeSessions(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	out := []map[string]any{}
	for _, cs := range g.chat.CodeSessions() {
		v := g.codeView(ctx, me, cs)
		v["conversation_id"] = cs.ConversationID
		if c, err := g.chat.Store().GetConversation(ctx, cs.ConversationID); err == nil {
			v["conversation"] = orStr(c.Title, "a direct conversation")
		}
		out = append(out, v)
	}
	return map[string]any{"sessions": out}, nil
}

// sessionCSS styles the live session page (on top of markdownCSS).
const sessionCSS = `
#app{max-width:60rem;margin:0 auto;padding:28px 22px 80px}
.s-head h1{font-size:1.7rem;margin:0}
.s-title{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.s-pill{font-size:.75rem;font-weight:700;padding:3px 10px;border-radius:99px;background:var(--code);border:1px solid var(--line)}
.s-running{background:#e3f5ea;color:#1d6b3d;border-color:#b9e2c8}.s-starting{background:#fff4dc;color:#7a5200;border-color:#f0d9a6}
.s-failed{background:#fde7e4;color:#9d2a1c;border-color:#f3bfb7}
@media (prefers-color-scheme:dark){.s-running{background:#173a26;color:#9fe0b7;border-color:#235a3b}.s-starting{background:#3a2e12;color:#f3d38a;border-color:#5a4718}.s-failed{background:#3d1a16;color:#f2a99f;border-color:#5f2820}}
.s-live{font-size:.8rem;color:var(--muted)}.s-live.on{color:#2a8a4f}.s-live.off{color:#b3261e}
.s-meta{color:var(--muted);font-size:.9rem;margin:.4em 0}.s-error{color:#b3261e}
.s-report{padding:2px 0 8px;border-bottom:1px solid var(--line);margin-bottom:18px}
.s-report .doc,.s-report>div{max-width:none}
.s-by,.s-empty{color:var(--muted);font-size:.85rem}
.s-changes h2,.s-activity h2{font-size:1.15rem;border:0;margin:1.2em 0 .4em}
.s-gitstatus{font-size:.82rem;padding:10px 14px;white-space:pre}
.s-diff{font-size:.8rem;line-height:1.45;max-height:70vh}
.s-diff .add{color:#1d7a3e;background:rgba(46,160,67,.12);display:block}.s-diff .del{color:#a3261b;background:rgba(248,81,73,.12);display:block}
.s-diff .hunk{color:#2e5c8a;display:block}.s-diff .file{font-weight:700;display:block}
@media (prefers-color-scheme:dark){.s-diff .add{color:#8fd19e}.s-diff .del{color:#f2a99f}.s-diff .hunk{color:#8ab4e8}}
summary{cursor:pointer;color:var(--muted);font-size:.85rem;margin:4px 0}
.s-timeline{list-style:none;margin:0;padding:0;display:grid;gap:10px}
.s-ev{border:1px solid var(--line);border-radius:10px;padding:8px 12px;min-width:0}
.s-line{display:flex;align-items:center;gap:8px;flex-wrap:wrap;font-size:.85rem}
.s-when{color:var(--muted);font-variant-numeric:tabular-nums}.s-who{font-weight:600}.s-dur{color:var(--muted);margin-left:auto}
.s-badge{font-size:.75rem;font-weight:700;padding:1px 7px;border-radius:6px;background:var(--code)}
.s-ok{color:#1d7a3e}.s-bad{color:#a3261b}.s-edit{color:#2e5c8a}
.s-cmd code{display:block;white-space:pre-wrap;word-break:break-word;background:none;padding:4px 0 0;font-size:.88rem}
.s-out{font-size:.78rem;max-height:420px;margin:4px 0 0;white-space:pre-wrap;word-break:break-word;background:#11151c;color:#d7dde8}
@media (max-width:600px){#app{padding:18px 14px 60px}.s-dur{margin-left:0}}
`

// ---------------------------------------------------------------- modes, approvals, undo (chat/code_modes.go, code_changes.go)

func codeModeOrAuto(m string) string {
	if m == "" {
		return chat.CodeAuto
	}
	return m
}

// codeSetMode: whoever started the session, and admins.
func (g *Gateway) codeSetMode(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Mode           string `json:"mode"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeManage(ctx, me, raw)
	if e != nil {
		return nil, e
	}
	cs, err := g.chat.SetCodeMode(ctx, c.ID, p.Mode, me.Label())
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"mode": codeModeOrAuto(cs.Mode)}, nil
}

// codeDecide answers a bot's request. Anyone here may allow or deny it once;
// "for this session" is for whoever started it, and admins.
func (g *Gateway) codeDecide(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		ID             string `json:"id"`
		Allow          bool   `json:"allow"`
		Always         bool   `json:"always"`
		Note           string `json:"note"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, cs, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if p.Always && !(me.IsAdmin || cs.StartedBy == me.ID) {
		return nil, forbidden("Only whoever started the session (or an admin) can allow things for the whole session.")
	}
	if err := g.chat.DecideCode(ctx, c.ID, p.ID, me.Label(), p.Allow, p.Always && p.Allow, p.Note); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"ok": true}, nil
}

func (g *Gateway) codeCheckpoints(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p codeParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	_, cs, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	return map[string]any{"checkpoints": g.chat.CodeCheckpoints(cs)}, nil
}

func (g *Gateway) codeCheckpointDiff(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Checkpoint     string `json:"checkpoint"`
		Path           string `json:"path"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	_, cs, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	d, err := g.chat.CodeCheckpointDiff(cs, p.Checkpoint, p.Path)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"diff": d}, nil
}

func (g *Gateway) codeUndo(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Checkpoint     string `json:"checkpoint"`
		Path           string `json:"path"`
		Force          bool   `json:"force"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, _, e := g.codeConv(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	res, err := g.chat.UndoCode(ctx, c.ID, p.Checkpoint, p.Path, me.Label(), p.Force)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return res, nil
}
