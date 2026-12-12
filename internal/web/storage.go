package web

// Admin → Storage: where the Lounge keeps things (accounts and chats, media,
// backups), what kind of disk each is on, its free space, and whether the
// Lounge can write there. Media and backups may be on a network share the
// host mounts (docker-compose.storage.yml); accounts and chats shouldn't be,
// since network filesystems don't lock files reliably.

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// StorageDir is one folder the Lounge keeps things in.
type StorageDir struct {
	Name string `json:"name"` // data, media, backups
	Path string `json:"path"`
}

func init() {
	methods["adminStorage"] = adminMethod((*Gateway).adminStorage)
	setLimit("adminStorage", 300, time.Hour)
}

type storageReport struct {
	StorageDir
	Kind     string `json:"kind,omitempty"` // local, nfs, smb, cifs, ...
	Network  bool   `json:"network"`
	Free     int64  `json:"free,omitempty"`
	Total    int64  `json:"total,omitempty"`
	Writable bool   `json:"writable"`
	Missing  bool   `json:"missing,omitempty"` // not made yet (its parent is checked instead)
	Error    string `json:"error,omitempty"`
	Warning  string `json:"warning,omitempty"`
}

func (g *Gateway) adminStorage(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	out := []storageReport{}
	for _, d := range g.storage {
		out = append(out, checkStorage(d))
	}
	return map[string]any{"folders": out, "store": g.storeKind}, nil
}

func checkStorage(d StorageDir) storageReport {
	r := storageReport{StorageDir: d}
	if abs, err := filepath.Abs(d.Path); err == nil {
		r.Path = abs
	}
	st, err := os.Stat(r.Path)
	if errors.Is(err, fs.ErrNotExist) {
		// Made when it's first needed (the first backup, say): check
		// where it will be made.
		parent := filepath.Dir(r.Path)
		if ps, perr := os.Stat(parent); perr == nil && ps.IsDir() {
			rep := checkStorage(StorageDir{Name: d.Name, Path: parent})
			rep.StorageDir, rep.Missing = StorageDir{Name: d.Name, Path: r.Path}, true
			return rep
		}
	}
	if err != nil {
		r.Error = "The folder isn't there or can't be read."
		return r
	}
	if !st.IsDir() {
		r.Error = "That isn't a folder."
		return r
	}
	kind, free, total, ok := fsInfo(r.Path)
	if ok {
		r.Kind, r.Free, r.Total = kind, free, total
		r.Network = kind == "nfs" || kind == "smb" || kind == "cifs"
	}
	// Can it write? A small file, made and deleted.
	if f, err := os.CreateTemp(r.Path, ".lounge-write-check-*"); err == nil {
		name := f.Name()
		_, werr := f.Write([]byte("ok"))
		cerr := f.Close()
		os.Remove(name)
		r.Writable = werr == nil && cerr == nil
	}
	if !r.Writable {
		r.Error = "The Lounge can't write here. Check the folder's owner and permissions (the container runs as uid 10001)."
	}
	if r.Network && d.Name == "data" {
		r.Warning = "Accounts and chats are on a network share. Network filesystems don't lock files reliably, so keep this folder on a local disk and put only media and backups on the share."
	}
	return r
}
