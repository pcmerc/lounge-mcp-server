package web

// A bot's library, looked at closely (chat/library.go): the report card, a
// page's picture beside its text, and reading a document again.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["libraryReport"] = (*Gateway).libraryReport
	methods["libraryPage"] = (*Gateway).libraryPage
	methods["rereadLibraryDoc"] = (*Gateway).rereadLibraryDoc
	setLimit("libraryPage", 3000, time.Hour)
	setLimit("rereadLibraryDoc", 120, time.Hour) // each may go to a document reader
}

// libraryBot: a bot whose library this person may look at and change.
func (g *Gateway) libraryBot(ctx context.Context, me *chat.User, name string) (chat.Bot, *mcp.Error) {
	b, err := g.chat.Store().GetBot(ctx, name)
	if err != nil {
		return chat.Bot{}, mcp.NewError(mcp.CodeNotFound, "That bot doesn't exist.")
	}
	if !g.canManageBot(me, &b) {
		return chat.Bot{}, forbidden("Only this bot's creator or an admin can see its library.")
	}
	return b, nil
}

func (g *Gateway) libraryReport(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, e := g.libraryBot(ctx, me, p.Bot)
	if e != nil {
		return nil, e
	}
	return map[string]any{"library": nonNilDocs(g.chat.LibraryReport(b.Name)), "readers": g.chat.DocReadersOn()}, nil
}

func (g *Gateway) libraryPage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot  string `json:"bot"`
		ID   string `json:"id"`
		Page int    `json:"page"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, e := g.libraryBot(ctx, me, p.Bot)
	if e != nil {
		return nil, e
	}
	text, pages, pic, err := g.chat.LibraryPage(b.Name, p.ID, p.Page)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That document isn't in the library.")
	} else if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"text": text, "page": p.Page, "pages": pages, "picture": pic}, nil
}

func (g *Gateway) rereadLibraryDoc(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
		ID  string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, e := g.libraryBot(ctx, me, p.Bot)
	if e != nil {
		return nil, e
	}
	d, err := g.chat.RereadLibraryDocument(ctx, b.Name, p.ID)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That document isn't in the library.")
	} else if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"document": d, "library": nonNilDocs(g.chat.LibraryReport(b.Name))}, nil
}

// GET /ui/library/{bot}/{id}/page/{n}: a picture of one page, for the people
// who can change the bot.
func (g *Gateway) handleLibraryPage(w http.ResponseWriter, r *http.Request, me *chat.User) {
	b, err := g.chat.Store().GetBot(r.Context(), r.PathValue("bot"))
	if err != nil || !g.canManageBot(me, &b) {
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
	g.pagePictures.fail(me.ID) // counts pages, not failures
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	pic, typ, err := g.chat.LibraryPagePicture(ctx, b.Name, r.PathValue("id"), n)
	if err != nil {
		if !errors.Is(err, chat.ErrNotFound) {
			g.log.Printf("web: page %d of a library document of %s: %v", n, b.Name, err)
		}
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
