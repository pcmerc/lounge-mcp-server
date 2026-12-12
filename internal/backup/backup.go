// Package backup writes and reads the Lounge's backups: one .tar.gz with
// everything needed to bring a server back, whichever database it used.
//
//	manifest.json   what's inside, when, from which version
//	store.json      accounts, bots, conversations, messages, settings (chat.Dump)
//	memory.json     the MCP memory, when it's kept in a file
//	secret-key      only when asked for: the key that unlocks saved passwords
//	media/…         pictures, videos, voice clips, uploads, code session logs
//
// Restoring loads store.json into the store the server is set up with (the
// file store or MySQL), so a backup also moves a Lounge from one to the
// other.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mcpserver/internal/chat"
)

// Format is the archive layout version.
const Format = 1

// Manifest describes a backup.
type Manifest struct {
	Format        int            `json:"format"`
	CreatedAt     time.Time      `json:"created_at"`
	ServerVersion string         `json:"server_version"`
	Store         string         `json:"store"`  // where it came from: "file" or "mysql"
	Counts        map[string]int `json:"counts"` // users, bots, conversations, messages
	MediaFiles    int            `json:"media_files"`
	MediaBytes    int64          `json:"media_bytes"`
	HasMemory     bool           `json:"has_memory"`
	HasSecretKey  bool           `json:"has_secret_key"`
	// KeyID identifies the secret key the saved passwords were sealed with
	// (a hash, not the key), so a restore can tell whether they'll unlock.
	KeyID string `json:"key_id,omitempty"`
}

// KeyID is a short, one-way fingerprint of a secret key.
func KeyID(key []byte) string {
	if len(key) == 0 {
		return ""
	}
	h := sha256.Sum256(append([]byte("lounge secret key id\x00"), key...))
	return hex.EncodeToString(h[:8])
}

// Options says what to back up.
type Options struct {
	Store         chat.Dumper
	StoreKind     string
	MediaDir      string // "" = no media
	MemoryFile    string // "" = none
	SecretKey     []byte
	IncludeKey    bool // put the secret key in the archive
	ServerVersion string
}

// Write writes a backup to w.
func Write(ctx context.Context, w io.Writer, o Options) (Manifest, error) {
	d, err := o.Store.Dump(ctx)
	if err != nil {
		return Manifest{}, fmt.Errorf("reading the data: %w", err)
	}
	m := Manifest{Format: Format, CreatedAt: time.Now().UTC(), ServerVersion: o.ServerVersion, Store: o.StoreKind,
		Counts: d.Counts(), KeyID: KeyID(o.SecretKey)}

	// What media there is (counted up front: the manifest goes first).
	type file struct {
		rel  string
		size int64
		mode fs.FileMode
		mod  time.Time
	}
	var media []file
	if o.MediaDir != "" {
		err := filepath.WalkDir(o.MediaDir, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) && p == o.MediaDir {
					return fs.SkipDir
				}
				return err
			}
			if !e.Type().IsRegular() {
				return nil // folders are made as needed; links and others are skipped
			}
			info, err := e.Info()
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(o.MediaDir, p)
			media = append(media, file{filepath.ToSlash(rel), info.Size(), info.Mode().Perm(), info.ModTime()})
			return nil
		})
		if err != nil {
			return Manifest{}, fmt.Errorf("listing media: %w", err)
		}
	}
	sort.Slice(media, func(i, j int) bool { return media[i].rel < media[j].rel })
	for _, f := range media {
		m.MediaFiles++
		m.MediaBytes += f.size
	}
	var memData []byte
	if o.MemoryFile != "" {
		if b, err := os.ReadFile(o.MemoryFile); err == nil {
			memData, m.HasMemory = b, true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Manifest{}, err
		}
	}
	m.HasSecretKey = o.IncludeKey && len(o.SecretKey) > 0

	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed) // media is mostly compressed already
	tw := tar.NewWriter(gz)
	put := func(name string, b []byte, mode int64) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(b)), ModTime: m.CreatedAt, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}
	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := put("manifest.json", mb, 0o600); err != nil {
		return m, err
	}
	sb, err := json.Marshal(d)
	if err != nil {
		return m, err
	}
	if err := put("store.json", sb, 0o600); err != nil {
		return m, err
	}
	if m.HasMemory {
		if err := put("memory.json", memData, 0o600); err != nil {
			return m, err
		}
	}
	if m.HasSecretKey {
		if err := put("secret-key", o.SecretKey, 0o600); err != nil {
			return m, err
		}
	}
	for _, f := range media {
		if ctx.Err() != nil {
			return m, ctx.Err()
		}
		src, err := os.Open(filepath.Join(o.MediaDir, filepath.FromSlash(f.rel)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted meanwhile (the counts are then a file high)
		} else if err != nil {
			return m, err
		}
		st, err := src.Stat()
		if err != nil {
			src.Close()
			return m, err
		}
		err = tw.WriteHeader(&tar.Header{Name: "media/" + f.rel, Mode: int64(f.mode), Size: st.Size(), ModTime: f.mod, Typeflag: tar.TypeReg})
		if err == nil {
			_, err = io.CopyN(tw, src, st.Size())
		}
		src.Close()
		if err != nil {
			return m, fmt.Errorf("media/%s: %w", f.rel, err)
		}
	}
	if err := tw.Close(); err != nil {
		return m, err
	}
	return m, gz.Close()
}

// WriteFile writes a backup to path (via a temporary file, renamed when
// complete, so a half-written backup never has the final name).
func WriteFile(ctx context.Context, path string, o Options) (Manifest, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Manifest{}, err
	}
	tmp, err := os.CreateTemp(dir, ".backup-*")
	if err != nil {
		return Manifest{}, err
	}
	defer os.Remove(tmp.Name())
	m, err := Write(ctx, tmp, o)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return m, err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return m, err
	}
	return m, os.Rename(tmp.Name(), path)
}

