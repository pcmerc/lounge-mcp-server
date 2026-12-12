package chat

// FileStore keeps everything in memory, like MemStore, and also on disk, in
// a folder: snapshot.json (everything, as of the last tidy-up) and
// journal.jsonl (each change since, one line each, written and flushed to
// disk before the change is reported done). Starting up reads the snapshot
// and replays the journal; when the journal grows past a size, the store
// writes a fresh snapshot (to a temporary file, then renamed over the old
// one, so a crash never leaves half a snapshot) and starts an empty
// journal.
//
// It's meant for one server with up to a few dozen people. Changes are
// written one at a time; reads are served from memory.
//
// Flushing to disk is shared ("group commit"): a change appends its line
// and then waits until a flush covers it. While one flush runs, the changes
// that arrive meanwhile queue their lines, and the next flush covers all of
// them at once. No change is reported done before its line is on disk.
//
// What a journal line holds is the state a change produced (a user as it
// is now, a message with its id and number), not the call that made it, so
// replaying it gives back exactly the same ids, numbers and times.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/memory"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

const (
	snapshotName   = "snapshot.json"
	journalName    = "journal.jsonl"
	defaultCompact = 32 << 20 // a fresh snapshot when the journal passes this
)

// compactAtBytes is when the journal is folded into a fresh snapshot (a
// variable for tests).
var compactAtBytes int64 = defaultCompact

type FileStore struct {
	*MemStore
	dir     string
	mu      sync.Mutex // one change at a time, so the journal's order is memory's order
	journal *os.File
	size    int64
	broken  error // a failed write: refuse changes rather than lose them silently
	unlock  func()

	// group commit (see the top of the file); all under mu
	written uint64     // lines appended so far
	synced  uint64     // lines known to be on disk
	syncing bool       // a flush is running (without mu)
	flushed *sync.Cond // signalled when a flush ends
	flushes uint64     // flushes done (tests)
}

// journal line
type jline struct {
	Op   string          `json:"op"`
	Key  string          `json:"k,omitempty"`
	Key2 string          `json:"k2,omitempty"`
	Key3 string          `json:"k3,omitempty"`
	IDs  []string        `json:"ids,omitempty"`
	At   *time.Time      `json:"at,omitempty"`
	V    json.RawMessage `json:"v,omitempty"`
}

// OpenFileStore opens (or creates) the store in dir.
func OpenFileStore(dir string, e memory.Embedder) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	f := &FileStore{MemStore: NewMemStore(e), dir: dir, unlock: unlock}
	f.flushed = sync.NewCond(&f.mu)
	ok := false
	defer func() {
		if !ok {
			unlock()
		}
	}()
	if b, err := os.ReadFile(filepath.Join(dir, snapshotName)); err == nil {
		var d Dump
		if err := json.Unmarshal(b, &d); err != nil {
			return nil, fmt.Errorf("%s: %w (restore it from a backup, or move it away to start empty)", filepath.Join(dir, snapshotName), err)
		}
		if err := f.MemStore.Load(context.Background(), &d, true); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	n, err := f.replay()
	if err != nil {
		return nil, err
	}
	if n > 0 { // start from a fresh snapshot
		if err := f.compactLocked(); err != nil {
			return nil, err
		}
	}
	if f.journal == nil {
		if err := f.openJournal(); err != nil {
			return nil, err
		}
	}
	ok = true
	return f, nil
}

// Dir is where the files are.
func (f *FileStore) Dir() string { return f.dir }

// Close flushes and closes the journal.
func (f *FileStore) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waitIdle()
	if f.journal == nil {
		if f.unlock != nil {
			f.unlock()
			f.unlock = nil
		}
		return nil
	}
	err := f.journal.Sync()
	if err == nil {
		f.synced = f.written
	}
	f.flushed.Broadcast()
	if cerr := f.journal.Close(); err == nil {
		err = cerr
	}
	f.journal = nil
	if f.unlock != nil {
		f.unlock()
		f.unlock = nil
	}
	return err
}

