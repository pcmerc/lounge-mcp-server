package plugins

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxEntries   = 60000
	maxTotalSize = 1 << 30 // uncompressed, all entries together (what the zip claims; reads are capped again)
	MaxFileSize  = 1 << 20 // one text file we keep
)

// Archive is a downloaded repository (or the folder of it that was asked
// for), read lazily from its zip.
type Archive struct {
	files map[string]*zip.File // path inside the repository → entry
	names []string
	close func()
	read  int  // bytes of text read so far
	full  bool // MaxReadText reached: the rest was left out
}

// MaxReadText is how much text one repository may hand over in all (a
// listing is kept in memory until it's installed or forgotten).
const MaxReadText = 48 << 20

// Close removes the downloaded file.
func (a *Archive) Close() {
	if a != nil && a.close != nil {
		a.close()
		a.close = nil
	}
}

func cleanName(n string) (string, bool) {
	if n == "" || strings.Contains(n, "\\") || strings.HasPrefix(n, "/") || strings.ContainsRune(n, 0) {
		return "", false
	}
	c := path.Clean(n)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") || !utf8.ValidString(c) {
		return "", false
	}
	return c, true
}

func openArchive(zr *zip.Reader, subdir string) (*Archive, error) {
	if len(zr.File) > maxEntries {
		return nil, fmt.Errorf("that repository has %d files; the limit is %d", len(zr.File), maxEntries)
	}
	var total uint64
	top := ""
	sameTop := true
	entries := map[string]*zip.File{}
	for _, f := range zr.File {
		total += f.UncompressedSize64
		if total > maxTotalSize {
			return nil, fmt.Errorf("that repository is over %d MB unpacked", maxTotalSize>>20)
		}
		if f.Mode()&fs.ModeSymlink != 0 || f.Mode()&fs.ModeType != 0 && !f.Mode().IsDir() {
			continue // links and special files: never followed
		}
		name, ok := cleanName(strings.TrimSuffix(f.Name, "/"))
		if !ok {
			continue
		}
		first, _, _ := strings.Cut(name, "/")
		if top == "" {
			top = first
		} else if first != top {
			sameTop = false
		}
		if !strings.HasSuffix(f.Name, "/") {
			entries[name] = f
		}
	}
	a := &Archive{files: map[string]*zip.File{}}
	prefix := ""
	if sameTop && top != "" { // GitHub and friends put everything in "<repo>-<commit>/"
		prefix = top + "/"
	}
	if subdir != "" {
		prefix += subdir + "/"
	}
	for name, f := range entries {
		if prefix != "" {
			if !strings.HasPrefix(name, prefix) {
				continue
			}
			name = strings.TrimPrefix(name, prefix)
		}
		a.files[name] = f
		a.names = append(a.names, name)
	}
	if len(a.files) == 0 {
		if subdir != "" {
			return nil, fmt.Errorf("there's no folder %q in that repository", subdir)
		}
		return nil, errors.New("that repository is empty")
	}
	sort.Strings(a.names)
	return a, nil
}

// Names lists every file, sorted.
func (a *Archive) Names() []string { return a.names }

// Has reports whether a file exists.
func (a *Archive) Has(p string) bool { _, ok := a.files[p]; return ok }

// Size of a file (as the zip says).
func (a *Archive) Size(p string) int64 {
	if f, ok := a.files[p]; ok {
		return int64(f.UncompressedSize64)
	}
	return -1
}

var errNotText = errors.New("not a text file")

// Text reads a file as text (UTF-8, up to MaxFileSize).
func (a *Archive) Text(p string) (string, error) {
	f, ok := a.files[p]
	if !ok {
		return "", fs.ErrNotExist
	}
	if f.UncompressedSize64 > MaxFileSize {
		return "", fmt.Errorf("%s is over %d KB", p, MaxFileSize>>10)
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, MaxFileSize+1))
	if err != nil {
		return "", err
	}
	if len(b) > MaxFileSize {
		return "", fmt.Errorf("%s is over %d KB", p, MaxFileSize>>10)
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return "", errNotText
	}
	if a.read+len(b) > MaxReadText {
		a.full = true
		return "", fmt.Errorf("%s: the repository has more text than can be read at once", p)
	}
	a.read += len(b)
	return string(b), nil
}
