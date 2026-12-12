package web

// The document lab (chat/doclab.go): someone's test files and comparisons of
// ways of reading a document. Everything is the person's own; comparing a
// library document needs the right to change that bot, checked again each
// time it's looked at or used.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/docs"
	"mcpserver/internal/mcp"
	"mcpserver/internal/media"
)

func init() {
	for name, fn := range map[string]method{
		"labOverview":       (*Gateway).labOverview,
		"deleteLabDoc":      (*Gateway).deleteLabDoc,
		"startComparison":   (*Gateway).startComparison,
		"getComparison":     (*Gateway).getComparison,
		"deleteComparison":  (*Gateway).deleteComparison,
		"labPage":           (*Gateway).labPage,
		"draftLabQuestions": (*Gateway).draftLabQuestions,
		"saveLabQuestions":  (*Gateway).saveLabQuestions,
		"askLabQuestions":   (*Gateway).askLabQuestions,
		"useLabMethod":      (*Gateway).useLabMethod,
	} {
		methods[name] = fn
	}
	setLimit("startComparison", 30, time.Hour)
	setLimit("draftLabQuestions", 60, time.Hour)
	setLimit("askLabQuestions", 30, time.Hour)
	setLimit("labPage", 3000, time.Hour)
}

func (g *Gateway) labOn() *mcp.Error {
	if !g.chat.FeatureOn(chat.FeatureDocLab) || !g.chat.DocumentsOn() {
		return mcp.NewError(mcp.CodeNotFound, "The document lab is off on this server.")
	}
	return nil
}

// labComparison: one of my comparisons, if I may still read its source.
func (g *Gateway) labComparison(ctx context.Context, me *chat.User, id string) (chat.Comparison, *mcp.Error) {
	if e := g.labOn(); e != nil {
		return chat.Comparison{}, e
	}
	c, err := g.chat.GetComparison(me.ID, id)
	if err != nil {
		return chat.Comparison{}, mcp.NewError(mcp.CodeNotFound, "That comparison isn't there.")
	}
	if c.Source.Bot != "" {
		if _, e := g.libraryBot(ctx, me, c.Source.Bot); e != nil {
			return chat.Comparison{}, e
		}
	}
	return c, nil
}

func (g *Gateway) labOverview(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if e := g.labOn(); e != nil {
		return nil, e
	}
	d := g.chat.LabDocs(me.ID)
	if d == nil {
		d = []chat.LabDoc{}
	}
	c := g.chat.Comparisons(me.ID)
	if c == nil {
		c = []chat.Comparison{}
	}
	return map[string]any{"docs": d, "comparisons": c, "readers": g.chat.DocReadersOn()}, nil
}

func (g *Gateway) deleteLabDoc(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.DeleteLabDoc(ctx, me.ID, p.ID); errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That test file isn't there.")
	} else if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.labOverview(ctx, me, nil)
}

func (g *Gateway) startComparison(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.LabSource
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := g.labOn(); e != nil {
		return nil, e
	}
	if p.Bot != "" {
		if _, e := g.libraryBot(ctx, me, p.Bot); e != nil {
			return nil, e
		}
	}
	c, err := g.chat.StartComparison(ctx, me.ID, p)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"comparison": c}, nil
}

func (g *Gateway) getComparison(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.labComparison(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	return map[string]any{"comparison": c}, nil
}

func (g *Gateway) deleteComparison(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.DeleteComparison(ctx, me.ID, p.ID); errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That comparison isn't there.")
	} else if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"ok": true}, nil
}

func (g *Gateway) labPage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID   string `json:"id"`
		Page int    `json:"page"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.labComparison(ctx, me, p.ID); e != nil {
		return nil, e
	}
	texts, pages, err := g.chat.LabPage(me.ID, p.ID, p.Page)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"texts": texts, "page": p.Page, "pages": pages}, nil
}

func (g *Gateway) draftLabQuestions(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID  string `json:"id"`
		Bot string `json:"bot"`
		N   int    `json:"n"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.labComparison(ctx, me, p.ID); e != nil {
		return nil, e
	}
	c, err := g.chat.DraftLabQuestions(ctx, *me, p.ID, p.Bot, p.N)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"comparison": c}, nil
}