func (f *FileStore) openJournal() error {
	j, err := os.OpenFile(filepath.Join(f.dir, journalName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := j.Stat()
	if err != nil {
		j.Close()
		return err
	}
	f.journal, f.size = j, st.Size()
	return nil
}

// replay applies the journal; a last line cut short by a crash is dropped.
func (f *FileStore) replay() (int, error) {
	path := filepath.Join(f.dir, journalName)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	n := 0
	r := bufio.NewReader(bytes.NewReader(b))
	for line := 1; ; line++ {
		raw, err := r.ReadBytes('\n')
		if err == io.EOF {
			if len(bytes.TrimSpace(raw)) > 0 {
				break // cut off mid-write: the change was never reported done
			}
			break
		}
		if err != nil {
			return n, err
		}
		var l jline
		if err := json.Unmarshal(raw, &l); err != nil {
			return n, fmt.Errorf("%s line %d: %w", path, line, err)
		}
		if err := f.apply(l); err != nil {
			return n, fmt.Errorf("%s line %d (%s): %w", path, line, l.Op, err)
		}
		n++
	}
	return n, nil
}

// write appends a line and returns once it's on disk. Called with f.mu
// held, and returns with it held, but lets go of it while waiting for the
// disk, so other changes can queue their lines behind this one (that's why
// every change calls it last).
func (f *FileStore) write(l jline) error {
	if f.broken != nil {
		return f.broken
	}
	if f.journal == nil {
		return errors.New("the store is closed")
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if _, err := f.journal.Write(b); err != nil {
		f.broken = fmt.Errorf("couldn't save to %s: %w", f.dir, err)
		return f.broken
	}
	f.written++
	mine := f.written
	f.size += int64(len(b))
	if f.size > compactAtBytes && !f.syncing {
		// The fresh snapshot (flushed to disk) holds this change and every
		// one before it. A failure leaves the journal as it is.
		_ = f.compactLocked()
	}
	return f.waitSynced(mine)
}

// waitSynced returns once line n is on disk: the first caller to find no
// flush running starts one, for everything appended so far; the others
// wait for it, and start the next if theirs came too late for it.
func (f *FileStore) waitSynced(n uint64) error {
	for f.synced < n {
		if f.broken != nil {
			return f.broken
		}
		if f.syncing {
			f.flushed.Wait()
			continue
		}
		j, upTo := f.journal, f.written
		if j == nil {
			return errors.New("the store is closed")
		}
		f.syncing = true
		f.mu.Unlock()
		err := j.Sync()
		f.mu.Lock()
		f.syncing = false
		f.flushes++
		if err != nil && f.broken == nil {
			f.broken = fmt.Errorf("couldn't save to %s: %w", f.dir, err)
		} else if err == nil && upTo > f.synced {
			f.synced = upTo
		}
		f.flushed.Broadcast()
	}
	return nil
}

// waitIdle waits (with f.mu held) until no flush is running, before the
// journal file is swapped or closed.
func (f *FileStore) waitIdle() {
	for f.syncing {
		f.flushed.Wait()
	}
}

// Compact writes a fresh snapshot and empties the journal.
func (f *FileStore) Compact() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.compactLocked()
}

func (f *FileStore) compactLocked() error {
	f.waitIdle()
	d, err := f.MemStore.Dump(context.Background())
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(f.dir, snapshotName), d); err != nil {
		return err
	}
	if f.journal != nil {
		f.journal.Close()
		f.journal = nil
	}
	if err := os.WriteFile(filepath.Join(f.dir, journalName), nil, 0o600); err != nil {
		return err
	}
	syncDir(f.dir)
	if err := f.openJournal(); err != nil {
		return err
	}
	f.synced = f.written // all in the snapshot, which is on disk
	return nil
}

func writeFileAtomic(path string, v any) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	w := bufio.NewWriterSize(tmp, 1<<20)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		tmp.Close()
		return err
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir makes a rename in dir durable where it can; it's best effort.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// Load replaces everything (a restore) and writes it straight to a fresh
// snapshot.
func (f *FileStore) Load(ctx context.Context, d *Dump, replace bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.Load(ctx, d, replace); err != nil {
		return err
	}
	return f.compactLocked()
}

// ---------------------------------------------------------------- recording changes

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// set records an entity as it is now.
func (f *FileStore) set(op, key string, v any) error {
	return f.write(jline{Op: op, Key: key, V: raw(v)})
}

func (f *FileStore) del(op string, keys ...string) error {
	l := jline{Op: op}
	if len(keys) > 0 {
		l.Key = keys[0]
	}
	if len(keys) > 1 {
		l.Key2 = keys[1]
	}
	if len(keys) > 2 {
		l.Key3 = keys[2]
	}
	return f.write(l)
}

// snapshot reads under the memory store's lock.
func (f *FileStore) read(fn func(s *MemStore)) {
	f.MemStore.mu.RLock()
	defer f.MemStore.mu.RUnlock()
	fn(f.MemStore)
}

func (f *FileStore) convNow(id string) (ConversationRecord, bool) {
	var r ConversationRecord
	ok := false
	f.read(func(s *MemStore) {
		if c, found := s.convs[id]; found {
			r, ok = convRecord(*cloneConv(*c)), true
		}
	})
	return r, ok
}

func (f *FileStore) userNow(id string) (UserRecord, bool) {
	var r UserRecord
	ok := false
	f.read(func(s *MemStore) {
		if u, found := s.users[id]; found {
			r, ok = userRecord(u), true
		}
	})
	return r, ok
}

// apply replays one line onto the memory store.
func (f *FileStore) apply(l jline) error {
	s := f.MemStore
	ctx := context.Background()
	un := func(v any) error { return json.Unmarshal(l.V, v) }
	switch l.Op {
	case "bot":
		var b Bot
		if err := un(&b); err != nil {
			return err
		}
		s.mu.Lock()
		s.bots[b.Name] = cloneBot(b)
		s.mu.Unlock()
	case "bot-":
		return ignoreMissing(s.DeleteBot(ctx, l.Key))
	case "img":
		var c imagegen.Config
		if err := un(&c); err != nil {
			return err
		}
		s.mu.Lock()
		s.gens[c.Name] = c
		s.mu.Unlock()
	case "img-":
		return ignoreMissing(s.DeleteImageBackend(ctx, l.Key))
	case "tts":
		var c tts.Config
		if err := un(&c); err != nil {
			return err
		}
		s.mu.Lock()
		s.voices[c.Name] = c
		s.mu.Unlock()
	case "tts-":
		return ignoreMissing(s.DeleteTTSBackend(ctx, l.Key))
	case "stt":
		var c stt.Config
		if err := un(&c); err != nil {
			return err
		}
		s.mu.Lock()
		s.listeners[c.Name] = c
		s.mu.Unlock()
	case "stt-":
		return ignoreMissing(s.DeleteSTTBackend(ctx, l.Key))
	case "vid":
		var c videogen.Config
		if err := un(&c); err != nil {
			return err
		}
		s.mu.Lock()
		s.films[c.Name] = c
		s.mu.Unlock()
	case "vid-":
		return ignoreMissing(s.DeleteVideoBackend(ctx, l.Key))
	case "user":
		var r UserRecord
		if err := un(&r); err != nil {
			return err
		}
		s.mu.Lock()
		s.users[r.ID] = r.user()
		s.mu.Unlock()
	case "user-":
		return ignoreMissing(s.DeleteUser(ctx, l.Key))
	case "token":
		var t TokenRecord
		if err := un(&t); err != nil {
			return err
		}
		s.mu.Lock()
		s.tokens[t.Hash] = t.Token
		s.mu.Unlock()
	case "token-":
		return ignoreMissing(s.DeleteToken(ctx, l.Key))
	case "tokens-":
		return ignoreMissing(s.DeleteUserTokens(ctx, l.Key, l.Key2))
	case "set":
		var v string
		if err := un(&v); err != nil {
			return err
		}
		return s.SetSetting(ctx, l.Key, v)
	case "rec":
		var v string
		if err := un(&v); err != nil {
			return err
		}
		return s.PutRecord(ctx, l.Key, l.Key2, v)
	case "rec-":
		return s.DeleteRecord(ctx, l.Key, l.Key2)
	case "recs-":
		return s.DeleteRecords(ctx, l.Key, l.Key2)
	case "usage":
		var r UsageRow
		if err := un(&r); err != nil {
			return err
		}
		s.mu.Lock()
		s.usage[r.Scope+"|"+r.Period] = r
		s.mu.Unlock()
	case "usage-":
		return ignoreMissing(s.DeleteUsage(ctx, l.Key))
	case "conv":
		var r ConversationRecord
		if err := un(&r); err != nil {
			return err
		}
		c := r.conv()
		s.mu.Lock()
		s.convs[c.ID] = cloneConv(c)
		if c.DirectKey != "" {
			s.direct[c.DirectKey] = c.ID
		}
		s.mu.Unlock()
	case "conv-":
		return ignoreMissing(s.DeleteConversation(ctx, l.Key))
	case "uarch":
		var m map[string]time.Time
		if err := un(&m); err != nil {
			return err
		}
		s.mu.Lock()
		if len(m) == 0 {
			delete(s.archived, l.Key)
		} else {
			s.archived[l.Key] = m
		}
		s.mu.Unlock()
	case "auto":
		var a AutoReply
		if err := un(&a); err != nil {
			return err
		}
		s.mu.Lock()
		s.autos[a.key()] = a
		s.mu.Unlock()
	case "auto-":
		return ignoreMissing(s.DeleteAutoReply(ctx, l.Key, l.Key2, l.Key3))
	case "msg":
		var m Message
		if err := un(&m); err != nil {
			return err
		}
		var vec []float32
		if m.Kind == MsgMessage {
			vec = s.embedder.Embed(m.Content)
		}
		s.mu.Lock()
		if c, ok := s.convs[m.ConversationID]; ok {
			m.Vector, m.vec = nil, compactOf(vec)
			s.msgs[m.ConversationID] = append(s.msgs[m.ConversationID], m)
			s.seq = max(s.seq, m.Seq)
			if m.CreatedAt.After(c.UpdatedAt) {
				c.UpdatedAt = m.CreatedAt
			}
		}
		s.mu.Unlock()
	case "msgu":
		var m Message
		if err := un(&m); err != nil {
			return err
		}
		_, err := s.UpdateMessage(ctx, m)
		return ignoreMissing(err)
	case "msg-":
		_, err := s.DeleteMessages(ctx, l.Key, l.IDs)
		return ignoreMissing(err)
	default:
		return fmt.Errorf("unknown change %q (from a newer version?)", l.Op)
	}
	return nil
}

func ignoreMissing(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// ---------------------------------------------------------------- the changes

func (f *FileStore) UpsertBot(ctx context.Context, b Bot) (Bot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.UpsertBot(ctx, b)
	if err != nil {
		return out, err
	}
	return out, f.set("bot", out.Name, out)
}

func (f *FileStore) DeleteBot(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteBot(ctx, name); err != nil {
		return err
	}
	return f.del("bot-", name)
}

func (f *FileStore) UpsertImageBackend(ctx context.Context, c imagegen.Config) (imagegen.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.UpsertImageBackend(ctx, c)
	if err != nil {
		return out, err
	}
	return out, f.set("img", out.Name, out)
}

func (f *FileStore) DeleteImageBackend(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteImageBackend(ctx, name); err != nil {
		return err
	}
	return f.del("img-", name)
}

func (f *FileStore) UpsertTTSBackend(ctx context.Context, c tts.Config) (tts.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.UpsertTTSBackend(ctx, c)
	if err != nil {
		return out, err
	}
	return out, f.set("tts", out.Name, out)
}

func (f *FileStore) DeleteTTSBackend(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteTTSBackend(ctx, name); err != nil {
		return err
	}
	return f.del("tts-", name)
}

func (f *FileStore) UpsertSTTBackend(ctx context.Context, c stt.Config) (stt.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.UpsertSTTBackend(ctx, c)
	if err != nil {
		return out, err
	}
	return out, f.set("stt", out.Name, out)
}

func (f *FileStore) DeleteSTTBackend(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteSTTBackend(ctx, name); err != nil {
		return err
	}
	return f.del("stt-", name)
}

func (f *FileStore) UpsertVideoBackend(ctx context.Context, c videogen.Config) (videogen.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.UpsertVideoBackend(ctx, c)
	if err != nil {
		return out, err
	}
	return out, f.set("vid", out.Name, out)
}

func (f *FileStore) DeleteVideoBackend(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteVideoBackend(ctx, name); err != nil {
		return err
	}
	return f.del("vid-", name)
}

// userChanged records a user as they are now.
func (f *FileStore) userChanged(id string) error {
	if r, ok := f.userNow(id); ok {
		return f.set("user", id, r)
	}
	return nil
}

func (f *FileStore) CreateUser(ctx context.Context, u User) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.CreateUser(ctx, u)
	if err != nil {
		return out, err
	}
	return out, f.userChanged(out.ID)
}

func (f *FileStore) UpdateUser(ctx context.Context, u User) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.UpdateUser(ctx, u)
	if err != nil {
		return out, err
	}
	return out, f.userChanged(out.ID)
}

