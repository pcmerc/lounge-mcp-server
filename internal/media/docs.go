package media

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mcpserver/internal/ids"
)

// Documents are kept as two files: the original (<id>.<kind>, e.g. pdf or
// docx) and its text (<id>.txt), which is what bots search and read. Plain
// text documents are only the .txt. A scope says whose they are: a
// conversation (its id), or a bot's library, a person's document lab, their
// own documents or a collection ("library/<bot>", "lab/<user>",
// "mine/<user>", "coll/<id>").

var (
	docKindRe  = regexp.MustCompile(`^[a-z]{2,5}$`)
	libScopeRe = regexp.MustCompile(`^(library|lab|mine|coll)/[A-Za-z0-9_-]{1,64}$`)
)

func (s *Store) docFolder(scope string) (string, error) {
	switch {
	case idRe.MatchString(scope):
		return filepath.Join(s.dir, scope, "docs"), nil
	case libScopeRe.MatchString(scope):
		return filepath.Join(s.dir, scope), nil
	}
	return "", errors.New("media: bad document scope")
}

// SaveDoc keeps a document (its original bytes, of the given kind, and its
// text) and returns its id. For kind "txt" only the text is kept.
func (s *Store) SaveDoc(scope, kind string, data []byte, text string) (string, error) {
	if !docKindRe.MatchString(kind) {
		return "", errors.New("media: bad document kind")
	}
	if err := s.CheckSpace(int64(len(data) + len(text))); err != nil {
		return "", err
	}
	folder, err := s.docFolder(scope)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return "", err
	}
	id := ids.New()
	if err := writeAtomic(filepath.Join(folder, id+".txt"), []byte(text)); err != nil {
		return "", err
	}
	if kind == "txt" {
		return id, nil
	}
	if err := writeAtomic(filepath.Join(folder, id+"."+kind), data); err != nil {
		os.Remove(filepath.Join(folder, id+".txt"))
		return "", err
	}
	return id, nil
}

// DocPath finds a document's original file and its kind; for plain text
// documents, its text.
func (s *Store) DocPath(scope, id string) (string, string, error) {
	folder, err := s.docFolder(scope)
	if err != nil || !idRe.MatchString(id) {
		return "", "", ErrNotFound
	}
	matches, _ := filepath.Glob(filepath.Join(folder, id+".*"))
	for _, m := range matches {
		if strings.Count(filepath.Base(m), ".") != 1 {
			continue // notes kept beside it (<id>.desc.txt, <id>.vision.jpg)
		}
		ext := strings.TrimPrefix(filepath.Ext(m), ".")
		if ext != "txt" && docKindRe.MatchString(ext) {
			return m, ext, nil
		}
	}
	p := filepath.Join(folder, id+".txt")
	if _, err := os.Stat(p); err != nil {
		return "", "", ErrNotFound
	}
	return p, "txt", nil
}

// DocText reads a document's text.
func (s *Store) DocText(scope, id string) (string, error) {
	folder, err := s.docFolder(scope)
	if err != nil || !idRe.MatchString(id) {
		return "", ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(folder, id+".txt"))
	if err != nil {
		return "", ErrNotFound
	}
	return string(b), nil
}

// DeleteDoc removes a document and everything kept beside it.
func (s *Store) DeleteDoc(scope, id string) {
	folder, err := s.docFolder(scope)
	if err != nil || !idRe.MatchString(id) {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(folder, id+".*"))
	for _, m := range matches {
		os.Remove(m)
	}
}

// DeleteLab removes a person's document lab.
func (s *Store) DeleteLab(owner string) {
	if folder, err := s.docFolder("lab/" + owner); err == nil {
		os.RemoveAll(folder)
	}
}

// DeleteLibrary removes a bot's library.
func (s *Store) DeleteLibrary(bot string) {
	if folder, err := s.docFolder("library/" + bot); err == nil {
		os.RemoveAll(folder)
	}
}
