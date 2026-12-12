package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"mcpserver/internal/ids"
)

// Encrypted files (pictures and documents in end-to-end encrypted chats) are
// bytes the server can't read. The browser uploads each one before sending
// its message; it waits in <conversation>/e2e/pending/ until the message is
// sent (CommitSealed), then moves to <conversation>/e2e/.

// MaxSealed is the largest encrypted file: an upload's limit plus room for
// the encryption's overhead.
const MaxSealed = MaxUpload + 1<<10

// sealedDir is a conversation's folder for encrypted files: sent ones, or
// ones waiting for their message (pending).
func (s *Store) sealedDir(convID string, pending bool) (string, error) {
	if !idRe.MatchString(convID) {
		return "", errors.New("media: bad conversation id")
	}
	d := filepath.Join(s.dir, convID, "e2e")
	if pending {
		d = filepath.Join(d, "pending")
	}
	return d, nil
}

// SaveSealed keeps an encrypted file until its message is sent, and returns
// its id.
func (s *Store) SaveSealed(convID string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("that file is empty")
	}
	if len(data) > MaxSealed {
		return "", fmt.Errorf("files can be up to %d MB", MaxUpload>>20)
	}
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return "", err
	}
	dir, err := s.sealedDir(convID, true)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	id := ids.New()
	if err := writeAtomic(filepath.Join(dir, id+".bin"), data); err != nil {
		return "", err
	}
	return id, nil
}

// SealedPath finds a sent encrypted file.
func (s *Store) SealedPath(convID, id string) (string, error) {
	if !idRe.MatchString(id) {
		return "", ErrNotFound
	}
	dir, err := s.sealedDir(convID, false)
	if err != nil {
		return "", ErrNotFound
	}
	p := filepath.Join(dir, id+".bin")
	if _, err := os.Stat(p); err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

// CommitSealed marks an uploaded encrypted file as sent with its message.
func (s *Store) CommitSealed(convID, id string) error {
	if !idRe.MatchString(id) {
		return ErrNotFound
	}
	from, err := s.sealedDir(convID, true)
	if err != nil {
		return err
	}
	to, _ := s.sealedDir(convID, false)
	if err := os.Rename(filepath.Join(from, id+".bin"), filepath.Join(to, id+".bin")); err != nil {
		return ErrNotFound
	}
	return nil
}

// DeleteSealed removes an encrypted file, sent or not.
func (s *Store) DeleteSealed(convID, id string) {
	if !idRe.MatchString(id) {
		return
	}
	for _, pending := range []bool{false, true} {
		if dir, err := s.sealedDir(convID, pending); err == nil {
			os.Remove(filepath.Join(dir, id+".bin"))
		}
	}
}
