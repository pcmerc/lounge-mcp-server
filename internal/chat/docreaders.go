package chat

// Document readers: what reads scans (pictures of pages) and the formats the
// Lounge doesn't read itself (old Office, RTF, Outlook .msg, images).
//
// Admins list them in order (Admin → Document readers): a Docling Serve or
// Apache Tika server on the network, or a vision model from the model
// providers. When a document arrives:
//
//   - a PDF whose pages all have text is read as it is (nothing is sent);
//   - a PDF with pages that have no text goes to the first reader that
//     works: a Docling or Tika server reads the whole file; a vision model
//     reads only the empty pages (as pictures), and the rest keeps its text;
//   - a format only a reader knows goes to the first reader that can.
//
// A vision model on a cloud service is used only when Settings → Cloud
// models may read documents is on; it's checked for each file. Files are
// only sent, never run; each reader has a time limit, and a vision model
// reads at most MaxPages pages of one document.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpserver/internal/docreader"
	"mcpserver/internal/docs"
	"mcpserver/internal/llm"
)

const (
	docReadersKey         = "docreaders.config"
	FeatureDocReaderCloud = "doc_reading_cloud"
	maxDocReaders         = 6
	defaultVisionPages    = 30
	maxVisionPages        = 200
)

// DocReader is one reader, as admins set it up.
type DocReader struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`               // docling, tika, vision
	URL      string `json:"url,omitempty"`      // docling, tika
	APIKey   string `json:"api_key,omitempty"`  // docling; sealed when stored, never sent to the page
	HasKey   bool   `json:"has_key,omitempty"`  // to the page: a key is saved
	Language string `json:"language,omitempty"` // OCR language(s), e.g. eng or eng+deu
	Timeout  int    `json:"timeout_seconds,omitempty"`
	Backend  string `json:"backend,omitempty"`   // vision: a model provider
	Model    string `json:"model,omitempty"`     // vision: its vision model
	MaxPages int    `json:"max_pages,omitempty"` // vision: pages of one document
	Off      bool   `json:"off,omitempty"`
}

// ReadInfo says how a document was read.
type ReadInfo struct {
	Method string   `json:"method"`           // text, docling, tika, vision, text+vision, or the reader's name
	Reader string   `json:"reader,omitempty"` // which reader
	Empty  int      `json:"empty,omitempty"`  // pages that had no text of their own
	Notes  []string `json:"notes,omitempty"`
	Took   float64  `json:"seconds,omitempty"`
}

var readerNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,29}$`)

// docReaders: the stored list, keys opened.
func (s *Service) docReaders() []DocReader {
	var list []DocReader
	_ = json.Unmarshal([]byte(s.settingValues()[docReadersKey]), &list)
	for i := range list {
		list[i].APIKey = s.sealer.openOrEmpty(list[i].APIKey)
	}
	return list
}

// DocReaders is the list for the admin page: no keys, just whether there is one.
func (s *Service) DocReaders() []DocReader {
	list := s.docReaders()
	for i := range list {
		list[i].HasKey = list[i].APIKey != ""
		list[i].APIKey = ""
	}
	if list == nil {
		list = []DocReader{}
	}
	return list
}

// DocReadersOn: at least one reader is on.
func (s *Service) DocReadersOn() bool {
	for _, r := range s.docReaders() {
		if !r.Off {
			return true
		}
	}
	return false
}