func (g *Gateway) saveLabQuestions(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID        string             `json:"id"`
		Questions []chat.LabQuestion `json:"questions"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.labComparison(ctx, me, p.ID); e != nil {
		return nil, e
	}
	c, err := g.chat.SaveLabQuestions(ctx, me.ID, p.ID, p.Questions)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"comparison": c}, nil
}

func (g *Gateway) askLabQuestions(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
		chat.LabGrading
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.labComparison(ctx, me, p.ID); e != nil {
		return nil, e
	}
	c, err := g.chat.AskLabQuestions(ctx, *me, p.ID, p.LabGrading)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"comparison": c}, nil
}

func (g *Gateway) useLabMethod(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID     string `json:"id"`
		Method string `json:"method"`
		Bot    string `json:"bot"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.labComparison(ctx, me, p.ID)
	if e != nil {
		return nil, e
	}
	bot := c.Source.Bot
	if bot == "" {
		b, e := g.libraryBot(ctx, me, p.Bot)
		if e != nil {
			return nil, e
		}
		bot = b.Name
	}
	d, err := g.chat.UseLabMethod(ctx, me.ID, p.ID, p.Method, bot)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"document": d, "bot": bot}, nil
}

// POST /ui/lab/upload: files. Test files for the lab (only kept, not read).
func (g *Gateway) handleLabUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if e := g.labOn(); e != nil {
		fail(http.StatusNotFound, e.Message)
		return
	}
	if g.chatUploads.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of files for one hour. Try again a bit later.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFilesPerMessage*media.MaxUpload+1<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		fail(http.StatusBadRequest, "The upload didn't arrive in one piece (files can be up to 20 MB).")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	files := r.MultipartForm.File["files"]
	if len(files) == 0 || len(files) > maxFilesPerMessage {
		fail(http.StatusBadRequest, "Choose 1 to 10 files.")
		return
	}
	var total int64
	for _, fh := range files {
		total += fh.Size
	}
	record, err := g.chargeUpload(r.Context(), me, total)
	if err != nil {
		fail(http.StatusTooManyRequests, capitalize(err.Error())+".")
		return
	}
	var added []chat.LabDoc
	var problems []string
	for _, fh := range files {
		name := cleanFileName(fh.Filename)
		f, err := fh.Open()
		if err != nil {
			problems = append(problems, name+": couldn't read it")
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, media.MaxUpload+1))
		f.Close()
		if err != nil || len(data) > media.MaxUpload {
			problems = append(problems, name+": too big (up to 20 MB)")
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		if !docs.Looks(name, data[:min(len(data), 16)]) && docs.ReaderKinds[ext] == "" {
			problems = append(problems, name+": not a document")
			continue
		}
		d, err := g.chat.AddLabDoc(r.Context(), me.ID, name, data)
		if err != nil {
			var ie *chat.InputError
			if errors.As(err, &ie) {
				problems = append(problems, ie.Msg)
			} else {
				g.log.Printf("web: lab upload: %v", err)
				problems = append(problems, name+": couldn't save it")
			}
			continue
		}
		g.chatUploads.fail(me.ID)
		added = append(added, d)
	}
	if len(added) > 0 {
		record()
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "problems": problems, "docs": g.chat.LabDocs(me.ID)})
}

// GET /ui/lab/{id}/page/{n}: a picture of a page of a comparison's document.
func (g *Gateway) handleLabPage(w http.ResponseWriter, r *http.Request, me *chat.User) {
	if _, e := g.labComparison(r.Context(), me, r.PathValue("id")); e != nil {
		http.NotFound(w, r)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 || n > 100000 {
		http.NotFound(w, r)
		return
	}
	if g.pagePictures.blocked(me.ID) {
		http.Error(w, "Too many pages for one hour; try again later.", http.StatusTooManyRequests)
		return
	}
	g.pagePictures.fail(me.ID)
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	pic, typ, err := g.chat.LabPagePicture(ctx, me.ID, r.PathValue("id"), n)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("Content-Disposition", "inline")
	_, _ = w.Write(pic)
}
