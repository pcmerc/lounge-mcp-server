package chat

// The service's view of records (Store.PutRecord): read a kind once, then
// kept in memory and updated as it's changed through the service (one
// server per store, like the rest of the caches).

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	recPin      = "pin"      // conversation/message → Pin
	recSaved    = "saved"    // user/conversation/message → Pin
	recSchedule = "schedule" // id → Schedule
	recLibrary  = "library"  // bot/document → DocRef
	recE2EKey   = "e2e.key"  // user → E2EKey
	recE2EConv  = "e2e.conv" // conversation → E2EConv
	recMute     = "mute"     // user/conversation → until (RFC 3339), or "" until unmuted
	recRead     = "read"     // conversation/user → ReadMark
	recPrivate  = "private"  // user → "1": doesn't share read receipts or being online
	recEmbed    = "embed"    // document id/passage hash → vector (semantic search)
	recRanOn    = "ranon"    // backend|model → RanOnNote: replies that ran past their turn
	recAct      = "act"      // user/id → Activity (mentions, thread replies, reactions)
	recActSeen  = "act.seen" // user → when they last looked at their activity
	recMod      = "mod"      // conversation/user → "1": a room moderator
	recKeep     = "keep"     // conversation → days messages are kept (auto-delete)
	recRemoved  = "removed"  // conversation/user → who removed them (they can't rejoin by themselves)
	recStats    = "stats"    // day (YYYY-MM-DD, server time) → DayStats (the admin dashboard)
	recSkill    = "skill"    // skill id → Skill (skills.go)
	recDashHide = "dashhide" // bot name → left out of the admin dashboard (stats.go)
)

type recordCache struct {
	mu    sync.Mutex
	kinds map[string]map[string]string

	// Records saved later (recPutLater): kept here and in kinds at once,
	// and written to the store together every few seconds. Lock order:
	// flushMu, then lazyMu, then mu.
	flushMu   sync.Mutex // a save of the batch and a deletion never overlap
	lazyMu    sync.Mutex
	pending   map[string]map[string]string // kind → key → value
	timer     *time.Timer
	lazyFails int // saves in a row that failed
}

// lazyKinds are saved in batches (recPutLater): records that change very
// often and cost little if a crash loses the last few seconds of them.
var lazyKinds = map[string]bool{recRead: true}

// lazyFlushEvery is how long a batched record waits before it's saved (a
// variable for tests).
var lazyFlushEvery = 4 * time.Second

func (s *Service) recCache() *recordCache {
	s.recOnce.Do(func() { s.recs = &recordCache{kinds: map[string]map[string]string{}} })
	return s.recs
}

// kind returns a kind's records (loaded the first time), or nil when the
// store can't be read; callers treat that as empty.
func (s *Service) recKind(kind string) map[string]string {
	c := s.recCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if m, ok := c.kinds[kind]; ok {
		return m
	}
	m, err := s.store.Records(context.Background(), kind, "")
	if err != nil {
		s.log.Printf("chat: reading %s records: %v", kind, err)
		return nil
	}
	c.kinds[kind] = m
	return m
}

// recGet reads one record.
func (s *Service) recGet(kind, key string) (string, bool) {
	m := s.recKind(kind)
	c := s.recCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := m[key]
	return v, ok
}

// recList returns the values whose keys start with prefix, in key order.
func (s *Service) recList(kind, prefix string) []string {
	m := s.recKind(kind)
	c := s.recCache()
	c.mu.Lock()
	keys := make([]string, 0)
	for k := range m {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = m[k]
	}
	c.mu.Unlock()
	return out
}

// recEntries copies a kind's records whose keys start with prefix.
func (s *Service) recEntries(kind, prefix string) map[string]string {
	m := s.recKind(kind)
	c := s.recCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]string{}
	for k, v := range m {
		if strings.HasPrefix(k, prefix) {
			out[k] = v
		}
	}
	return out
}