// SaveDocReaders stores the list, in the order to try them. A reader that
// keeps its name keeps its key when none is given.
func (s *Service) SaveDocReaders(ctx context.Context, list []DocReader) error {
	if len(list) > maxDocReaders {
		return inputErr("up to %d document readers", maxDocReaders)
	}
	old := map[string]DocReader{}
	for _, r := range s.docReaders() {
		old[r.Name] = r
	}
	seen := map[string]bool{}
	out := make([]DocReader, 0, len(list))
	for _, r := range list {
		r.Name = strings.ToLower(strings.TrimSpace(r.Name))
		if !readerNameRe.MatchString(r.Name) {
			return inputErr("a reader's name: lowercase letters, numbers and dashes")
		}
		if seen[r.Name] {
			return inputErr("two readers are called %q", r.Name)
		}
		seen[r.Name] = true
		r.HasKey = false
		r.Language = strings.TrimSpace(r.Language)
		if !regexp.MustCompile(`^[a-z_]{0,12}(\+[a-z_]{2,12}){0,4}$`).MatchString(r.Language) {
			return inputErr("OCR languages look like eng, or eng+deu")
		}
		if r.Timeout < 0 || r.Timeout > 3600 {
			return inputErr("a reader's time limit is up to 3600 seconds")
		}
		switch r.Kind {
		case docreader.Docling, docreader.Tika:
			u, err := docreader.CheckURL(r.URL)
			if err != nil {
				return inputErr("%s: %v", r.Name, err)
			}
			r.URL, r.Backend, r.Model, r.MaxPages = u, "", "", 0
			if r.Kind == docreader.Tika {
				r.APIKey = ""
			} else if r.APIKey == "" {
				r.APIKey = old[r.Name].APIKey
			}
			if len(r.APIKey) > 500 {
				return inputErr("that API key is too long")
			}
		case docreader.Vision:
			if _, ok := s.chatModel(r.Backend); !ok {
				return inputErr("%s: unknown model provider %q", r.Name, r.Backend)
			}
			r.Model = strings.TrimSpace(r.Model)
			if len(r.Model) > 200 {
				return inputErr("the model's name is too long")
			}
			if r.MaxPages < 0 || r.MaxPages > maxVisionPages {
				return inputErr("a vision model reads up to %d pages of a document", maxVisionPages)
			}
			r.URL, r.APIKey = "", ""
		default:
			return inputErr("a reader is docling, tika or vision")
		}
		if r.APIKey != "" {
			r.APIKey = s.sealer.seal(r.APIKey)
		}
		out = append(out, r)
	}
	b, _ := json.Marshal(out)
	if err := s.store.SetSetting(ctx, docReadersKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// ProbeDocReader checks a reader before it's saved (its key, if blank, is
// the saved one).
func (s *Service) ProbeDocReader(ctx context.Context, r DocReader) (string, error) {
	switch r.Kind {
	case docreader.Docling, docreader.Tika:
		u, err := docreader.CheckURL(r.URL)
		if err != nil {
			return "", inputErr("%v", err)
		}
		if r.APIKey == "" {
			for _, o := range s.docReaders() {
				if o.Name == strings.ToLower(strings.TrimSpace(r.Name)) {
					r.APIKey = o.APIKey
				}
			}
		}
		return docreader.Server{Kind: r.Kind, URL: u, APIKey: r.APIKey}.Probe(ctx)
	case docreader.Vision:
		if _, ok := s.chatModel(r.Backend); !ok {
			return "", inputErr("unknown model provider %q", r.Backend)
		}
		if !docreader.CanRender() {
			return "", inputErr("pdftoppm (poppler-utils) isn't installed on the server, so PDF pages can't be shown to a vision model; pictures still can")
		}
		note := "ready"
		if s.cloudBackend(r.Backend) && !s.FeatureOn(FeatureDocReaderCloud) {
			note = "ready, but it's a cloud service: turn on Settings → Cloud models may read documents to use it"
		}
		return note, nil
	}
	return "", inputErr("unknown kind of reader")
}

// usable: the readers to try now, and why others are skipped.
func (s *Service) usableReaders(ctx context.Context) ([]DocReader, []string) {
	var out []DocReader
	var notes []string
	for _, r := range s.docReaders() {
		if r.Off {
			continue
		}
		if r.Kind == docreader.Vision && localOnly(ctx) && s.cloudBackend(r.Backend) {
			continue // spending records never go to a cloud model (spending.go)
		}
		if r.Kind == docreader.Vision && s.cloudBackend(r.Backend) && !s.FeatureOn(FeatureDocReaderCloud) {
			notes = append(notes, r.Name+" skipped: it's a cloud model, and cloud models may not read documents here")
			continue
		}
		out = append(out, r)
	}
	return out, notes
}

type localOnlyKey struct{}

// withLocalOnly marks reading that must stay off cloud services, whatever
// the settings (spending records).
func withLocalOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, localOnlyKey{}, true)
}

func localOnly(ctx context.Context) bool { v, _ := ctx.Value(localOnlyKey{}).(bool); return v }

func (r DocReader) server() docreader.Server {
	t := time.Duration(r.Timeout) * time.Second
	return docreader.Server{Kind: r.Kind, URL: r.URL, APIKey: r.APIKey, Language: r.Language, Timeout: t}
}

