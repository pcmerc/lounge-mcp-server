package chat

// Ingesting documents: which kinds of document may come in (Admin →
// Settings → Documents), and whether a document may go to models on cloud
// services.
//
// Every document is for models on your network only, unless the person who
// added it (or an admin, or a collection's owner) marks it "OK for cloud
// models", and the admin switch FeatureDocCloud allows such marks at all. A
// bot whose model, or a backup model it may fall back to, runs on a cloud
// service doesn't see the others: not in its prompt, not through its
// document tools. A bot's own reference library is the bot owner's choice
// and isn't affected.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"mcpserver/internal/docs"
	"mcpserver/internal/media"
)

const (
	ingestTypesKey  = "ingest.types"
	recDocCloud     = "doccloud" // scope|id → "1": OK for cloud models
	FeatureDocCloud = "doc_cloud_marks"
	maxIngestMB     = 20 // the upload limit
)

// IngestType is a kind of document admins allow or not.
type IngestType struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	Exts         []string `json:"exts"`
	Reader       bool     `json:"reader,omitempty"`  // needs a document reader (Admin → Document readers)
	Picture      bool     `json:"picture,omitempty"` // a kind of picture (pictures.go), by its contents
	File         bool     `json:"file,omitempty"`    // shared in conversations for download only (sharedfiles.go)
	Note         string   `json:"note,omitempty"`    // shown to admins
	offByDefault bool
	On           bool `json:"on"`
	MaxMB        int  `json:"max_mb"`
}

var ingestKinds = []IngestType{
	{Key: "pdf", Label: "PDF", Exts: []string{"pdf"}},
	{Key: "word", Label: "Word and OpenDocument text", Exts: []string{"docx", "odt"}},
	{Key: "sheets", Label: "Excel spreadsheets", Exts: []string{"xlsx"}},
	{Key: "csv", Label: "CSV and TSV tables", Exts: []string{"csv", "tsv"}},
	{Key: "slides", Label: "PowerPoint", Exts: []string{"pptx"}},
	{Key: "email", Label: "Emails", Exts: []string{"eml"}},
	{Key: "web", Label: "Web pages", Exts: []string{"html", "htm"}},
	{Key: "ebooks", Label: "E-books", Exts: []string{"epub"}},
	{Key: "text", Label: "Plain text, notes, data and code (txt, md, json, xml, yaml…)"},
	{Key: "old", Label: "Old Office, RTF and Outlook files", Exts: []string{"doc", "xls", "ppt", "rtf", "msg"}, Reader: true},
	{Key: "scans", Label: "Pictures of pages read as documents, in bots' libraries (PNG, JPEG, TIFF, WebP, HEIC)", Exts: []string{"png", "jpg", "jpeg", "tif", "tiff", "webp", "heic", "heif"}, Reader: true},
	{Key: "photos", Label: "Pictures: JPG, PNG, GIF, WebP", Exts: []string{"jpg", "jpeg", "png", "gif", "webp"}, Picture: true},
	{Key: "scanner", Label: "Scanner pictures: TIFF, BMP (kept as PNG)", Exts: []string{"tif", "tiff", "bmp"}, Picture: true},
	{Key: "heic", Label: "iPhone photos: HEIC (converted to JPEG)", Exts: []string{"heic", "heif"}, Picture: true, offByDefault: true},
	// Files people share in conversations, for download only (sharedfiles.go).
	{Key: "archives", Label: "Compressed files", Exts: archiveExts, File: true,
		Note: "For people to download. The server doesn't open them, and bots can't see inside."},
	{Key: "programs", Label: "Programs and installers", Exts: programExts, File: true, offByDefault: true,
		Note: "For people to download, and also recognized by their contents (Windows, Linux and macOS programs). A program runs with the rights of whoever opens it: allow these only if people need to share them here. Plain-text scripts (.sh, .ps1, .py) are text documents."},
	{Key: "other", Label: "Any other file", File: true,
		Note: "Anything that isn't a picture, a document or one of the kinds above, such as videos, audio, designs or data files. For people to download; bots can't open them."},
}

// ingestKind: which kind a file is ("" when none).
func ingestKind(name string, data []byte) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	for _, k := range ingestKinds {
		if k.Picture || k.File {
			continue
		}
		for _, e := range k.Exts {
			if e == ext {
				return k.Key
			}
		}
	}
	if docs.Looks(name, nil) {
		return "text"
	}
	if len(data) >= 5 && string(data[:5]) == "%PDF-" {
		return "pdf"
	}
	return ""
}

// IngestTypes: the kinds, as admins set them (all on, 20 MB, until then).
func (s *Service) IngestTypes() []IngestType {
	var saved map[string]struct {
		On    bool `json:"on"`
		MaxMB int  `json:"max_mb"`
	}
	_ = json.Unmarshal([]byte(s.settingValues()[ingestTypesKey]), &saved)
	out := make([]IngestType, len(ingestKinds))
	for i, k := range ingestKinds {
		k.On, k.MaxMB = !k.offByDefault, maxIngestMB
		if v, ok := saved[k.Key]; ok {
			k.On, k.MaxMB = v.On, v.MaxMB
		}
		if k.Key == "heic" {
			if c := media.HEICConverter(); c == "" {
				k.Note = "This server has no HEIC converter (heif-convert or ImageMagick): build the image with LOUNGE_HEIC=1."
			} else {
				k.Note = "Converted with " + c + ", a program reading untrusted files: allow it only if you need it."
			}
		}
		out[i] = k
	}
	return out
}

