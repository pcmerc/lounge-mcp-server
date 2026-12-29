package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mcpserver/internal/ids"
)

// Shared files: what people share in a conversation that isn't a picture
// or a document (compressed files, programs, anything else). They're kept
// as they came, in <conversation>/files/<id>.bin, with the name they were
// shared under in <id>.name, for people to download; nothing here opens,
// unpacks or runs them. Downloads use the kept name, never one in a link,
// so a link can't turn a file into a program by renaming it.

// filesDir is a conversation's folder for shared files.
func (s *Store) filesDir(convID string) (string, error) {
	if !idRe.MatchString(convID) {
		return "", errors.New("media: bad conversation id")
	}
	return filepath.Join(s.dir, convID, "files"), nil
}

// SaveFile keeps a shared file under its name and returns its id.
func (s *Store) SaveFile(convID, name string, data []byte) (string, error) {
	if name == "" || len(name) > 255 || strings.ContainsAny(name, "/\\\x00") {
		return "", errors.New("media: bad file name")
	}
	if len(data) == 0 {
		return "", errors.New("that file is empty")
	}
	if len(data) > MaxUpload {
		return "", fmt.Errorf("files can be up to %d MB", MaxUpload>>20)
	}
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return "", err
	}
	dir, err := s.filesDir(convID)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	id := ids.New()
	if err := writeAtomic(filepath.Join(dir, id+".name"), []byte(name)); err != nil {
		return "", err
	}
	if err := writeAtomic(filepath.Join(dir, id+".bin"), data); err != nil {
		os.Remove(filepath.Join(dir, id+".name"))
		return "", err
	}
	return id, nil
}

// FilePath finds a shared file, and the name it was shared under.
func (s *Store) FilePath(convID, id string) (string, string, error) {
	if !idRe.MatchString(id) {
		return "", "", ErrNotFound
	}
	dir, err := s.filesDir(convID)
	if err != nil {
		return "", "", ErrNotFound
	}
	p := filepath.Join(dir, id+".bin")
	if _, err := os.Stat(p); err != nil {
		return "", "", ErrNotFound
	}
	name, err := os.ReadFile(filepath.Join(dir, id+".name"))
	if err != nil || len(name) == 0 {
		name = []byte("file")
	}
	return p, string(name), nil
}

// DeleteFile removes a shared file.
func (s *Store) DeleteFile(convID, id string) {
	if !idRe.MatchString(id) {
		return
	}
	if dir, err := s.filesDir(convID); err == nil {
		os.Remove(filepath.Join(dir, id+".bin"))
		os.Remove(filepath.Join(dir, id+".name"))
	}
}