// readDocument reads a document's text, with readers for scans and the
// formats only they know.
func (s *Service) readDocument(ctx context.Context, name string, data []byte) (docs.Result, ReadInfo, error) {
	start := time.Now()
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	r, err := docs.ExtractLoose(ctx, name, data)
	readers, notes := s.usableReaders(ctx)
	info := ReadInfo{Method: "text", Notes: notes}
	done := func(r docs.Result) (docs.Result, ReadInfo, error) {
		r.Text = docs.Finish(r.Text)
		info.Took = time.Since(start).Seconds()
		if !docs.HasText(r.Text) {
			return docs.Result{}, info, errors.New("no text found in this document")
		}
		return r, info, nil
	}
	switch {
	case err == nil:
		empty := docs.EmptyPages(r)
		if docs.HasText(r.Text) && len(empty) == 0 {
			return done(r)
		}
		info.Empty = len(empty)
		for _, rd := range readers {
			if rd.Kind == docreader.Vision {
				if r.Kind != "pdf" {
					continue
				}
				got, n, err := s.visionPages(ctx, rd, data, r, empty)
				if err != nil {
					info.Notes = append(info.Notes, fmt.Sprintf("%s: %v", rd.Name, err))
					if n == 0 {
						continue
					}
				}
				info.Reader = rd.Name
				info.Method = "vision"
				if len(empty) < pageCount(r) {
					info.Method = "text+vision"
				}
				if n < len(empty) {
					info.Notes = append(info.Notes, fmt.Sprintf("%d of %d pages without text were read by %s", n, len(empty), rd.Name))
				}
				return done(got)
			}
			text, err := s.readWith(ctx, rd, name, data)
			if err != nil {
				info.Notes = append(info.Notes, fmt.Sprintf("%s: %v", rd.Name, err))
				continue
			}
			if !docs.HasText(text) {
				info.Notes = append(info.Notes, rd.Name+" found no text either")
				continue
			}
			info.Method, info.Reader = rd.Kind, rd.Name
			r.Text = text
			return done(r)
		}
		if docs.HasText(r.Text) {
			if len(empty) > 0 {
				if len(empty) == 1 {
					info.Notes = append(info.Notes, "1 page had no text (a scan?) and no document reader read it")
				} else {
					info.Notes = append(info.Notes, fmt.Sprintf("%d pages had no text (scans?) and no document reader read them", len(empty)))
				}
			}
			return done(r)
		}
		if r.Kind == "pdf" {
			return docs.Result{}, info, s.noReaderErr("no text found in this PDF (it may be scanned pictures of pages)", info)
		}
		return docs.Result{}, info, s.noReaderErr("no text found in this document", info)
	case errors.Is(err, docs.ErrNotDocument) && docs.ReaderKinds[ext] != "":
		kind := docs.ReaderKinds[ext]
		for _, rd := range readers {
			var text string
			var err error
			if rd.Kind == docreader.Vision {
				if kind != "png" && kind != "jpg" && kind != "webp" {
					continue
				}
				text, err = s.visionRead(ctx, rd, map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"}[kind], data, 1, 1)
			} else {
				text, err = s.readWith(ctx, rd, name, data)
			}
			if err != nil || !docs.HasText(text) {
				if err == nil {
					err = errors.New("found no text")
				}
				info.Notes = append(info.Notes, fmt.Sprintf("%s: %v", rd.Name, err))
				continue
			}
			info.Method, info.Reader = rd.Kind, rd.Name
			return done(docs.Result{Kind: kind, Text: text, Pages: 0})
		}
		return docs.Result{}, info, s.noReaderErr(fmt.Sprintf(".%s files need a document reader (Docling, Tika or a vision model)", ext), info)
	}
	return docs.Result{}, info, err
}

func (s *Service) noReaderErr(msg string, info ReadInfo) error {
	if len(info.Notes) > 0 {
		return errors.New(msg + ": " + strings.Join(info.Notes, "; "))
	}
	if !s.DocReadersOn() {
		return errors.New(msg + "; an admin can add a document reader (Admin → Document readers)")
	}
	return errors.New(msg)
}

func pageCount(r docs.Result) int {
	if r.Pages > 0 {
		return r.Pages
	}
	return strings.Count(r.Text, docs.PageBreak) + 1
}

// readWith asks a Docling or Tika server, one file at a time per server.
func (s *Service) readWith(ctx context.Context, rd DocReader, name string, data []byte) (string, error) {
	slot := s.readerSlot(rd.Name)
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-slot }()
	start := time.Now()
	text, err := rd.server().Read(ctx, name, data)
	if err != nil {
		s.log.Printf("docreader: %s couldn't read a %s: %v", rd.Name, strings.ToLower(filepath.Ext(name)), err)
		return "", err
	}
	s.log.Printf("docreader: %s read a %s (%d KB) in %s", rd.Name, strings.ToLower(filepath.Ext(name)), len(data)>>10, time.Since(start).Round(time.Millisecond))
	return text, nil
}

