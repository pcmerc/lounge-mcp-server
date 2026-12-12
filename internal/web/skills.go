package web

// Skills (chat/skills.go): everyone's own, the shared ones, approving a
// share (admins), importing and exporting SKILL.md zips, and which skills
// the bots in a conversation have (for the "/" list in the message box).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["skills"] = (*Gateway).skills
	methods["saveSkill"] = (*Gateway).saveSkill
	methods["deleteSkill"] = (*Gateway).deleteSkill
	methods["deleteSkills"] = (*Gateway).deleteSkills
	methods["shareSkills"] = (*Gateway).shareSkills
	methods["shareSkill"] = (*Gateway).shareSkill
	methods["reviewSkill"] = adminMethod((*Gateway).reviewSkill)
	methods["skillsHere"] = (*Gateway).skillsHere
	methods["botSkills"] = (*Gateway).botSkills
}

// skills: the ones I can see (shared, mine; admins all, to review them).
func (g *Gateway) skills(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	out := []chat.Skill{}
	pending := 0
	for _, sk := range g.chat.Skills() {
		if !chat.VisibleSkill(sk, me.ID, me.IsAdmin) {
			continue
		}
		if sk.Status == chat.SkillPending {
			pending++
		}
		out = append(out, listedSkill(sk))
	}
	return map[string]any{"skills": out, "pending": pending, "per_bot": g.chat.SkillLimits().PerBot}, nil
}

func (g *Gateway) saveSkill(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Skill chat.Skill `json:"skill"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	sk, err := g.chat.SaveSkill(ctx, me.ID, me.IsAdmin, p.Skill)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That skill is gone.")
	}
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return sk, nil
}

type skillID struct {
	ID string `json:"id"`
}

func (g *Gateway) deleteSkill(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p skillID
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := inputOrInternal(g.chat.DeleteSkill(ctx, p.ID, me.ID, me.IsAdmin)); e != nil {
		return nil, e
	}
	return map[string]any{"deleted": p.ID}, nil
}

func (g *Gateway) shareSkill(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID    string `json:"id"`
		Share bool   `json:"share"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	sk, err := g.chat.ShareSkill(ctx, p.ID, me.ID, me.IsAdmin, p.Share)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return sk, nil
}

func (g *Gateway) reviewSkill(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	sk, err := g.chat.ReviewSkill(ctx, p.ID, me.ID, p.Approve, p.Note)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	return sk, nil
}

// skillsHere: the skills the bots in a conversation have, for "/".
func (g *Gateway) skillsHere(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	type entry struct {
		Name        string   `json:"name"`
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Bots        []string `json:"bots"`
		Plugin      string   `json:"plugin,omitempty"` // installed from a repository
	}
	byName := map[string]*entry{}
	var order []string
	research, coders := []string{}, []string{}
	_, webOK := g.chat.WebSearchConfig(ctx)
	_, hasCode := g.chat.CodeSessionOf(c.ID)
	var here []chat.Bot
	for _, pt := range c.Participants {
		if pt.Kind != chat.KindBot {
			continue
		}
		if b, err := g.chat.Store().GetBot(ctx, pt.ID); err == nil {
			here = append(here, b)
		}
	}
	if chat.IsConsole(&c) {
		if b, err := g.chat.ConsoleBot(ctx, &c); err == nil {
			here = append(here, b)
		}
	}
	for _, b := range here {
		if webOK && b.WebSearch != "" && b.WebSearch != chat.WebOff {
			research = append(research, b.Name)
		}
		if hasCode && b.Code && g.chat.CodeOn() {
			coders = append(coders, b.Name)
		}
		for _, id := range b.Skills {
			sk, ok := g.chat.SkillByID(id)
			if !ok || !chat.SkillUsableBy(sk, b) {
				continue
			}
			if byName[sk.Name] == nil {
				byName[sk.Name] = &entry{Name: sk.Name, Title: sk.Title, Description: sk.Description}
				if sk.Source != nil {
					byName[sk.Name].Plugin = sk.Source.Plugin
				}
				order = append(order, sk.Name)
			}
			byName[sk.Name].Bots = append(byName[sk.Name].Bots, b.Name)
		}
	}
	out := []entry{}
	if len(research) > 0 {
		out = append(out, entry{Name: "research", Title: "Research", Description: "Several web searches and reading the best pages, with sources", Bots: research})
	}
	if len(coders) > 0 { // chat/code_modes.go: read-only replies
		out = append(out, entry{Name: "review", Title: "Code review", Description: "Review the changes (or files you name): findings by severity and test ideas; changes nothing", Bots: coders},
			entry{Name: "refactor", Title: "Plan a refactor", Description: "Find everything a change touches and plan it; Go ahead carries it out in one undoable step", Bots: coders})
	}
	for _, n := range order {
		out = append(out, *byName[n])
	}
	return map[string]any{"skills": out}, nil
}

