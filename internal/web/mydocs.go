package web

// My documents, shared collections, the kinds of document allowed, and
// "OK for cloud models" marks (chat/ingest.go, chat/collections.go).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/docs"
	"mcpserver/internal/mcp"
	"mcpserver/internal/media"
)

func init() {
	methods["adminIngestTypes"] = adminMethod((*Gateway).adminIngestTypes)
	methods["adminSaveIngestTypes"] = adminMethod((*Gateway).adminSaveIngestTypes)
	methods["setConvDocCloud"] = (*Gateway).setConvDocCloud
	methods["setConvImageCloud"] = (*Gateway).setConvImageCloud
	methods["convDocs"] = (*Gateway).convDocs
	methods["myDocs"] = (*Gateway).myDocs
	methods["deleteMyDoc"] = (*Gateway).deleteMyDoc
	methods["setMyDocCloud"] = (*Gateway).setMyDocCloud
	methods["collections"] = (*Gateway).collections
	methods["collectionDocs"] = (*Gateway).collectionDocs
	methods["deleteCollectionDoc"] = (*Gateway).deleteCollectionDoc
	methods["setCollectionDocCloud"] = (*Gateway).setCollectionDocCloud
	methods["adminCollections"] = adminMethod((*Gateway).adminCollections)
	methods["adminSaveCollection"] = adminMethod((*Gateway).adminSaveCollection)
	methods["adminDeleteCollection"] = adminMethod((*Gateway).adminDeleteCollection)
	sensitiveMethods["adminSaveCollection"] = true // who may read an organization's documents
	sensitiveMethods["adminDeleteCollection"] = true
	setLimit("setConvDocCloud", 600, time.Hour)
	setLimit("setConvImageCloud", 600, time.Hour)
	setLimit("setMyDocCloud", 600, time.Hour)
	setLimit("setCollectionDocCloud", 600, time.Hour)
}

// ---------------------------------------------------------------- kinds

func (g *Gateway) adminIngestTypes(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"types": g.chat.IngestTypes(), "readers": g.chat.DocReadersOn()}, nil
}

