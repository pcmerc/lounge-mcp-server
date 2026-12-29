package chat

// Documents: PDFs, Word and Excel files, slides, web pages and text that
// people attach to messages, and each bot's own library of reference
// documents. The text is read once when the file arrives (package docs) and
// kept beside it; bots get the passages that answer the question at hand.
//
// What a bot reads:
//   - documents shared in the messages it can see: whole, when short;
//     otherwise the passages that best match the latest question;
//   - its library: the best-matching passages, with the document's name
//     and page so it can say where an answer came from.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/docs"
)

const (
	maxLibraryDocs  = 100
	docWhole        = 12000 // a shared document this short is given whole
	docBudget       = 24000 // characters of shared documents per turn
	libraryPassages = 5
)

// DocRef is a stored document.
type DocRef struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Kind    string       `json:"kind"`
	Bytes   int          `json:"bytes"`
	Chars   int          `json:"chars"`
	Pages   int          `json:"pages,omitempty"`
	AddedBy string       `json:"added_by,omitempty"` // library documents
	AddedAt time.Time    `json:"added_at,omitzero"`
	Read    *ReadInfo    `json:"read,omitempty"`    // how it was read (docreaders.go)
	Quality *docs.Report `json:"quality,omitempty"` // how well its text came out (library.go)
	Cloud   bool         `json:"cloud,omitempty"`   // shown to the page: OK for cloud models (ingest.go)
	Image   bool         `json:"image,omitempty"`   // a picture (pictures.go)
	Width   int          `json:"width,omitempty"`
	Height  int          `json:"height,omitempty"`
}

// DocsOf reads a message's documents.
func DocsOf(m Message) []DocRef {
	raw, ok := m.Data["docs"]
	if !ok {
		return nil
	}
	var out []DocRef
	decodeData(raw, &out)
	return out
}

// DocumentsOn: the server can keep documents (it has a media folder).
func (s *Service) DocumentsOn() bool { return s.media != nil }

// SaveDocument reads and stores a document shared in a conversation.
func (s *Service) SaveDocument(ctx context.Context, convID, name string, data []byte, cloud bool) (DocRef, error) {
	ref, err := s.saveDoc(localUnless(ctx, cloud), convID, name, data) // read by local readers only, unless OK for cloud (ingest.go)
	if err == nil {
		go s.embedDoc(convID, sharedEmbedScope(convID, ref.ID), ref)
	}
	return ref, err
}

// embedDoc makes a document's passage vectors (search by meaning).
func (s *Service) embedDoc(where, scope string, ref DocRef) {
	if s.embedder() == nil {
		return
	}
	if text, err := s.media.DocText(where, ref.ID); err == nil {
		s.embedPassages(scope, ref.ID, ref.Name, text, ref.Pages > 0)
	}
}

func (s *Service) saveDoc(ctx context.Context, scope, name string, data []byte) (DocRef, error) {
	if s.media == nil {
		return DocRef{}, inputErr("documents need the server's media folder (-media-dir)")
	}
	if err := s.checkIngest(name, data); err != nil { // the kinds admins allow (ingest.go)
		return DocRef{}, err
	}
	r, info, err := s.readDocument(ctx, name, data) // scans and other formats: document readers (docreaders.go)
	if err != nil {
		return DocRef{}, inputErr("%s: %v", name, err)
	}
	id, err := s.media.SaveDoc(scope, r.Kind, data, r.Text)
	if err != nil {
		return DocRef{}, err
	}
	q := docs.Check(r.Text, r.Pages, r.Kind)
	ref := DocRef{ID: id, Name: name, Kind: r.Kind, Bytes: len(data), Chars: len([]rune(r.Text)), Pages: r.Pages, Quality: &q}
	if info.Method != "text" || len(info.Notes) > 0 {
		ref.Read = &info
	}
	return ref, nil
}

// DeleteDocument removes a shared document's files (when its upload failed).
func (s *Service) DeleteDocument(convID, id string) {
	_ = s.recDelPrefix(context.Background(), recEmbed, sharedEmbedScope(convID, id)+"/")
	if s.media != nil {
		s.media.DeleteDoc(convID, id)
	}
}

// DocumentFile finds a stored document for download.
func (s *Service) DocumentFile(scope, id string) (path, kind string, err error) {
	if s.media == nil {
		return "", "", ErrNotFound
	}
	path, kind, err = s.media.DocPath(scope, id)
	if err != nil {
		return "", "", ErrNotFound
	}
	return path, kind, nil
}

// ConvDocFile finds a document shared in a conversation for download, and
// the name it was shared under (from its record; "" if it has none).
func (s *Service) ConvDocFile(convID, id string) (path, kind, name string, err error) {
	if path, kind, err = s.DocumentFile(convID, id); err != nil {
		return "", "", "", err
	}
	if v, ok := s.recGet(recConvDoc, convID+"/"+id); ok {
		var d DocRef
		if jsonUnmarshal(v, &d) == nil {
			name = d.Name
		}
	}
	return path, kind, name, nil
}