func (s *Service) recPut(ctx context.Context, kind, key, value string) error {
	s.recKind(kind)
	if err := s.store.PutRecord(ctx, kind, key, value); err != nil {
		return err
	}
	c := s.recCache()
	c.mu.Lock()
	if c.kinds[kind] != nil {
		c.kinds[kind][key] = value
	}
	c.mu.Unlock()
	return nil
}

// recPutLater sets a record of a lazy kind (lazyKinds): it reads back at
// once, and is saved to the store with the others within lazyFlushEvery
// (and when the server stops: FlushRecords).
func (s *Service) recPutLater(kind, key, value string) {
	s.recKind(kind)
	c := s.recCache()
	c.lazyMu.Lock()
	defer c.lazyMu.Unlock()
	c.mu.Lock()
	if c.kinds[kind] != nil {
		c.kinds[kind][key] = value
	}
	c.mu.Unlock()
	if c.pending == nil {
		c.pending = map[string]map[string]string{}
	}
	if c.pending[kind] == nil {
		c.pending[kind] = map[string]string{}
	}
	c.pending[kind][key] = value
	if c.timer == nil {
		c.timer = time.AfterFunc(lazyFlushEvery, func() { _ = s.FlushRecords(context.Background()) })
	}
}

// FlushRecords saves the records waiting to be saved (recPutLater) now.
func (s *Service) FlushRecords(ctx context.Context) error {
	c := s.recCache()
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	c.lazyMu.Lock()
	batch := c.pending
	c.pending = nil
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.lazyMu.Unlock()
	var firstErr error
	failed := map[string]map[string]string{}
	for kind, m := range batch {
		for key, v := range m {
			if err := s.store.PutRecord(ctx, kind, key, v); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				if failed[kind] == nil {
					failed[kind] = map[string]string{}
				}
				failed[kind][key] = v
			}
		}
	}
	if firstErr == nil {
		c.lazyFails = 0
		return nil
	}
	c.lazyFails++
	if c.lazyFails > 5 {
		s.log.Printf("chat: saving read positions: %v (giving up on %d)", firstErr, len(failed))
		c.lazyFails = 0
		return firstErr
	}
	s.log.Printf("chat: saving read positions: %v (will try again)", firstErr)
	c.lazyMu.Lock()
	for kind, m := range failed { // unless set again meanwhile
		if c.pending == nil {
			c.pending = map[string]map[string]string{}
		}
		if c.pending[kind] == nil {
			c.pending[kind] = map[string]string{}
		}
		for key, v := range m {
			if _, newer := c.pending[kind][key]; !newer {
				c.pending[kind][key] = v
			}
		}
	}
	if c.timer == nil {
		c.timer = time.AfterFunc(lazyFlushEvery, func() { _ = s.FlushRecords(context.Background()) })
	}
	c.lazyMu.Unlock()
	return firstErr
}

// lazyDrop forgets records waiting to be saved that a deletion removes, in
// the same step as they leave the cache, so a batch saved later can't bring
// them back. Called with flushMu and lazyMu held.
func (c *recordCache) lazyDrop(kind string, match func(string) bool) {
	for k := range c.pending[kind] {
		if match(k) {
			delete(c.pending[kind], k)
		}
	}
}

// lockDelete holds off a batch save for the length of a deletion of a lazy
// kind (a save already running finishes first, then the deletion removes
// what it wrote).
func (c *recordCache) lockDelete(kind string) func() {
	if !lazyKinds[kind] {
		return func() {}
	}
	c.flushMu.Lock()
	return c.flushMu.Unlock
}

func (s *Service) recDel(ctx context.Context, kind, key string) error {
	c := s.recCache()
	defer c.lockDelete(kind)()
	if err := s.store.DeleteRecord(ctx, kind, key); err != nil {
		return err
	}
	c.lazyMu.Lock()
	c.mu.Lock()
	delete(c.kinds[kind], key)
	c.mu.Unlock()
	c.lazyDrop(kind, func(k string) bool { return k == key })
	c.lazyMu.Unlock()
	return nil
}