func (s *Service) readerSlot(name string) chan struct{} {
	s.readerMu.Lock()
	defer s.readerMu.Unlock()
	if s.readerSlots == nil {
		s.readerSlots = map[string]chan struct{}{}
	}
	c, ok := s.readerSlots[name]
	if !ok {
		c = make(chan struct{}, 1)
		s.readerSlots[name] = c
	}
	return c
}

// visionPages has a vision model read a PDF's pages without text, and puts
// what it read in their places. n: how many it read.
func (s *Service) visionPages(ctx context.Context, rd DocReader, pdf []byte, r docs.Result, empty []int) (docs.Result, int, error) {
	limit := rd.MaxPages
	if limit <= 0 {
		limit = defaultVisionPages
	}
	todo := empty
	if len(todo) > limit {
		todo = todo[:limit]
	}
	pics, err := docreader.RenderPages(ctx, pdf, todo, 150)
	if len(pics) == 0 {
		if err == nil {
			err = errors.New("no pages to read")
		}
		return r, 0, err
	}
	pages := strings.Split(r.Text, docs.PageBreak)
	for len(pages) < pageCount(r) {
		pages = append(pages, "")
	}
	n := 0
	var firstErr error
	for _, p := range todo {
		jpg, ok := pics[p]
		if !ok || p-1 >= len(pages) {
			continue
		}
		text, err := s.visionRead(ctx, rd, "image/jpeg", jpg, p, len(pages))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if n == 0 && ctx.Err() == nil && strings.Contains(err.Error(), "isn't a vision model") {
				break
			}
			continue
		}
		pages[p-1] = text
		n++
	}
	if firstErr == nil {
		firstErr = err
	}
	r.Text = strings.Join(pages, docs.PageBreak)
	return r, n, firstErr
}

const visionReadPrompt = "This is page %d of %d of a document. Write out all of its text exactly as it appears, in reading order, as Markdown: " +
	"keep headings, lists and paragraphs; write tables as Markdown tables with every row and column; keep numbers, dates and amounts exactly. " +
	"For a handwritten part, write what it says. Say nothing else: no introduction, no summary, no comments. If the page has no text, answer with nothing."

// visionRead has a vision model write out one page or picture.
func (s *Service) visionRead(ctx context.Context, rd DocReader, mime string, img []byte, page, of int) (string, error) {
	if s.cloudBackend(rd.Backend) && (localOnly(ctx) || !s.FeatureOn(FeatureDocReaderCloud)) { // checked again for each page
		return "", errors.New("cloud models may not read documents here")
	}
	cm, ok := s.chatModel(rd.Backend)
	if !ok {
		return "", fmt.Errorf("model provider %q is gone", rd.Backend)
	}
	slot := s.readerSlot(rd.Name)
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-slot }()
	t := time.Duration(rd.Timeout) * time.Second
	if t <= 0 {
		t = 3 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	temp := 0.0
	resp, err := cm.Chat(cctx, llm.ChatRequest{
		Model: rd.Model, Temperature: &temp, MaxTokens: 4000,
		Messages: []llm.ChatMessage{{Role: llm.RoleUser, Content: fmt.Sprintf(visionReadPrompt, page, of), Images: []llm.Image{{MIME: mime, Data: img}}}},
	})
	if err == nil && resp.ImagesDropped {
		err = fmt.Errorf("%s isn't a vision model", rd.Model)
	}
	if err != nil {
		s.log.Printf("docreader: %s (vision) page %d: %v", rd.Name, page, err)
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}
