// Package activity keeps the admins' activity log: who signed in (or tried
// to), and who changed what (accounts, settings, providers, links,
// backups...). It's a JSON-lines file, one entry per line, so it costs one
// small append per entry whatever store the server uses. When it passes
// MaxBytes it's renamed to .1 (the older .1 to .2, and so on, keeping Keep).
//
// Entries never hold secrets: callers pass names and ids, not passwords or
// keys.
package activity

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Entry is one thing that happened.
type Entry struct {
	At     time.Time         `json:"at"`
	Who    string            `json:"who,omitempty"`    // the account that did it ("" = not signed in)
	IP     string            `json:"ip,omitempty"`     // where from
	Action string            `json:"action"`           // e.g. "sign-in", "adminSaveProvider"
	Target string            `json:"target,omitempty"` // what it was done to: an account, a name
	Detail map[string]string `json:"detail,omitempty"`
	OK     bool              `json:"ok"`
	Error  string            `json:"error,omitempty"`
}

type Log struct {
	Path     string
	MaxBytes int64 // rotate past this (default 10 MB)
	Keep     int   // rotated files kept (default 3)

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open opens (or creates) the log file.
func Open(path string) (*Log, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	l := &Log{Path: path, MaxBytes: 10 << 20, Keep: 3}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Log) open() error {
	f, err := os.OpenFile(l.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, st.Size()
	return nil
}

// Add appends an entry. It never fails the caller: a write error is
// returned for logging only.
func (l *Log) Add(e Entry) error {
	if l == nil {
		return nil
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return fmt.Errorf("activity log closed")
	}
	if l.size+int64(len(b)) > l.MaxBytes {
		l.rotate()
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return err
}

// rotate moves the file to .1 (and older ones along). Called locked.
func (l *Log) rotate() {
	l.f.Close()
	// Older files may not exist yet, and if the current one can't be moved
	// it is reopened and grows: neither is worth failing a write for.
	for i := l.Keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", l.Path, i), fmt.Sprintf("%s.%d", l.Path, i+1))
	}
	_ = os.Rename(l.Path, l.Path+".1")
	os.Remove(fmt.Sprintf("%s.%d", l.Path, l.Keep+1))
	if err := l.open(); err != nil {
		l.f = nil
	}
}

func (l *Log) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// Filter narrows a listing.
type Filter struct {
	Who    string // the account (exact)
	Text   string // anywhere in the entry (case-insensitive)
	Failed bool   // only what failed
	Before time.Time
	Limit  int
}

// Read lists entries, newest first.
func (l *Log) Read(f Filter) ([]Entry, error) {
	if l == nil {
		return nil, nil
	}
	if f.Limit <= 0 || f.Limit > 2000 {
		f.Limit = 200
	}
	text := strings.ToLower(f.Text)
	var out []Entry
	files := []string{l.Path}
	for i := 1; i <= l.Keep; i++ {
		files = append(files, fmt.Sprintf("%s.%d", l.Path, i))
	}
	l.mu.Lock() // a rotation mid-read would move the files under us
	defer l.mu.Unlock()
	for _, path := range files {
		fh, err := os.Open(path)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return out, err
		}
		var batch []Entry
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Bytes()
			if text != "" && !strings.Contains(strings.ToLower(string(line)), text) {
				continue
			}
			var e Entry
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			if f.Who != "" && e.Who != f.Who || f.Failed && e.OK || !f.Before.IsZero() && !e.At.Before(f.Before) {
				continue
			}
			batch = append(batch, e)
		}
		fh.Close()
		sort.SliceStable(batch, func(i, j int) bool { return batch[i].At.After(batch[j].At) })
		out = append(out, batch...)
		if len(out) >= f.Limit {
			return out[:f.Limit], nil
		}
	}
	return out, nil
}

// Prune drops entries from before cutoff: rotated files whose newest entry
// is older go whole, and the current file is rewritten without its old
// lines. It returns how many entries went (whole files count as one each).
func (l *Log) Prune(cutoff time.Time) (int, error) {
	if l == nil {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for i := 1; i <= l.Keep+1; i++ {
		p := fmt.Sprintf("%s.%d", l.Path, i)
		if st, err := os.Stat(p); err == nil && st.ModTime().Before(cutoff) {
			if os.Remove(p) == nil {
				n++
			}
		}
	}
	if l.f == nil {
		return n, nil
	}
	in, err := os.Open(l.Path)
	if err != nil {
		return n, err
	}
	tmp := l.Path + ".prune"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		in.Close()
		return n, err
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	dropped := 0
	var werr error
	for sc.Scan() {
		var e struct {
			At time.Time `json:"at"`
		}
		line := sc.Bytes()
		if json.Unmarshal(line, &e) == nil && e.At.Before(cutoff) {
			dropped++
			continue
		}
		if _, werr = out.Write(append(line, '\n')); werr != nil {
			break // don't swap in a copy that's missing lines
		}
	}
	in.Close()
	err = sc.Err()
	if err == nil {
		err = werr
	}
	if err != nil || dropped == 0 {
		out.Close()
		os.Remove(tmp)
		return n, err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return n, err
	}
	l.f.Close()
	if err := os.Rename(tmp, l.Path); err != nil {
		os.Remove(tmp)
	}
	if err := l.open(); err != nil {
		l.f = nil
		return n + dropped, err
	}
	return n + dropped, nil
}