func (s *Service) recDelPrefix(ctx context.Context, kind, prefix string) error {
	c := s.recCache()
	defer c.lockDelete(kind)()
	if err := s.store.DeleteRecords(ctx, kind, prefix); err != nil {
		return err
	}
	c.lazyMu.Lock()
	c.mu.Lock()
	for k := range c.kinds[kind] {
		if strings.HasPrefix(k, prefix) {
			delete(c.kinds[kind], k)
		}
	}
	c.mu.Unlock()
	c.lazyDrop(kind, func(k string) bool { return strings.HasPrefix(k, prefix) })
	c.lazyMu.Unlock()
	return nil
}

// forgetRecords drops the cache (after a restore into this store), and
// what was waiting to be saved: it belongs to the data that was replaced.
func (s *Service) forgetRecords() {
	c := s.recCache()
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	c.lazyMu.Lock()
	c.pending = nil
	c.mu.Lock()
	c.kinds = map[string]map[string]string{}
	c.mu.Unlock()
	c.lazyMu.Unlock()
}

// MoveSettingsToRecords moves lists that were kept as settings by servers
// before 0.38 (one setting per list, which MySQL caps at 64 KB) into
// records. It's safe to run at every start; it returns how many it moved.
func (s *Service) MoveSettingsToRecords(ctx context.Context) (int, error) {
	vals, err := s.store.Settings(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for name, v := range vals {
		if v == "" {
			continue
		}
		var moved bool
		var err error
		switch {
		case strings.HasPrefix(name, "pins."):
			moved, err = s.moveList(ctx, v, func(p Pin) (string, string) { return recPin, p.ConversationID + "/" + p.ID })
		case strings.HasPrefix(name, "saved."):
			user := strings.TrimPrefix(name, "saved.")
			moved, err = s.moveList(ctx, v, func(p Pin) (string, string) { return recSaved, user + "/" + p.ConversationID + "/" + p.ID })
		case strings.HasPrefix(name, "library."):
			bot := strings.TrimPrefix(name, "library.")
			moved, err = s.moveDocs(ctx, bot, v)
		case strings.HasPrefix(name, "schedule."):
			err, moved = s.store.PutRecord(ctx, recSchedule, strings.TrimPrefix(name, "schedule."), v), true
		case strings.HasPrefix(name, "e2e.key."):
			err, moved = s.store.PutRecord(ctx, recE2EKey, strings.TrimPrefix(name, "e2e.key."), v), true
		case strings.HasPrefix(name, "e2e.conv."):
			err, moved = s.store.PutRecord(ctx, recE2EConv, strings.TrimPrefix(name, "e2e.conv."), v), true
		}
		if err != nil {
			return n, err
		}
		if moved {
			if err := s.store.SetSetting(ctx, name, ""); err != nil {
				return n, err
			}
			n++
		}
	}
	if n > 0 {
		s.forgetSettings()
		s.forgetRecords()
	}
	return n, nil
}

func (s *Service) moveList(ctx context.Context, raw string, key func(Pin) (string, string)) (bool, error) {
	var list []Pin
	if err := jsonUnmarshal(raw, &list); err != nil {
		return false, nil // not a list: leave it
	}
	for _, p := range list {
		kind, k := key(p)
		if err := s.store.PutRecord(ctx, kind, k, jsonString(p)); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *Service) moveDocs(ctx context.Context, bot, raw string) (bool, error) {
	var list []DocRef
	if err := jsonUnmarshal(raw, &list); err != nil {
		return false, nil
	}
	for _, d := range list {
		if err := s.store.PutRecord(ctx, recLibrary, bot+"/"+d.ID, jsonString(d)); err != nil {
			return false, err
		}
	}
	return true, nil
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