func (s *Service) pictureKindOn(key string) bool {
	for _, t := range s.IngestTypes() {
		if t.Key == key {
			return t.On
		}
	}
	return false
}

// SaveIngestTypes stores which kinds may come in, and how big.
func (s *Service) SaveIngestTypes(ctx context.Context, list []IngestType) error {
	known := map[string]bool{}
	for _, k := range ingestKinds {
		known[k.Key] = true
	}
	out := map[string]map[string]any{}
	for _, t := range list {
		if !known[t.Key] {
			return inputErr("unknown kind of document %q", t.Key)
		}
		if t.MaxMB < 1 || t.MaxMB > maxIngestMB {
			return inputErr("%s: 1 to %d MB", t.Label, maxIngestMB)
		}
		out[t.Key] = map[string]any{"on": t.On, "max_mb": t.MaxMB}
	}
	b, _ := json.Marshal(out)
	if err := s.store.SetSetting(ctx, ingestTypesKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// checkIngest: this file is a kind admins allow, and not too big.
func (s *Service) checkIngest(name string, data []byte) error {
	key := ingestKind(name, data)
	for _, t := range s.IngestTypes() {
		if t.Key != key {
			continue
		}
		if !t.On {
			return inputErr("%s: %s aren't accepted on this server", name, strings.ToLower(t.Label[:1])+t.Label[1:])
		}
		if len(data) > t.MaxMB<<20 {
			return inputErr("%s: files of this kind can be up to %d MB here", name, t.MaxMB)
		}
		return nil
	}
	return inputErr("%s: not a kind of document this server accepts", name)
}

// ---------------------------------------------------------------- cloud

// docScope names where a document is kept: conv:<id>, mine:<user>,
// coll:<id>.
func docCloudKey(scope, id string) string { return scope + "|" + id }

// DocCloudOK: the document may go to cloud models (marked, and allowed).
func (s *Service) DocCloudOK(scope, id string) bool {
	if !s.FeatureOn(FeatureDocCloud) {
		return false
	}
	_, ok := s.recGet(recDocCloud, docCloudKey(scope, id))
	return ok
}

func (s *Service) docMarked(scope, id string) bool {
	_, ok := s.recGet(recDocCloud, docCloudKey(scope, id))
	return ok
}

func (s *Service) setDocCloud(ctx context.Context, scope, id string, on bool) error {
	if on {
		if !s.FeatureOn(FeatureDocCloud) {
			return inputErr("an admin has turned off marking documents for cloud models")
		}
		return s.recPut(ctx, recDocCloud, docCloudKey(scope, id), "1")
	}
	return s.recDel(ctx, recDocCloud, docCloudKey(scope, id))
}

// ---------------------------------------------------------------- conversation documents

const recConvDoc = "convdoc" // conversation/id → DocRef (for the document tools)

// NoteConvDoc records a document shared in a conversation: who shared it,
// and whether it's OK for cloud models.
func (s *Service) NoteConvDoc(ctx context.Context, convID string, ref DocRef, by string, cloud bool) error {
	ref.AddedBy = by
	if err := s.recPut(ctx, recConvDoc, convID+"/"+ref.ID, jsonString(ref)); err != nil {
		return err
	}
	if cloud {
		return s.setDocCloud(ctx, "conv:"+convID, ref.ID, true)
	}
	return nil
}

// SetConvDocCloud: the person who shared a document (or an admin) marks
// it OK, or not, for cloud models.
func (s *Service) SetConvDocCloud(ctx context.Context, u *User, convID, id string, on bool) error {
	v, ok := s.recGet(recConvDoc, convID+"/"+id)
	if !ok {
		return ErrNotFound
	}
	var d DocRef
	if jsonUnmarshal(v, &d) != nil {
		return ErrNotFound
	}
	if !u.IsAdmin && d.AddedBy != u.ID {
		return inputErr("only the person who shared it (or an admin) can change that")
	}
	return s.setDocCloud(ctx, "conv:"+convID, id, on)
}

// ConvDocCloud: for the page, which of a conversation's documents are OK
// for cloud models.
func (s *Service) ConvDocCloud(convID string) map[string]bool {
	out := map[string]bool{}
	for k := range s.recEntries(recConvDoc, convID+"/") {
		id := strings.TrimPrefix(k, convID+"/")
		if s.docMarked("conv:"+convID, id) {
			out[id] = true
		}
	}
	return out
}

func (s *Service) forgetConvDocs(ctx context.Context, convID string) {
	for k := range s.recEntries(recConvDoc, convID+"/") {
		_ = s.recDel(ctx, recDocCloud, docCloudKey("conv:"+convID, strings.TrimPrefix(k, convID+"/")))
	}
	_ = s.recDelPrefix(ctx, recConvDoc, convID+"/")
}

// localUnless: readers working on a document use local models only, unless
// it's OK for cloud models.
func localUnless(ctx context.Context, cloud bool) context.Context {
	if cloud {
		return ctx
	}
	return withLocalOnly(ctx)
}

func cleanTitle(s string, max int) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		return "", fmt.Errorf("up to %d characters", max)
	}
	return s, nil
}
