package chat

// A bot's library, looked at closely: the report card (how well each
// document's text came out), a page's picture beside the text read from it,
// and reading a document again (after adding a document reader, say).

import (
	"context"
	"errors"
	"os"
	"strings"

	"mcpserver/internal/docreader"
	"mcpserver/internal/docs"
)

const (
	pageTextCap = 60000 // characters of one page sent to the page viewer
	pageDPI     = 110
)

var errNoPicture = errors.New("no picture of this page")

// LibraryReport is the library with every document's quality check (made
// now for documents added before the Lounge checked them).
func (s *Service) LibraryReport(bot string) []DocRef {
	list := s.Library(bot)
	for i, d := range list {
		if d.Quality != nil || s.media == nil {
			continue
		}
		text, err := s.media.DocText(libraryScope(bot), d.ID)
		if err != nil {
			continue
		}
		q := docs.Check(text, d.Pages, d.Kind)
		list[i].Quality = &q
	}
	return list
}

func (s *Service) libraryDoc(bot, id string) (DocRef, error) {
	for _, d := range s.Library(bot) {
		if d.ID == id {
			return d, nil
		}
	}
	return DocRef{}, ErrNotFound
}

// LibraryPage is one page of a library document's text (1-based), how many
// pages it has, and whether there's a picture of the page to show beside it.
func (s *Service) LibraryPage(bot, id string, page int) (text string, pages int, picture bool, err error) {
	d, err := s.libraryDoc(bot, id)
	if err != nil || s.media == nil {
		return "", 0, false, ErrNotFound
	}
	all, err := s.media.DocText(libraryScope(bot), id)
	if err != nil {
		return "", 0, false, ErrNotFound
	}
	split := strings.Split(all, docs.PageBreak)
	pages = max(len(split), d.Pages)
	if page < 1 || page > pages {
		return "", pages, false, inputErr("there's no page %d", page)
	}
	if page <= len(split) {
		text = split[page-1]
	}
	if r := []rune(text); len(r) > pageTextCap {
		text = string(r[:pageTextCap]) + "\n…"
	}
	switch d.Kind {
	case "pdf":
		picture = docreader.CanRender()
	case "png", "jpg", "webp":
		picture = page == 1
	}
	return strings.Trim(text, "\n"), pages, picture, nil
}

// LibraryPagePicture is a picture of one page: a PDF page drawn as a JPEG,
// or the picture itself for a picture of a page.
func (s *Service) LibraryPagePicture(ctx context.Context, bot, id string, page int) ([]byte, string, error) {
	d, err := s.libraryDoc(bot, id)
	if err != nil {
		return nil, "", ErrNotFound
	}
	path, kind, err := s.DocumentFile(libraryScope(bot), id)
	if err != nil {
		return nil, "", ErrNotFound
	}
	return s.pagePicture(ctx, path, kind, d.Pages, page)
}

// pagePicture draws one page of a stored file (a PDF), or returns the
// picture itself (a picture of a page).
func (s *Service) pagePicture(ctx context.Context, path, kind string, pages, page int) ([]byte, string, error) {
	switch kind {
	case "png", "jpg", "webp":
		if page != 1 {
			return nil, "", errNoPicture
		}
		b, err := os.ReadFile(path)
		return b, map[string]string{"png": "image/png", "jpg": "image/jpeg", "webp": "image/webp"}[kind], err
	case "pdf":
		if page < 1 || (pages > 0 && page > pages) {
			return nil, "", errNoPicture
		}
	default:
		return nil, "", errNoPicture
	}
	// Drawing pages is slow: two at a time for the whole server.
	select {
	case s.pageSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	defer func() { <-s.pageSlots }()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	pics, err := docreader.RenderPages(ctx, data, []int{page}, pageDPI)
	if pic, ok := pics[page]; ok {
		return pic, "image/jpeg", nil
	}
	if err == nil {
		err = errNoPicture
	}
	return nil, "", err
}

// RereadLibraryDocument reads a library document again from its file, with
// the document readers set up now, and keeps it in its place in the list.
func (s *Service) RereadLibraryDocument(ctx context.Context, bot, id string) (DocRef, error) {
	old, err := s.libraryDoc(bot, id)
	if err != nil {
		return DocRef{}, ErrNotFound
	}
	path, _, err := s.DocumentFile(libraryScope(bot), id)
	if err != nil {
		return DocRef{}, ErrNotFound
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return DocRef{}, err
	}
	ref, err := s.saveDoc(ctx, libraryScope(bot), old.Name, data)
	if err != nil {
		return DocRef{}, err
	}
	if err := s.swapLibraryDoc(ctx, bot, old, &ref); err != nil {
		return DocRef{}, err
	}
	s.log.Printf("library: %s: read %s again", bot, old.Name)
	return ref, nil
}

// swapLibraryDoc puts ref (already saved in the library's folder) in old's
// place: same position, same added-by; old's files and passages go.
func (s *Service) swapLibraryDoc(ctx context.Context, bot string, old DocRef, ref *DocRef) error {
	ref.AddedBy, ref.AddedAt = old.AddedBy, old.AddedAt
	libLock.Lock()
	defer libLock.Unlock()
	if _, ok := s.recGet(recLibrary, bot+"/"+old.ID); !ok { // removed meanwhile
		s.media.DeleteDoc(libraryScope(bot), ref.ID)
		return ErrNotFound
	}
	if err := s.recPut(ctx, recLibrary, bot+"/"+ref.ID, jsonString(*ref)); err != nil {
		s.media.DeleteDoc(libraryScope(bot), ref.ID)
		return err
	}
	_ = s.recDel(ctx, recLibrary, bot+"/"+old.ID)
	_ = s.recDelPrefix(ctx, recEmbed, libraryEmbedScope(bot, old.ID)+"/")
	s.media.DeleteDoc(libraryScope(bot), old.ID)
	go s.embedDoc(libraryScope(bot), libraryEmbedScope(bot, ref.ID), *ref)
	return nil
}