// ---------------------------------------------------------------- restoring

// RestoreOptions says where a backup goes.
type RestoreOptions struct {
	Store         chat.Dumper
	MediaDir      string
	MemoryFile    string
	SecretKeyFile string // where to put the archive's key, if it has one
	CurrentKey    []byte // the key the server has now, to compare
	Replace       bool   // restore over existing data
}

// Result is what a restore did.
type Result struct {
	Manifest      Manifest
	MediaFiles    int
	KeyRestored   bool
	KeyMismatch   bool // saved passwords were sealed with a key this server doesn't have
	MemorySkipped bool // the backup has a memory file but this server keeps memory elsewhere
}

const maxStoreJSON = 4 << 30 // 4 GiB of conversations is plenty for this store

// Inspect reads a backup's manifest.
func Inspect(path string) (Manifest, error) {
	var m Manifest
	err := walk(path, func(h *tar.Header, r io.Reader) (bool, error) {
		if h.Name != "manifest.json" {
			return false, errors.New("not a Lounge backup (no manifest first)")
		}
		return false, json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&m)
	})
	if err == nil && m.Format == 0 {
		err = errors.New("not a Lounge backup")
	}
	return m, err
}

// Restore brings a backup back. It reads the archive twice: first the data,
// which is loaded in one go (so a broken archive changes nothing), then the
// files.
func Restore(ctx context.Context, path string, o RestoreOptions) (Result, error) {
	m, err := Inspect(path)
	if err != nil {
		return Result{}, err
	}
	if m.Format > Format {
		return Result{}, errors.New("this backup is from a newer version of the server; update first")
	}
	res := Result{Manifest: m}
	var d *chat.Dump
	err = walk(path, func(h *tar.Header, r io.Reader) (bool, error) {
		if h.Name != "store.json" {
			return true, nil
		}
		d = &chat.Dump{}
		if err := json.NewDecoder(io.LimitReader(r, maxStoreJSON)).Decode(d); err != nil {
			return false, fmt.Errorf("store.json: %w", err)
		}
		return false, nil
	})
	if err != nil {
		return res, err
	}
	if d == nil {
		return res, errors.New("the backup has no store.json")
	}
	if err := o.Store.Load(ctx, d, o.Replace); err != nil {
		if errors.Is(err, chat.ErrNotEmpty) {
			return res, errors.New("this server already has accounts or conversations; restore over them with -restore-replace (they'll be gone)")
		}
		return res, err
	}
	err = walk(path, func(h *tar.Header, r io.Reader) (bool, error) {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		switch {
		case h.Name == "memory.json":
			if o.MemoryFile == "" {
				res.MemorySkipped = true
				return true, nil
			}
			return true, writeFrom(o.MemoryFile, r, 0o600)
		case h.Name == "secret-key":
			if o.SecretKeyFile == "" {
				return true, nil
			}
			b, err := io.ReadAll(io.LimitReader(r, 4096))
			if err != nil {
				return false, err
			}
			if len(o.CurrentKey) > 0 && KeyID(o.CurrentKey) == KeyID(b) {
				return true, nil // the same key
			}
			if _, err := os.Stat(o.SecretKeyFile); err == nil && !o.Replace {
				res.KeyMismatch = true
				return true, nil // don't replace a key without being told to
			}
			if err := writeFrom(o.SecretKeyFile, strings.NewReader(string(b)), 0o600); err != nil {
				return false, err
			}
			res.KeyRestored = true
		case strings.HasPrefix(h.Name, "media/") && h.Typeflag == tar.TypeReg:
			if o.MediaDir == "" {
				return true, nil
			}
			rel, ok := safeRel(strings.TrimPrefix(h.Name, "media/"))
			if !ok {
				return false, fmt.Errorf("unsafe name in the backup: %q", h.Name)
			}
			if err := writeFrom(filepath.Join(o.MediaDir, rel), io.LimitReader(r, h.Size), 0o600); err != nil {
				return false, err
			}
			res.MediaFiles++
		}
		return true, nil
	})
	if m.KeyID != "" && !res.KeyRestored && KeyID(o.CurrentKey) != m.KeyID {
		res.KeyMismatch = true
	}
	return res, err
}

// safeRel cleans an archive path and refuses anything that would land
// outside its folder.
func safeRel(p string) (string, bool) {
	if p == "" || strings.Contains(p, "\\") || strings.ContainsRune(p, 0) {
		return "", false
	}
	c := path.Clean("/" + p)[1:]
	if c == "" || c != p || strings.HasPrefix(c, "../") {
		return "", false
	}
	return filepath.FromSlash(c), true
}

func writeFrom(dst string, r io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".restore-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// walk calls fn for each entry until it returns false.
func walk(path string, fn func(h *tar.Header, r io.Reader) (bool, error)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("not a Lounge backup (not a .tar.gz)")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the backup: %w", err)
		}
		more, err := fn(h, tr)
		if err != nil || !more {
			return err
		}
	}
}

// ---------------------------------------------------------------- keeping a few

// Name is a backup file name for a time.
func Name(t time.Time) string {
	return "lounge-" + t.UTC().Format("20060102-150405") + ".tar.gz"
}

// Prune keeps the newest keep backups in dir (by name) and deletes the rest.
func Prune(dir string, keep int) ([]string, error) {
	if keep < 1 {
		return nil, nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if n := e.Name(); e.Type().IsRegular() && strings.HasPrefix(n, "lounge-") && strings.HasSuffix(n, ".tar.gz") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var gone []string
	for len(names) > keep {
		if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
			return gone, err
		}
		gone = append(gone, names[0])
		names = names[1:]
	}
	return gone, nil
}
