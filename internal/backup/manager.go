package backup

// Manager keeps backups in a folder: made on a schedule, or when an admin
// asks, keeping the newest few.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Manager struct {
	Dir   string
	Every time.Duration // 0 = only when asked
	Keep  int
	// Options gives what to back up, each time (the key may be loaded later).
	Options func() Options
	Log     *log.Logger

	mu      sync.Mutex
	after   func(path string, info Info)
	running bool
	lastErr error
	lastAt  time.Time
}

// Info is one backup in the folder.
type Info struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Made     time.Time `json:"made"`
	Manifest *Manifest `json:"manifest,omitempty"`
}

// ErrBusy: a backup is being made already.
var ErrBusy = errors.New("a backup is being made right now; wait for it to finish")

// Now makes a backup and prunes old ones.
func (m *Manager) Now(ctx context.Context) (Info, error) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return Info{}, ErrBusy
	}
	m.running = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()
	name := Name(time.Now())
	path := filepath.Join(m.Dir, name)
	start := time.Now()
	man, err := WriteFile(ctx, path, m.Options())
	m.mu.Lock()
	m.lastErr, m.lastAt = err, time.Now()
	m.mu.Unlock()
	if err != nil {
		m.logf("backup failed: %v", err)
		return Info{}, err
	}
	st, _ := os.Stat(path)
	m.logf("backup: %s (%d messages, %d media files, %s) in %s", path, man.Counts["messages"], man.MediaFiles, humanBytes(st.Size()), time.Since(start).Round(time.Millisecond))
	if gone, err := Prune(m.Dir, m.Keep); err != nil {
		m.logf("backup: removing old backups: %v", err)
	} else if len(gone) > 0 {
		m.logf("backup: removed %d old backup(s), keeping %d", len(gone), m.Keep)
	}
	info := Info{Name: name, Size: st.Size(), Made: man.CreatedAt, Manifest: &man}
	m.mu.Lock()
	after := m.after
	m.mu.Unlock()
	if after != nil {
		go after(path, info) // an off-site copy: it may take long, and may fail on its own
	}
	return info, nil
}

// SetAfter sets what runs after each backup is made (in its own goroutine).
func (m *Manager) SetAfter(fn func(path string, info Info)) {
	m.mu.Lock()
	m.after = fn
	m.mu.Unlock()
}

// Run makes backups every m.Every until ctx ends. The first is due one
// interval after the newest one already in the folder (so restarts don't
// make extra ones).
func (m *Manager) Run(ctx context.Context) {
	if m.Every <= 0 {
		return
	}
	next := time.Now().Add(m.Every)
	if list, err := m.List(); err == nil && len(list) > 0 {
		next = list[0].Made.Add(m.Every)
	} else {
		next = time.Now().Add(time.Minute) // none yet: one soon after start
	}
	for {
		wait := time.Until(next)
		if wait < 0 {
			wait = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if _, err := m.Now(ctx); err != nil && !errors.Is(err, ErrBusy) && ctx.Err() == nil {
			next = time.Now().Add(min(m.Every, time.Hour)) // try again sooner
			continue
		}
		next = time.Now().Add(m.Every)
	}
}

// List lists the backups, newest first.
func (m *Manager) List() ([]Info, error) {
	ents, err := os.ReadDir(m.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range ents {
		n := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(n, "lounge-") || !strings.HasSuffix(n, ".tar.gz") {
			continue
		}
		st, err := e.Info()
		if err != nil {
			continue
		}
		i := Info{Name: n, Size: st.Size(), Made: st.ModTime().UTC()}
		if man, err := Inspect(filepath.Join(m.Dir, n)); err == nil {
			i.Manifest, i.Made = &man, man.CreatedAt
		}
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name > out[b].Name })
	return out, nil
}

// Status says how the last backup went.
func (m *Manager) Status() (running bool, at time.Time, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running, m.lastAt, m.lastErr
}

// Path is a backup's file, if name is one of them.
func (m *Manager) Path(name string) (string, error) {
	if name != filepath.Base(name) || !strings.HasPrefix(name, "lounge-") || !strings.HasSuffix(name, ".tar.gz") {
		return "", errors.New("no such backup")
	}
	p := filepath.Join(m.Dir, name)
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return "", errors.New("no such backup")
	}
	return p, nil
}

// Delete removes a backup.
func (m *Manager) Delete(name string) error {
	p, err := m.Path(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

func (m *Manager) logf(format string, args ...any) {
	if m.Log != nil {
		m.Log.Printf(format, args...)
	}
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