func (g *Gateway) adminSaveIngestTypes(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Types []chat.IngestType `json:"types"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SaveIngestTypes(ctx, p.Types); err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s saved the kinds of document allowed", me.ID)
	return map[string]any{"types": g.chat.IngestTypes()}, nil
}

// ---------------------------------------------------------------- cloud marks

func (g *Gateway) setConvDocCloud(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Doc            string `json:"doc"`
		On             bool   `json:"on"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.readable(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	if err := g.chat.SetConvDocCloud(ctx, me, p.ConversationID, p.Doc, p.On); err != nil {
		if errors.Is(err, chat.ErrNotFound) {
			return nil, mcp.NewError(mcp.CodeNotFound, "That document isn't in this conversation.")
		}
		return nil, inputOrInternal(err)
	}
	return map[string]any{"cloud": g.chat.ConvDocCloud(p.ConversationID)}, nil
}

// convDocs: which of a conversation's documents are OK for cloud models.
func (g *Gateway) convDocs(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.readable(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	return map[string]any{"cloud": g.chat.ConvDocCloud(p.ConversationID), "images": g.chat.ConvImageCloud(p.ConversationID), "marks": g.chat.FeatureOn(chat.FeatureDocCloud)}, nil
}

// setConvImageCloud: the person who shared pictures (or an admin) marks
// them OK, or not, for cloud models.
func (g *Gateway) setConvImageCloud(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string   `json:"conversation_id"`
		Images         []string `json:"images"`
		On             bool     `json:"on"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.readable(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	if len(p.Images) == 0 || len(p.Images) > 10 {
		return nil, badParams("Choose 1 to 10 pictures.")
	}
	for _, id := range p.Images {
		if err := g.chat.SetConvImageCloud(ctx, me, p.ConversationID, id, p.On); err != nil {
			return nil, notFoundOr(err, "That picture isn't in this conversation.")
		}
	}
	return map[string]any{"images": g.chat.ConvImageCloud(p.ConversationID)}, nil
}

// ---------------------------------------------------------------- my documents

func (g *Gateway) myDocs(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"docs": g.chat.MyDocs(me.ID), "marks": g.chat.FeatureOn(chat.FeatureDocCloud), "types": g.chat.IngestTypes(), "readers": g.chat.DocReadersOn()}, nil
}

type docParams struct {
	Collection string `json:"collection"`
	Doc        string `json:"doc"`
	On         bool   `json:"on"`
}

func notFoundOr(err error, what string) *mcp.Error {
	if errors.Is(err, chat.ErrNotFound) {
		return mcp.NewError(mcp.CodeNotFound, "%s", what)
	}
	return inputOrInternal(err)
}

func (g *Gateway) deleteMyDoc(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p docParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.DeleteMyDoc(ctx, me.ID, p.Doc); err != nil {
		return nil, notFoundOr(err, "That document isn't there.")
	}
	return map[string]any{"docs": g.chat.MyDocs(me.ID)}, nil
}

func (g *Gateway) setMyDocCloud(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p docParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SetMyDocCloud(ctx, me.ID, p.Doc, p.On); err != nil {
		return nil, notFoundOr(err, "That document isn't there.")
	}
	return map[string]any{"docs": g.chat.MyDocs(me.ID)}, nil
}

// ---------------------------------------------------------------- collections

type collView struct {
	chat.Collection
	Docs    int  `json:"docs"`
	CanEdit bool `json:"can_edit"`
	ForBots int  `json:"for_bots"`
}

func (g *Gateway) collections(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	out := []collView{}
	for _, c := range g.chat.CollectionsFor(me) {
		v := collView{Collection: c, Docs: len(g.chat.CollectionDocs(c.ID)), CanEdit: chat.MayEditCollection(me, c), ForBots: len(c.Bots)}
		if !me.IsAdmin { // who else may read it is the admins' business
			v.People, v.Groups, v.Owners = nil, nil, nil
		}
		out = append(out, v)
	}
	return map[string]any{"collections": out, "marks": g.chat.FeatureOn(chat.FeatureDocCloud)}, nil
}

func (g *Gateway) readableCollection(me *chat.User, id string) (chat.Collection, *mcp.Error) {
	c, ok := g.chat.Collection(id)
	if !ok || !g.chat.MayReadCollection(me, c) {
		return c, mcp.NewError(mcp.CodeNotFound, "That collection doesn't exist, or isn't one you may read.")
	}
	return c, nil
}

func (g *Gateway) collectionDocs(_ context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p docParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readableCollection(me, p.Collection)
	if e != nil {
		return nil, e
	}
	return map[string]any{"docs": g.chat.CollectionDocs(c.ID), "can_edit": chat.MayEditCollection(me, c)}, nil
}

func (g *Gateway) editableCollection(me *chat.User, id string) (chat.Collection, *mcp.Error) {
	c, e := g.readableCollection(me, id)
	if e != nil {
		return c, e
	}
	if !chat.MayEditCollection(me, c) {
		return c, forbidden("Only the collection's owners (or an admin) can change its documents.")
	}
	return c, nil
}

func (g *Gateway) deleteCollectionDoc(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p docParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.editableCollection(me, p.Collection)
	if e != nil {
		return nil, e
	}
	if err := g.chat.DeleteCollectionDoc(ctx, c.ID, p.Doc); err != nil {
		return nil, notFoundOr(err, "That document isn't there.")
	}
	g.log.Printf("web: %s removed document %s from collection %s", me.ID, p.Doc, c.ID)
	return map[string]any{"docs": g.chat.CollectionDocs(c.ID)}, nil
}

func (g *Gateway) setCollectionDocCloud(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p docParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.editableCollection(me, p.Collection)
	if e != nil {
		return nil, e
	}
	if err := g.chat.SetCollectionDocCloud(ctx, c.ID, p.Doc, p.On); err != nil {
		return nil, notFoundOr(err, "That document isn't there.")
	}
	g.log.Printf("web: %s marked document %s in collection %s cloud=%v", me.ID, p.Doc, c.ID, p.On)
	return map[string]any{"docs": g.chat.CollectionDocs(c.ID)}, nil
}

func (g *Gateway) adminCollections(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	out := []collView{}
	for _, c := range g.chat.Collections() {
		out = append(out, collView{Collection: c, Docs: len(g.chat.CollectionDocs(c.ID)), CanEdit: true, ForBots: len(c.Bots)})
	}
	return map[string]any{"collections": out}, nil
}

func (g *Gateway) adminSaveCollection(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.Collection
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, err := g.chat.SaveCollection(ctx, p)
	if err != nil {
		return nil, notFoundOr(err, "That collection doesn't exist.")
	}
	g.log.Printf("web: %s saved collection %s (%s): owners=%v people=%v groups=%v everyone=%v bots=%v", me.ID, c.ID, c.Name, c.Owners, c.People, c.Groups, c.Everyone, c.Bots)
	return map[string]any{"collection": c}, nil
}

func (g *Gateway) adminDeleteCollection(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p docParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.DeleteCollection(ctx, p.Collection); err != nil {
		return nil, notFoundOr(err, "That collection doesn't exist.")
	}
	g.log.Printf("web: %s deleted collection %s", me.ID, p.Collection)
	return map[string]any{"deleted": p.Collection}, nil
}

// ---------------------------------------------------------------- uploads and downloads

// docUpload takes up to 10 documents (field "files"; "cloud"=1 marks them
// OK for cloud models) and adds each with add.
func (g *Gateway) docUpload(w http.ResponseWriter, r *http.Request, me *chat.User, add func(name string, data []byte, cloud bool) (chat.DocRef, error)) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if !g.chat.DocumentsOn() {
		fail(http.StatusNotFound, "Documents are off on this server (it was started without -media-dir).")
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
		fail(http.StatusBadRequest, "Choose 1 to 10 documents.")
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
	cloud := r.FormValue("cloud") == "1"
	var added []chat.DocRef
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
		d, err := add(name, data, cloud)
		if err != nil {
			var ie *chat.InputError
			if errors.As(err, &ie) {
				problems = append(problems, ie.Msg)
			} else {
				g.log.Printf("web: document upload: %v", err)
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
	if added == nil {
		added = []chat.DocRef{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "problems": problems})
}

// POST /ui/mydocs/upload
func (g *Gateway) handleMyDocsUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	g.docUpload(w, r, me, func(name string, data []byte, cloud bool) (chat.DocRef, error) {
		return g.chat.AddMyDoc(r.Context(), me.ID, name, data, cloud)
	})
}

// POST /ui/collections/{id}/upload (owners and admins)
func (g *Gateway) handleCollectionUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	c, e := g.editableCollection(me, r.PathValue("id"))
	if e != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": e.Message})
		return
	}
	g.docUpload(w, r, me, func(name string, data []byte, cloud bool) (chat.DocRef, error) {
		d, err := g.chat.AddCollectionDoc(r.Context(), c.ID, me.ID, name, data, cloud)
		if err == nil {
			g.log.Printf("web: %s added %s to collection %s", me.ID, name, c.ID)
		}
		return d, err
	})
}

func serveDocPath(w http.ResponseWriter, r *http.Request, path, kind, name string) {
	name = cleanFileName(name)
	if name == "" || name == "picture" {
		name = "document." + kind
	}
	if kind == "txt" && !strings.Contains(filepath.Ext(name), ".") {
		name += ".txt"
	}
	h := w.Header()
	h.Set("Content-Type", docs.Type(kind))
	if t := media.PictureType(kind); t != "" && kind != "mp4" && kind != "webm" {
		h.Set("Content-Type", t) // a picture: shown as a thumbnail (an <img> ignores "attachment")
	}
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

// GET /ui/mydocs/{id}
func (g *Gateway) handleMyDoc(w http.ResponseWriter, r *http.Request, me *chat.User) {
	path, kind, name, err := g.chat.MyDocFile(me.ID, r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serveDocPath(w, r, path, kind, name)
}

// GET /ui/collections/{id}/{doc}
func (g *Gateway) handleCollectionDoc(w http.ResponseWriter, r *http.Request, me *chat.User) {
	c, e := g.readableCollection(me, r.PathValue("id"))
	if e != nil {
		http.NotFound(w, r)
		return
	}
	path, kind, name, err := g.chat.CollectionDocFile(c.ID, r.PathValue("doc"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serveDocPath(w, r, path, kind, name)
}
