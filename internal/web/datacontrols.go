package web

// Admin → People & access → Data controls (chat/datacontrols.go):
// retention, legal holds and their exports. Every change asks for the
// password again and goes in the activity log.

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["adminDataControls"] = adminMethod((*Gateway).adminDataControls)
	methods["adminSaveRetention"] = adminMethod((*Gateway).adminSaveRetention)
	methods["adminPlaceHold"] = adminMethod((*Gateway).adminPlaceHold)
	methods["adminReleaseHold"] = adminMethod((*Gateway).adminReleaseHold)
	methods["adminHoldExportLink"] = adminMethod((*Gateway).adminHoldExportLink)
	methods["adminFindConversations"] = adminMethod((*Gateway).adminFindConversations)
	for _, m := range []string{"adminSaveRetention", "adminPlaceHold", "adminReleaseHold", "adminHoldExportLink"} {
		sensitiveMethods[m] = true
	}
	setLimit("adminFindConversations", 120, 10*time.Minute)
}

func (g *Gateway) adminDataControls(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	holds := g.chat.Holds()
	if holds == nil {
		holds = []chat.Hold{}
	}
	return map[string]any{"retention": g.chat.GetRetention(), "message_choices": chat.RetentionChoices, "activity_choices": chat.ActivityChoices,
		"holds": holds, "archived": g.chat.HoldArchiveCount(), "activity_log": g.activity != nil}, nil
}

func (g *Gateway) adminSaveRetention(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.Retention
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SaveRetention(ctx, p); err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s set retention: messages %d days, activity log %d days, memory %d days", me.ID, p.MessageDays, p.ActivityDays, p.MemoryDays)
	return g.adminDataControls(ctx, me, nil)
}

func (g *Gateway) adminPlaceHold(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.Hold
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	h, err := g.chat.PlaceHold(ctx, p, me.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s placed a legal hold (%s) on %s %s", me.ID, h.Name, h.Kind, h.Target)
	return g.adminDataControls(ctx, me, nil)
}

func (g *Gateway) adminReleaseHold(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	h, err := g.chat.ReleaseHold(ctx, p.ID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That hold doesn't exist.")
	}
	g.log.Printf("web: %s released the legal hold %s (%s) on %s %s", me.ID, h.ID, h.Name, h.Kind, h.Target)
	return g.adminDataControls(ctx, me, nil)
}

// adminFindConversations: for choosing what to hold. Titles and who's in
// them, never messages.
func (g *Gateway) adminFindConversations(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Query string `json:"query"`
	}
	_ = decode(raw, &p)
	q := strings.ToLower(strings.TrimSpace(p.Query))
	type row struct {
		ID      string   `json:"id"`
		Title   string   `json:"title"`
		Kind    string   `json:"kind"`
		People  []string `json:"people"`
		Updated string   `json:"updated"`
	}
	out := []row{}
	before := time.Time{}
	for round := 0; round < 50 && len(out) < 50; round++ {
		page, err := g.chat.Store().ListConversations(ctx, chat.ConversationFilter{Before: before, Limit: 200})
		if err != nil {
			return nil, inputOrInternal(err)
		}
		for _, c := range page {
			var people []string
			for _, pp := range c.Participants {
				people = append(people, pp.Label())
			}
			hay := strings.ToLower(c.Title + " " + strings.Join(people, " ") + " " + c.ID)
			if q == "" || strings.Contains(hay, q) {
				out = append(out, row{ID: c.ID, Title: c.Title, Kind: c.Kind, People: people, Updated: c.UpdatedAt.Format(time.RFC3339)})
				if len(out) >= 50 {
					break
				}
			}
		}
		if len(page) < 200 {
			break
		}
		before = page[len(page)-1].UpdatedAt
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	return map[string]any{"conversations": out}, nil
}

// Hold exports: a signed link, for this admin, for five minutes (like
// "download my data": export.go).
func (g *Gateway) adminHoldExportLink(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	found := false
	for _, h := range g.chat.Holds() {
		found = found || h.ID == p.ID
	}
	if !found {
		return nil, mcp.NewError(mcp.CodeNotFound, "That hold doesn't exist.")
	}
	payload := p.ID + "|" + me.ID + "|" + strconv.FormatInt(time.Now().Add(exportLinkLifetime).Unix(), 36)
	sig := g.sess.sign([]byte("lounge-hold-export:" + payload))[:18]
	return map[string]any{"url": "/ui/holds/export/" + base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig)}, nil
}

func (g *Gateway) handleHoldExport(w http.ResponseWriter, r *http.Request, me *chat.User) {
	w.Header().Set("Cache-Control", "no-store")
	p64, s64, _ := strings.Cut(r.PathValue("token"), ".")
	payload, err1 := base64.RawURLEncoding.DecodeString(p64)
	sig, err2 := base64.RawURLEncoding.DecodeString(s64)
	if err1 != nil || err2 != nil || !hmac.Equal(sig, g.sess.sign([]byte("lounge-hold-export:" + string(payload)))[:18]) {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(string(payload), "|")
	if len(parts) != 3 || !me.IsAdmin || parts[1] != me.ID {
		http.NotFound(w, r)
		return
	}
	if exp, err := strconv.ParseInt(parts[2], 36, 64); err != nil || time.Now().Unix() > exp {
		http.Error(w, "This download link has run out; ask for another.", http.StatusGone)
		return
	}
	if _, busy := exporting.LoadOrStore("hold:"+parts[0], true); busy {
		http.Error(w, "An export of this hold is already running.", http.StatusTooManyRequests)
		return
	}
	defer exporting.Delete("hold:" + parts[0])
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="lounge-hold-`+safeAttachmentPart(parts[0])+`-`+time.Now().Format("2006-01-02")+`.zip"`)
	g.note(r, me.ID, "exportHold", parts[0], true, "")
	if err := g.chat.ExportHold(r.Context(), parts[0], w); err != nil {
		g.log.Printf("web: hold export %s: %v", parts[0], err)
	}
}