func (f *FileStore) SetUserAdmin(ctx context.Context, id string, admin bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.SetUserAdmin(ctx, id, admin); err != nil {
		return err
	}
	return f.userChanged(id)
}

func (f *FileStore) SetUserPassword(ctx context.Context, id, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.SetUserPassword(ctx, id, hash); err != nil {
		return err
	}
	return f.userChanged(id)
}

func (f *FileStore) SetUserEmail(ctx context.Context, id, email string, verified bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.SetUserEmail(ctx, id, email, verified); err != nil {
		return err
	}
	return f.userChanged(id)
}

func (f *FileStore) DeleteUser(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteUser(ctx, id); err != nil {
		return err
	}
	return f.del("user-", id)
}

func (f *FileStore) SaveToken(ctx context.Context, t Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.SaveToken(ctx, t); err != nil {
		return err
	}
	var saved Token
	f.read(func(s *MemStore) { saved = s.tokens[t.Hash] })
	return f.set("token", t.Hash, TokenRecord{Token: saved, Hash: t.Hash})
}

func (f *FileStore) DeleteToken(ctx context.Context, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteToken(ctx, hash); err != nil {
		return err
	}
	return f.del("token-", hash)
}

func (f *FileStore) DeleteUserTokens(ctx context.Context, kind, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteUserTokens(ctx, kind, userID); err != nil {
		return err
	}
	return f.del("tokens-", kind, userID)
}

