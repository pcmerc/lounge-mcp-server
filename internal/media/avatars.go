package media

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpserver/internal/ids"
)

// Profile pictures (pictures, animated GIF/WebP and short clips) are kept in
// <dir>/avatars/ under random names, checked by their contents, not their
// name, so only real pictures and clips are served (no SVG or HTML).

const (
	// MaxAvatar is the largest profile picture.
	MaxAvatar = 8 << 20
	// MaxAvatarVideo is the largest profile clip.
	MaxAvatarVideo = 20 << 20
)

var avatarRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.(jpg|png|gif|webp|avif|mp4|webm)$`)

// ErrAvatarType is returned for files that aren't a picture or clip.
var ErrAvatarType = errors.New("use a JPG, PNG, GIF, WebP, AVIF, MP4, MOV or WebM file")

var avatarTypes = map[string]string{
	"jpg": "image/jpeg", "png": "image/png", "gif": "image/gif", "webp": "image/webp", "avif": "image/avif",
	"mp4": "video/mp4", "webm": "video/webm",
}

// IsAvatarName says whether s could name a saved profile picture.
func IsAvatarName(s string) bool { return avatarRe.MatchString(s) }

// IsVideo says whether a profile picture's name is a clip's.
func IsVideo(name string) bool {
	return strings.HasSuffix(name, ".mp4") || strings.HasSuffix(name, ".webm")
}

// AvatarType is the content type a profile picture is served with.
func AvatarType(name string) string {
	if t, ok := avatarTypes[strings.TrimPrefix(filepath.Ext(name), ".")]; ok {
		return t
	}
	return "application/octet-stream"
}

// SniffAvatar says what kind of picture or clip data is, by its contents.
// MOV and other MP4-family files are "mp4".
func SniffAvatar(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "jpg", nil
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "png", nil
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return "gif", nil
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "webp", nil
	case bytes.HasPrefix(data, []byte{0x1A, 0x45, 0xDF, 0xA3}): // EBML: WebM
		return "webm", nil
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		brand := string(data[8:12])
		switch brand {
		case "avif", "avis":
			return "avif", nil
		case "heic", "heix", "mif1", "msf1":
			return "", errors.New("HEIC photos aren't supported by browsers; export it as JPG first")
		}
		return "mp4", nil
	}
	return "", ErrAvatarType
}

// CheckAvatar checks an uploaded profile picture or clip: its kind, size
// and, for pictures, its dimensions.
func CheckAvatar(data []byte) error {
	ext, err := SniffAvatar(data)
	if err != nil {
		return err
	}
	if ext == "mp4" || ext == "webm" {
		if len(data) > MaxAvatarVideo {
			return errors.New("videos can be up to 20 MB")
		}
		return nil
	}
	if len(data) > MaxAvatar {
		return errors.New("pictures can be up to 8 MB")
	}
	if ext == "avif" {
		return nil // no decoder here to read its size
	}
	w, h, err := pictureSize(data, ext)
	if err != nil {
		return errors.New("that picture looks damaged and couldn't be read")
	}
	return CheckPixels(w, h)
}

// SaveAvatar keeps a profile picture or clip (checked with CheckAvatar) and
// returns its name. Pictures lose their metadata, like shared photos.
func (s *Store) SaveAvatar(data []byte) (string, error) {
	if err := CheckAvatar(data); err != nil {
		return "", err
	}
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return "", err
	}
	ext, _ := SniffAvatar(data)
	data = StripMetadata(data, ext)
	folder := filepath.Join(s.dir, "avatars")
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return "", err
	}
	name := ids.New() + "." + ext
	if err := writeAtomic(filepath.Join(folder, name), data); err != nil {
		return "", err
	}
	return name, nil
}

// AvatarPath finds a saved profile picture.
func (s *Store) AvatarPath(name string) (string, error) {
	if !IsAvatarName(name) {
		return "", ErrNotFound
	}
	p := filepath.Join(s.dir, "avatars", name)
	if _, err := os.Stat(p); err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

// DeleteAvatar removes a profile picture.
func (s *Store) DeleteAvatar(name string) error {
	if !IsAvatarName(name) {
		return ErrNotFound
	}
	err := os.Remove(filepath.Join(s.dir, "avatars", name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// PruneAvatars removes profile pictures older than age that inUse says no
// profile uses (uploads never saved to a profile), and says how many.
func (s *Store) PruneAvatars(age time.Duration, inUse func(name string) bool) (int, error) {
	folder := filepath.Join(s.dir, "avatars")
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-age)
	n := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !IsAvatarName(name) || inUse(name) {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if os.Remove(filepath.Join(folder, name)) == nil {
			n++
		}
	}
	return n, nil
}