// LibraryDocFile finds a document in a bot's library for download, and the
// name it was added under.
func (s *Service) LibraryDocFile(bot, id string) (path, kind, name string, err error) {
	v, ok := s.recGet(recLibrary, bot+"/"+id)
	if !ok {
		return "", "", "", ErrNotFound
	}
	var d DocRef
	_ = jsonUnmarshal(v, &d)
	path, kind, err = s.DocumentFile(libraryScope(bot), id)
	return path, kind, d.Name, err
}

// ---------------------------------------------------------------- libraries

func libraryScope(bot string) string { return "library/" + bot }

// Library lists a bot's reference documents, oldest first.
func (s *Service) Library(bot string) []DocRef {
	var out []DocRef
	for _, v := range s.recList(recLibrary, bot+"/") {
		var d DocRef
		if jsonUnmarshal(v, &d) == nil && d.ID != "" {
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].AddedAt.Before(out[j].AddedAt) })
	return out
}

var libLock sync.Mutex

// AddLibraryDocument adds a document to a bot's library.
func (s *Service) AddLibraryDocument(ctx context.Context, bot, name, by string, data []byte) (DocRef, error) {
	if _, err := s.store.GetBot(ctx, bot); err != nil {
		return DocRef{}, err
	}
	libLock.Lock()
	defer libLock.Unlock()
	list := s.Library(bot)
	if len(list) >= maxLibraryDocs {
		return DocRef{}, inputErr("a bot's library holds up to %d documents; remove one first", maxLibraryDocs)
	}
	ref, err := s.saveDoc(ctx, libraryScope(bot), name, data)
	if err != nil {
		return DocRef{}, err
	}
	ref.AddedBy, ref.AddedAt = by, time.Now().UTC()
	if err := s.recPut(ctx, recLibrary, bot+"/"+ref.ID, jsonString(ref)); err != nil {
		s.media.DeleteDoc(libraryScope(bot), ref.ID)
		return DocRef{}, err
	}
	go s.embedDoc(libraryScope(bot), libraryEmbedScope(bot, ref.ID), ref)
	return ref, nil
}

// RemoveLibraryDocument takes a document out of a bot's library.
func (s *Service) RemoveLibraryDocument(ctx context.Context, bot, id string) error {
	libLock.Lock()
	defer libLock.Unlock()
	if _, ok := s.recGet(recLibrary, bot+"/"+id); !ok {
		return ErrNotFound
	}
	if err := s.recDel(ctx, recLibrary, bot+"/"+id); err != nil {
		return err
	}
	_ = s.recDelPrefix(ctx, recEmbed, libraryEmbedScope(bot, id)+"/")
	if s.media != nil {
		s.media.DeleteDoc(libraryScope(bot), id)
	}
	return nil
}

// DropLibrary removes a deleted bot's library.
func (s *Service) DropLibrary(ctx context.Context, bot string) {
	_ = s.recDelPrefix(ctx, recLibrary, bot+"/")
	_ = s.recDelPrefix(ctx, recEmbed, "lib:"+bot+":")
	if s.media != nil {
		s.media.DeleteLibrary(bot)
	}
}

// libCache keeps each library's passages, read from disk once.
type libraryCache struct {
	mu sync.Mutex
	m  map[string]libEntry
}

type libEntry struct {
	key      string // the document ids it was made from
	passages []docs.Passage
}

var libCache = &libraryCache{m: map[string]libEntry{}}

func (s *Service) libraryPassages(bot string, list []DocRef) []docs.Passage {
	ids := make([]string, len(list))
	for i, d := range list {
		ids[i] = d.ID
	}
	key := strings.Join(ids, ",")
	libCache.mu.Lock()
	e, ok := libCache.m[bot]
	libCache.mu.Unlock()
	if ok && e.key == key {
		return e.passages
	}
	var all []docs.Passage
	for _, d := range list {
		text, err := s.media.DocText(libraryScope(bot), d.ID)
		if err != nil {
			continue
		}
		all = append(all, docs.Chunk(d.ID, d.Name, text, d.Pages > 0)...)
	}
	libCache.mu.Lock()
	libCache.m[bot] = libEntry{key, all}
	libCache.mu.Unlock()
	return all
}

// ---------------------------------------------------------------- what bots read

// latestQuestion is what passages are matched against: the newest message
// someone other than the bot wrote (and what it replies to).
func latestQuestion(b Bot, history []Message) string {
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.AuthorKind == KindBot && m.AuthorID == b.Name {
			continue
		}
		if m.Kind != MsgMessage {
			continue
		}
		q := m.Content
		if r, ok := ReplyOf(m); ok {
			q += " " + r.Excerpt
		}
		return q
	}
	return ""
}

func passageText(p docs.Passage) string {
	where := p.Doc
	if p.Page > 0 {
		where += fmt.Sprintf(", page %d", p.Page)
	}
	return fmt.Sprintf("[%s]\n%s", where, p.Text)
}