func (f *FileStore) SetSetting(ctx context.Context, name, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.SetSetting(ctx, name, value); err != nil {
		return err
	}
	return f.set("set", name, value)
}

func (f *FileStore) PutRecord(ctx context.Context, kind, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.PutRecord(ctx, kind, key, value); err != nil {
		return err
	}
	return f.write(jline{Op: "rec", Key: kind, Key2: key, V: raw(value)})
}

func (f *FileStore) DeleteRecord(ctx context.Context, kind, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteRecord(ctx, kind, key); err != nil {
		return err
	}
	return f.del("rec-", kind, key)
}

func (f *FileStore) DeleteRecords(ctx context.Context, kind, prefix string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteRecords(ctx, kind, prefix); err != nil {
		return err
	}
	return f.del("recs-", kind, prefix)
}

func (f *FileStore) AddUsage(ctx context.Context, scope, period string, in, out int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.AddUsage(ctx, scope, period, in, out); err != nil {
		return err
	}
	r, _ := f.MemStore.GetUsage(ctx, scope, period)
	return f.set("usage", scope+"|"+period, r)
}

func (f *FileStore) DeleteUsage(ctx context.Context, scope string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteUsage(ctx, scope); err != nil {
		return err
	}
	return f.del("usage-", scope)
}

// convChanged records a conversation as it is now.
func (f *FileStore) convChanged(id string) error {
	if r, ok := f.convNow(id); ok {
		return f.set("conv", id, r)
	}
	return nil
}