// POST /ui/skill-import: a SKILL.md zip (the raw bytes) becomes my skill.
func (g *Gateway) handleSkillImport(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if g.chatUploads.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of uploads for one hour. Try again a bit later.")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20+1))
	if err != nil {
		fail(http.StatusRequestEntityTooLarge, "A skill's zip can be up to 5 MB.")
		return
	}
	g.chatUploads.fail(me.ID)
	sk, skipped, err := chat.ParseSkillZip(data)
	if err == nil {
		sk, err = g.chat.SaveSkill(r.Context(), me.ID, me.IsAdmin, sk)
	}
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
			return
		}
		g.log.Printf("web: importing a skill for %s: %v", me.ID, err)
		fail(http.StatusInternalServerError, "Couldn't save the skill.")
		return
	}
	if skipped == nil {
		skipped = []string{}
	}
	g.note(r, me.ID, "importSkill", sk.Name, true, "")
	writeJSON(w, http.StatusOK, map[string]any{"skill": sk, "skipped": skipped})
}

// GET /ui/skill-export/{id}: a skill as a SKILL.md zip.
func (g *Gateway) handleSkillExport(w http.ResponseWriter, r *http.Request, me *chat.User) {
	sk, ok := g.chat.SkillByID(r.PathValue("id"))
	if !ok || !chat.VisibleSkill(sk, me.ID, me.IsAdmin) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+sk.Name+`.zip"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(chat.SkillZip(sk))
}

// listedSkill: a skill for lists, its files' text left out (installed skills
// can bring megabytes); the page asks for the whole skill with "skill".
func listedSkill(sk chat.Skill) chat.Skill {
	files := make([]chat.SkillFile, len(sk.Files))
	for i, f := range sk.Files {
		files[i] = chat.SkillFile{Name: f.Name, Size: len(f.Text)}
	}
	sk.Files = files
	return sk
}

// deleteSkills deletes several (the skills screen's Delete selected).
func (g *Gateway) deleteSkills(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		IDs []string `json:"ids"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	res, err := g.chat.DeleteSkills(ctx, p.IDs, me.ID, me.IsAdmin)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	n := 0
	for _, r := range res {
		if r.Error == "" {
			n++
		}
	}
	g.log.Printf("web: %s deleted %d of %d skills", me.ID, n, len(res))
	return map[string]any{"results": res, "deleted": n}, nil
}

// botSkills: a bot's skills, for its profile, so people in a room can see
// what steers it, and which skills came from a repository (and whether its
// owner installed them privately).
func (g *Gateway) botSkills(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, err := g.chat.Store().GetBot(ctx, p.Bot)
	// The same bots as the directory shows them: theirs, shared with them, or met in their rooms.
	if err != nil || !(g.canManageBot(me, &b) || g.canUseBot(me, &b) || g.botsInMyConversations(ctx, me)[b.Name]) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That bot is gone.")
	}
	type entry struct {
		Name        string `json:"name"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Plugin      string `json:"plugin,omitempty"`
		Repo        string `json:"repo,omitempty"`
		Private     bool   `json:"private,omitempty"` // only its owner's bots use it (not reviewed by an admin)
	}
	out := []entry{}
	for _, id := range b.Skills {
		sk, ok := g.chat.SkillByID(id)
		if !ok || !chat.SkillUsableBy(sk, b) {
			continue
		}
		e := entry{Name: sk.Name, Title: sk.Title, Description: sk.Description, Private: sk.Status != chat.SkillShared}
		if sk.Source != nil {
			e.Plugin, e.Repo = sk.Source.Plugin, sk.Source.Repo
		}
		out = append(out, e)
	}
	return map[string]any{"skills": out}, nil
}

// shareSkills shares (or stops sharing) several (the skills screen).
func (g *Gateway) shareSkills(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		IDs   []string `json:"ids"`
		Share bool     `json:"share"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	res, err := g.chat.ShareSkills(ctx, p.IDs, me.ID, me.IsAdmin, p.Share)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s set sharing=%v on %d skills", me.ID, p.Share, len(res))
	return map[string]any{"results": res}, nil
}