// documentsContext gives the bot the documents it needs for this turn.
func (s *Service) documentsContext(ctx context.Context, conv *Conversation, b Bot, history []Message) string {
	if s.media == nil {
		if b.LibraryOnly {
			return libraryOnlyEmpty
		}
		return ""
	}
	question := latestQuestion(b, history)
	var parts []string

	// Shared in the conversation, newest first.
	budget := docBudget
	var shared []string
	seen := 0
	cloudBot := s.botMayUseCloud(b)
	for i := len(history) - 1; i >= 0 && budget > 0 && seen < 8; i-- {
		for _, d := range DocsOf(history[i]) {
			if cloudBot && !s.DocCloudOK("conv:"+conv.ID, d.ID) {
				continue // for local models only (ingest.go); the tools' note says so
			}
			seen++
			text, err := s.media.DocText(conv.ID, d.ID)
			if err != nil {
				continue
			}
			head := fmt.Sprintf("=== %s (shared by %s) ===", d.Name, labelOf(history[i]))
			if len(text) <= min(docWhole, budget) {
				shared = append(shared, head+"\n"+text)
				budget -= len(text)
				continue
			}
			ps := docs.Chunk(d.ID, d.Name, text, d.Pages > 0)
			hits := s.rankPassages(ctx, func(docs.Passage) string { return sharedEmbedScope(conv.ID, d.ID) }, ps, question, 4)
			if len(hits) == 0 && len(ps) > 0 { // nothing matched: its beginning
				hits = ps[:min(2, len(ps))]
			}
			sort.SliceStable(hits, func(a, c int) bool { return hits[a].Page < hits[c].Page })
			var sb strings.Builder
			sb.WriteString(head + fmt.Sprintf("\n(Long document: %d characters%s. The parts that best match the latest message:)\n", d.Chars, pagesNote(d.Pages)))
			for _, h := range hits {
				if budget <= 0 {
					break
				}
				t := passageText(h)
				sb.WriteString(t + "\n…\n")
				budget -= len(t)
			}
			shared = append(shared, sb.String())
		}
	}
	if len(shared) > 0 {
		parts = append(parts, "Documents shared in this conversation (their text, read from the files):\n\n"+strings.Join(shared, "\n\n"))
	}

	// The bot's library.
	list := s.Library(b.Name)
	if b.LibraryOnly && len(list) == 0 {
		parts = append(parts, libraryOnlyEmpty)
	}
	if len(list) > 0 {
		names := make([]string, len(list))
		for i, d := range list {
			names[i] = d.Name
		}
		hits := s.rankPassages(ctx, func(p docs.Passage) string { return libraryEmbedScope(b.Name, p.DocID) }, s.libraryPassages(b.Name, list), question, libraryPassages)
		switch {
		case len(hits) == 0 && b.LibraryOnly:
			parts = append(parts, "Your reference library ("+strings.Join(names, ", ")+") has nothing matching the latest message. "+libraryOnlyNothing)
		case len(hits) == 0:
			parts = append(parts, "Your reference library ("+strings.Join(names, ", ")+") has nothing matching the latest message.")
		case b.LibraryOnly:
			texts := make([]string, len(hits))
			for i, h := range hits {
				texts[i] = passageText(h)
			}
			parts = append(parts, "From your reference library ("+strings.Join(names, ", ")+"), the passages that best match the latest message:\n\n"+
				strings.Join(texts, "\n\n")+"\n\n"+libraryOnlyRule)
		default:
			texts := make([]string, len(hits))
			for i, h := range hits {
				texts[i] = passageText(h)
			}
			parts = append(parts, "From your reference library ("+strings.Join(names, ", ")+"), the passages that best match the latest message. "+
				"Answer from them when they're relevant and say which document (and page) the answer comes from; don't make up what they don't say:\n\n"+
				strings.Join(texts, "\n\n"))
		}
	}
	return strings.Join(parts, "\n\n")
}

// A library-only bot (Bot.LibraryOnly) answers from its library and nothing else.
const (
	libraryOnlyRule = "Answer only from these passages, not from memory or general knowledge. " +
		"After each point, cite the document and page in brackets, like [Lease Guide, page 4]. " +
		"If the passages don't answer the question, say that your library doesn't cover it, and stop: don't answer anyway."
	libraryOnlyNothing = "Say that your library doesn't cover this, and don't answer from memory or general knowledge."
	libraryOnlyEmpty   = "You answer only from your reference library, and it's empty: say so, and don't answer from memory or general knowledge."
)

func pagesNote(n int) string {
	if n > 0 {
		return fmt.Sprintf(", %d pages", n)
	}
	return ""
}

// docNote is how a message's documents appear in its text for bots.
func docNote(m Message) string {
	var names []string
	for _, d := range DocsOf(m) {
		names = append(names, d.Name)
	}
	if len(names) == 0 {
		return ""
	}
	what := "a document"
	if len(names) > 1 {
		what = "documents"
	}
	return "[shared " + what + ": " + strings.Join(names, ", ") + "]"
}
