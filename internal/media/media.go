// Package media keeps the files conversations make and share on disk:
// generated and uploaded pictures, video clips, spoken audio, documents,
// project files, encrypted files and profile pictures.
//
// Everything lives under one folder, mostly one subfolder per conversation:
//
//	<dir>/<conversation>/<id>.png|jpg|gif|webp|mp4|webm   pictures and clips
//	<dir>/<conversation>/<id>.desc.txt, <id>.text.txt     what a model saw, the text in it
//	<dir>/<conversation>/<id>.vision.jpg                  the copy shown to models
//	<dir>/<conversation>/audio-<message>-<hash>.wav       read-aloud audio
//	<dir>/<conversation>/docs/<id>.<kind>, <id>.txt       documents and their text
//	<dir>/<conversation>/files/<sha256>                   project file contents
//	<dir>/<conversation>/e2e/[pending/]<id>.bin           end-to-end encrypted files
//	<dir>/library|lab|mine|coll/<name>/<id>.<kind>        documents outside conversations
//	<dir>/avatars/<id>.<ext>                              profile pictures and clips
//
// Names on disk are always made here (random ids, hashes) or checked against
// strict patterns, so nothing a client sends can reach outside the folder.
package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"mcpserver/internal/ids"
)

var idRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ErrNotFound is returned for a file that doesn't exist (or a name that
// couldn't be one).
var ErrNotFound = errors.New("image not found")

// Store keeps media files in a folder.
type Store struct {
	dir string
}

// New opens (and creates, if needed) the media folder.
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("media: directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("media: %w", err)
	}
	return &Store{dir: abs}, nil
}

// Dir is the media folder's absolute path.
func (s *Store) Dir() string { return s.dir }

// SavePNG keeps a generated picture for a conversation and returns its id.
func (s *Store) SavePNG(convID string, data []byte) (string, error) {
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return "", err
	}
	if !idRe.MatchString(convID) {
		return "", errors.New("media: bad conversation id")
	}
	folder := filepath.Join(s.dir, convID)
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return "", err
	}
	id := ids.New()
	tmp, err := os.CreateTemp(folder, ".upload-*")
	if err != nil {
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(folder, id+".png")); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return id, nil
}

// Path finds a generated (PNG) picture.
func (s *Store) Path(convID, imageID string) (string, error) {
	if !idRe.MatchString(convID) || !idRe.MatchString(imageID) {
		return "", ErrNotFound
	}
	p := filepath.Join(s.dir, convID, imageID+".png")
	if _, err := os.Stat(p); err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

// audioKeyRe matches a read-aloud key: the message's id and a hash of what
// was read (text and voice), so a changed message or voice gets new audio.
var audioKeyRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}-[0-9a-f]{12}$`)

// SaveAudio keeps spoken audio (WAV) for a message.
func (s *Store) SaveAudio(convID, key string, data []byte) error {
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return err
	}
	if !idRe.MatchString(convID) || !audioKeyRe.MatchString(key) {
		return errors.New("media: bad audio key")
	}
	folder := filepath.Join(s.dir, convID)
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(folder, ".audio-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(folder, "audio-"+key+".wav"))
}

// AudioPath finds spoken audio saved with SaveAudio.
func (s *Store) AudioPath(convID, key string) (string, error) {
	if !idRe.MatchString(convID) || !audioKeyRe.MatchString(key) {
		return "", ErrNotFound
	}
	p := filepath.Join(s.dir, convID, "audio-"+key+".wav")
	if _, err := os.Stat(p); err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

// DeleteConversation removes everything kept for a conversation.
func (s *Store) DeleteConversation(convID string) error {
	if !idRe.MatchString(convID) {
		return nil
	}
	return os.RemoveAll(filepath.Join(s.dir, convID))
}