func (f *FileStore) CreateConversation(ctx context.Context, c Conversation) (Conversation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.CreateConversation(ctx, c)
	if err != nil {
		return out, err
	}
	return out, f.convChanged(out.ID)
}

func (f *FileStore) AddParticipant(ctx context.Context, convID string, p Participant) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.AddParticipant(ctx, convID, p); err != nil {
		return err
	}
	return f.convChanged(convID)
}

func (f *FileStore) RemoveParticipant(ctx context.Context, convID, kind, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.RemoveParticipant(ctx, convID, kind, id); err != nil {
		return err
	}
	return f.convChanged(convID)
}

func (f *FileStore) DeleteConversation(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteConversation(ctx, id); err != nil {
		return err
	}
	return f.del("conv-", id)
}

func (f *FileStore) SetConversationArchived(ctx context.Context, id string, at *time.Time, by string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.SetConversationArchived(ctx, id, at, by); err != nil {
		return err
	}
	return f.convChanged(id)
}

func (f *FileStore) SetUserArchived(ctx context.Context, userID, convID string, archived bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.SetUserArchived(ctx, userID, convID, archived); err != nil {
		return err
	}
	m, _ := f.MemStore.UserArchived(ctx, userID)
	return f.set("uarch", userID, m)
}

func (f *FileStore) SetAutoReply(ctx context.Context, a AutoReply) (AutoReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.SetAutoReply(ctx, a)
	if err != nil {
		return out, err
	}
	return out, f.set("auto", out.key(), out)
}

func (f *FileStore) DeleteAutoReply(ctx context.Context, convID, kind, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.MemStore.DeleteAutoReply(ctx, convID, kind, id); err != nil {
		return err
	}
	return f.del("auto-", convID, kind, id)
}

func (f *FileStore) AppendMessage(ctx context.Context, m Message) (Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.AppendMessage(ctx, m)
	if err != nil {
		return out, err
	}
	return out, f.set("msg", out.ID, out)
}

func (f *FileStore) UpdateMessage(ctx context.Context, m Message) (Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.MemStore.UpdateMessage(ctx, m)
	if err != nil {
		return out, err
	}
	return out, f.set("msgu", out.ID, out)
}

func (f *FileStore) DeleteMessages(ctx context.Context, convID string, ids []string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.MemStore.DeleteMessages(ctx, convID, ids)
	if err != nil || n == 0 {
		return n, err
	}
	return n, f.write(jline{Op: "msg-", Key: convID, IDs: ids})
}
