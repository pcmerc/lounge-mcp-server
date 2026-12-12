package media

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// Project files are kept by content: each version of a file is a blob named
// by its SHA-256 under <conversation>/files/, so unchanged files cost nothing
// to keep again and earlier versions stay readable.

var shaRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SaveBlob keeps file contents for a conversation and returns their SHA-256.
func (s *Store) SaveBlob(convID string, data []byte) (string, error) {
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return "", err
	}
	if !idRe.MatchString(convID) {
		return "", errors.New("media: bad conversation id")
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	folder := filepath.Join(s.dir, convID, "files")
	final := filepath.Join(folder, sha)
	if _, err := os.Stat(final); err == nil {
		return sha, nil // already kept
	}
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(folder, ".blob-*")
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
	if err := os.Rename(tmp.Name(), final); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return sha, nil
}

// BlobPath finds contents saved with SaveBlob.
func (s *Store) BlobPath(convID, sha string) (string, error) {
	if !idRe.MatchString(convID) || !shaRe.MatchString(sha) {
		return "", ErrNotFound
	}
	p := filepath.Join(s.dir, convID, "files", sha)
	if _, err := os.Stat(p); err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

// Blob reads contents saved with SaveBlob.
func (s *Store) Blob(convID, sha string) ([]byte, error) {
	p, err := s.BlobPath(convID, sha)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}
