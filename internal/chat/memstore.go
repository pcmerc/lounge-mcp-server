package chat

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/ids"
	"mcpserver/internal/imagegen"
	"mcpserver/internal/memory"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

// MemStore keeps everything in process memory. Good for development and
// tests; use the MySQL store for anything you want to keep.
type MemStore struct {
	mu        sync.RWMutex
	bots      map[string]Bot
	gens      map[string]imagegen.Config
	voices    map[string]tts.Config
	listeners map[string]stt.Config
	films     map[string]videogen.Config
	settings  map[string]string
	records   map[string]map[string]string // kind → key → value
	tokens    map[string]Token
	usage     map[string]UsageRow  // scope|period
	autos     map[string]AutoReply // conversation|kind|id
	users     map[string]User
	convs     map[string]*Conversation
	archived  map[string]map[string]time.Time // user -> conversation -> when
	direct    map[string]string               // direct key -> conversation id
	msgs      map[string][]Message
	seq       int64
	embedder  memory.Embedder
}

func NewMemStore(e memory.Embedder) *MemStore {
	if e == nil {
		e = memory.HashEmbedder{}
	}
	return &MemStore{
		bots: map[string]Bot{}, gens: map[string]imagegen.Config{}, voices: map[string]tts.Config{}, listeners: map[string]stt.Config{}, films: map[string]videogen.Config{}, settings: map[string]string{}, records: map[string]map[string]string{}, tokens: map[string]Token{}, usage: map[string]UsageRow{}, autos: map[string]AutoReply{}, users: map[string]User{}, convs: map[string]*Conversation{}, archived: map[string]map[string]time.Time{},
		direct: map[string]string{}, msgs: map[string][]Message{}, embedder: e,
	}
}

// ---------------------------------------------------------------- bots

func (s *MemStore) UpsertBot(_ context.Context, b Bot) (Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	if old, ok := s.bots[b.Name]; ok {
		b.CreatedAt = old.CreatedAt
	} else {
		b.CreatedAt = t
	}
	b.UpdatedAt = t
	s.bots[b.Name] = cloneBot(b)
	return cloneBot(b), nil
}

func (s *MemStore) GetBot(_ context.Context, name string) (Bot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.bots[name]
	if !ok {
		return Bot{}, ErrNotFound
	}
	return cloneBot(b), nil
}

func (s *MemStore) ListBots(context.Context) ([]Bot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Bot{}
	for _, b := range s.bots {
		out = append(out, cloneBot(b))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *MemStore) DeleteBot(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.bots[name]; !ok {
		return ErrNotFound
	}
	delete(s.bots, name)
	return nil
}

// ---------------------------------------------------------------- image generators

func (s *MemStore) UpsertImageBackend(_ context.Context, c imagegen.Config) (imagegen.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	if old, ok := s.gens[c.Name]; ok {
		c.CreatedAt = old.CreatedAt
	} else {
		c.CreatedAt = t
	}
	c.UpdatedAt = t
	s.gens[c.Name] = c
	return c, nil
}

func (s *MemStore) GetImageBackend(_ context.Context, name string) (imagegen.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.gens[name]
	if !ok {
		return imagegen.Config{}, ErrNotFound
	}
	return c, nil
}

func (s *MemStore) ListImageBackends(context.Context) ([]imagegen.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []imagegen.Config{}
	for _, c := range s.gens {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *MemStore) DeleteImageBackend(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.gens[name]; !ok {
		return ErrNotFound
	}
	delete(s.gens, name)
	return nil
}

// ---------------------------------------------------------------- TTS servers

func (s *MemStore) UpsertTTSBackend(_ context.Context, c tts.Config) (tts.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	if old, ok := s.voices[c.Name]; ok {
		c.CreatedAt = old.CreatedAt
	} else {
		c.CreatedAt = t
	}
	c.UpdatedAt = t
	s.voices[c.Name] = c
	return c, nil
}

func (s *MemStore) GetTTSBackend(_ context.Context, name string) (tts.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.voices[name]
	if !ok {
		return tts.Config{}, ErrNotFound
	}
	return c, nil
}

func (s *MemStore) ListTTSBackends(context.Context) ([]tts.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []tts.Config{}
	for _, c := range s.voices {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *MemStore) DeleteTTSBackend(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.voices[name]; !ok {
		return ErrNotFound
	}
	delete(s.voices, name)
	return nil
}

// ---------------------------------------------------------------- speech recognition servers

func (s *MemStore) UpsertSTTBackend(_ context.Context, c stt.Config) (stt.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	if old, ok := s.listeners[c.Name]; ok {
		c.CreatedAt = old.CreatedAt
	} else {
		c.CreatedAt = t
	}
	c.UpdatedAt = t
	s.listeners[c.Name] = c
	return c, nil
}

func (s *MemStore) GetSTTBackend(_ context.Context, name string) (stt.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.listeners[name]
	if !ok {
		return stt.Config{}, ErrNotFound
	}
	return c, nil
}

func (s *MemStore) ListSTTBackends(context.Context) ([]stt.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []stt.Config{}
	for _, c := range s.listeners {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *MemStore) DeleteSTTBackend(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.listeners[name]; !ok {
		return ErrNotFound
	}
	delete(s.listeners, name)
	return nil
}

// ---------------------------------------------------------------- auto replies

func (s *MemStore) SetAutoReply(_ context.Context, a AutoReply) (AutoReply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.convs[a.ConversationID]; !ok {
		return AutoReply{}, ErrNotFound
	}
	a.UpdatedAt = now()
	s.autos[a.key()] = a
	return a, nil
}

func (s *MemStore) DeleteAutoReply(_ context.Context, convID, kind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.autos, AutoReply{ConversationID: convID, Kind: kind, ID: id}.key())
	return nil
}

func (s *MemStore) ListAutoReplies(_ context.Context, convID string) ([]AutoReply, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []AutoReply{}
	for _, a := range s.autos {
		if convID == "" || a.ConversationID == convID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	return out, nil
}

// ---------------------------------------------------------------- video generators

func (s *MemStore) UpsertVideoBackend(_ context.Context, c videogen.Config) (videogen.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	if old, ok := s.films[c.Name]; ok {
		c.CreatedAt = old.CreatedAt
	} else {
		c.CreatedAt = t
	}
	c.UpdatedAt = t
	s.films[c.Name] = c
	return c, nil
}

func (s *MemStore) GetVideoBackend(_ context.Context, name string) (videogen.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.films[name]
	if !ok {
		return videogen.Config{}, ErrNotFound
	}
	return c, nil
}

func (s *MemStore) ListVideoBackends(context.Context) ([]videogen.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []videogen.Config{}
	for _, c := range s.films {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *MemStore) DeleteVideoBackend(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.films[name]; !ok {
		return ErrNotFound
	}
	delete(s.films, name)
	return nil
}

// ---------------------------------------------------------------- users

func (s *MemStore) CreateUser(_ context.Context, u User) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[u.ID]; ok {
		return User{}, ErrExists
	}
	t := now()
	u.CreatedAt, u.UpdatedAt = t, t
	s.users[u.ID] = cloneUser(u)
	return cloneUser(u), nil
}

func (s *MemStore) UpdateUser(_ context.Context, u User) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.users[u.ID]
	if !ok {
		return User{}, ErrNotFound
	}
	old.DisplayName = u.DisplayName
	old.Profile = u.Profile
	old.UpdatedAt = now()
	s.users[u.ID] = cloneUser(old)
	return cloneUser(old), nil
}

func (s *MemStore) GetUser(_ context.Context, id string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[id]
	if !ok {
		return User{}, ErrNotFound
	}
	return cloneUser(u), nil
}

func (s *MemStore) ListUsers(_ context.Context, limit int) ([]User, error) {
	limit = clampLimit(limit, 200, 1000)
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []User{}
	for _, u := range s.users {
		out = append(out, cloneUser(u))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemStore) SetUserAdmin(_ context.Context, id string, admin bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return ErrNotFound
	}
	u.IsAdmin, u.UpdatedAt = admin, now()
	s.users[id] = u
	return nil
}

func (s *MemStore) SetUserPassword(_ context.Context, id, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return ErrNotFound
	}
	u.PasswordHash, u.UpdatedAt = hash, now()
	s.users[id] = u
	return nil
}

func (s *MemStore) SetUserEmail(_ context.Context, id, email string, verified bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return ErrNotFound
	}
	if email != "" {
		for oid, o := range s.users {
			if oid != id && strings.EqualFold(o.Email, email) {
				return ErrExists
			}
		}
	}
	u.Email, u.EmailVerified, u.UpdatedAt = strings.ToLower(email), verified && email != "", now()
	s.users[id] = u
	return nil
}

func (s *MemStore) UserByEmail(_ context.Context, email string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if email != "" && strings.EqualFold(u.Email, email) {
			return cloneUser(u), nil
		}
	}
	return User{}, ErrNotFound
}

func (s *MemStore) SaveToken(_ context.Context, t Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, old := range s.tokens { // tidy up expired ones
		if now().After(old.ExpiresAt) {
			delete(s.tokens, h)
		}
	}
	t.CreatedAt = now()
	t.ExpiresAt = storedTime(t.ExpiresAt)
	s.tokens[t.Hash] = t
	return nil
}

func (s *MemStore) GetToken(_ context.Context, hash string) (Token, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tokens[hash]
	if !ok || now().After(t.ExpiresAt) {
		return Token{}, ErrNotFound
	}
	return t, nil
}

func (s *MemStore) DeleteToken(_ context.Context, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tokens[hash]; !ok {
		return ErrNotFound
	}
	delete(s.tokens, hash)
	return nil
}

func (s *MemStore) DeleteUserTokens(_ context.Context, kind, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, t := range s.tokens {
		if t.Kind == kind && t.UserID == userID {
			delete(s.tokens, h)
		}
	}
	return nil
}

func (s *MemStore) DeleteUser(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[id]; !ok {
		return ErrNotFound
	}
	delete(s.users, id)
	delete(s.archived, id)
	for h, t := range s.tokens {
		if t.UserID == id {
			delete(s.tokens, h)
		}
	}
	for k, a := range s.autos {
		if a.Kind == KindUser && a.ID == id {
			delete(s.autos, k)
		}
	}
	return nil
}

func (s *MemStore) AddUsage(_ context.Context, scope, period string, t TokenCount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := scope + "|" + period
	r := s.usage[k]
	r.Scope, r.Period = scope, period
	r.InputTokens += int64(t.In)
	r.OutputTokens += int64(t.Out)
	r.CacheReadTokens += int64(t.CacheRead)
	r.CacheWriteTokens += int64(t.CacheWrite)
	r.Calls++
	s.usage[k] = r
	return nil
}

func (s *MemStore) GetUsage(_ context.Context, scope, period string) (UsageRow, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.usage[scope+"|"+period]
	if !ok {
		return UsageRow{Scope: scope, Period: period}, nil
	}
	return r, nil
}

func (s *MemStore) ListUsage(_ context.Context, period string) ([]UsageRow, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []UsageRow{}
	for _, r := range s.usage {
		if r.Period == period {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Scope < out[j].Scope })
	return out, nil
}

func (s *MemStore) DeleteUsage(_ context.Context, scope string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.usage {
		if scope == "" || r.Scope == scope {
			delete(s.usage, k)
		}
	}
	return nil
}

func (s *MemStore) UsageScopes(context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	out := []string{}
	for _, r := range s.usage {
		if !seen[r.Scope] {
			seen[r.Scope] = true
			out = append(out, r.Scope)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *MemStore) Settings(context.Context) (map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.settings))
	for k, v := range s.settings {
		out[k] = v
	}
	return out, nil
}

func (s *MemStore) SetSetting(_ context.Context, name, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[name] = value
	return nil
}

func (s *MemStore) PutRecord(_ context.Context, kind, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.records[kind] == nil {
		s.records[kind] = map[string]string{}
	}
	s.records[kind][key] = value
	return nil
}

func (s *MemStore) DeleteRecord(_ context.Context, kind, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.records[kind], key)
	return nil
}

func (s *MemStore) Records(_ context.Context, kind, prefix string) (map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]string{}
	for k, v := range s.records[kind] {
		if strings.HasPrefix(k, prefix) {
			out[k] = v
		}
	}
	return out, nil
}

func (s *MemStore) DeleteRecords(_ context.Context, kind, prefix string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.records[kind] {
		if strings.HasPrefix(k, prefix) {
			delete(s.records[kind], k)
		}
	}
	return nil
}

// ---------------------------------------------------------------- conversations

func (s *MemStore) CreateConversation(_ context.Context, c Conversation) (Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.DirectKey != "" {
		if _, taken := s.direct[c.DirectKey]; taken {
			return Conversation{}, ErrExists
		}
	}
	t := now()
	c.ID = ids.New()
	c.CreatedAt, c.UpdatedAt = t, t
	ps := []Participant{}
	for _, p := range c.Participants {
		if (&Conversation{Participants: ps}).IsMember(p.Kind, p.ID) {
			continue
		}
		p.JoinedAt = t
		ps = append(ps, p)
	}
	c.Participants = ps
	s.convs[c.ID] = cloneConv(c)
	if c.DirectKey != "" {
		s.direct[c.DirectKey] = c.ID
	}
	return *cloneConv(c), nil
}

func (s *MemStore) GetDirect(_ context.Context, key string) (Conversation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.direct[key]
	if !ok {
		return Conversation{}, ErrNotFound
	}
	return *cloneConv(*s.convs[id]), nil
}

func (s *MemStore) GetConversation(_ context.Context, id string) (Conversation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.convs[id]
	if !ok {
		return Conversation{}, ErrNotFound
	}
	return *cloneConv(*c), nil
}

func (s *MemStore) ListConversations(_ context.Context, f ConversationFilter) ([]Conversation, error) {
	limit := clampLimit(f.Limit, 20, 200)
	s.mu.RLock()
	var all []Conversation
	for _, c := range s.convs {
		if f.ParticipantID != "" && !c.IsMember(f.ParticipantKind, f.ParticipantID) {
			continue
		}
		if (f.Kind != "" && c.Kind != f.Kind) || (f.Visibility != "" && c.Visibility != f.Visibility) {
			continue
		}
		if !f.Before.IsZero() && !c.UpdatedAt.Before(f.Before) {
			continue
		}
		all = append(all, *cloneConv(*c))
	}
	s.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool {
		if !all[i].UpdatedAt.Equal(all[j].UpdatedAt) {
			return all[i].UpdatedAt.After(all[j].UpdatedAt)
		}
		return all[i].ID > all[j].ID
	})
	if len(all) > limit {
		all = all[:limit]
	}
	if all == nil {
		all = []Conversation{}
	}
	return all, nil
}

func (s *MemStore) AddParticipant(_ context.Context, convID string, p Participant) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[convID]
	if !ok {
		return ErrNotFound
	}
	for i, existing := range c.Participants {
		if existing.Kind == p.Kind && existing.ID == p.ID {
			if p.Name != "" {
				c.Participants[i].Name = p.Name
			}
			return nil
		}
	}
	p.JoinedAt = now()
	c.Participants = append(c.Participants, p)
	return nil
}

func (s *MemStore) RemoveParticipant(_ context.Context, convID, kind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[convID]
	if !ok {
		return ErrNotFound
	}
	for i, p := range c.Participants {
		if p.Kind == kind && p.ID == id {
			c.Participants = append(c.Participants[:i:i], c.Participants[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

func (s *MemStore) DeleteConversation(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[id]
	if !ok {
		return ErrNotFound
	}
	if c.DirectKey != "" {
		delete(s.direct, c.DirectKey)
	}
	delete(s.convs, id)
	delete(s.msgs, id)
	for k, a := range s.autos {
		if a.ConversationID == id {
			delete(s.autos, k)
		}
	}
	for _, m := range s.archived {
		delete(m, id)
	}
	return nil
}

func (s *MemStore) SetConversationArchived(_ context.Context, id string, at *time.Time, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[id]
	if !ok {
		return ErrNotFound
	}
	if at == nil {
		c.ArchivedAt, c.ArchivedBy = nil, ""
	} else {
		t := storedTime(*at)
		c.ArchivedAt, c.ArchivedBy = &t, by
	}
	return nil
}

func (s *MemStore) SetUserArchived(_ context.Context, userID, convID string, archived bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.convs[convID]; !ok {
		return ErrNotFound
	}
	if !archived {
		delete(s.archived[userID], convID)
		return nil
	}
	if s.archived[userID] == nil {
		s.archived[userID] = map[string]time.Time{}
	}
	if _, already := s.archived[userID][convID]; !already {
		s.archived[userID][convID] = now()
	}
	return nil
}

func (s *MemStore) UserArchived(_ context.Context, userID string) (map[string]time.Time, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]time.Time{}
	for id, t := range s.archived[userID] {
		out[id] = t
	}
	return out, nil
}

// ---------------------------------------------------------------- messages

func (s *MemStore) AppendMessage(_ context.Context, m Message) (Message, error) {
	var vec []float32
	if m.Kind == MsgMessage {
		vec = s.embedder.Embed(m.Content)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[m.ConversationID]
	if !ok {
		return Message{}, ErrNotFound
	}
	s.seq++
	m.Seq = s.seq
	m.ID = ids.New()
	m.CreatedAt = now()
	m.Data = cloneData(m.Data)
	m.Vector, m.vec = nil, compactOf(vec)
	c.UpdatedAt = m.CreatedAt
	s.msgs[m.ConversationID] = append(s.msgs[m.ConversationID], m)
	return publicMsg(m), nil
}

func (s *MemStore) UpdateMessage(_ context.Context, m Message) (Message, error) {
	// Only a changed text is embedded again (reactions change Data alone).
	s.mu.RLock()
	same := false
	for _, old := range s.msgs[m.ConversationID] {
		if old.ID == m.ID {
			same = old.Content == m.Content
			break
		}
	}
	s.mu.RUnlock()
	var vec []float32
	if m.Kind == MsgMessage && !same {
		vec = s.embedder.Embed(m.Content)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ms := s.msgs[m.ConversationID]
	for i := range ms {
		if ms[i].ID == m.ID {
			changed := ms[i].Content != m.Content
			ms[i].Content, ms[i].Data = m.Content, cloneData(m.Data)
			if ms[i].Kind == MsgMessage && changed {
				if vec == nil {
					vec = s.embedder.Embed(m.Content)
				}
				ms[i].vec = compactOf(vec)
			}
			return publicMsg(ms[i]), nil
		}
	}
	return Message{}, ErrNotFound
}

func (s *MemStore) GetMessage(_ context.Context, convID, msgID string) (Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, m := range s.msgs[convID] {
		if m.ID == msgID {
			return publicMsg(m), nil
		}
	}
	return Message{}, ErrNotFound
}

func (s *MemStore) DeleteMessages(_ context.Context, convID string, ids []string) (int, error) {
	drop := map[string]bool{}
	for _, id := range ids {
		drop[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.convs[convID]; !ok {
		return 0, ErrNotFound
	}
	kept := s.msgs[convID][:0:0]
	for _, m := range s.msgs[convID] {
		if !drop[m.ID] {
			kept = append(kept, m)
		}
	}
	n := len(s.msgs[convID]) - len(kept)
	s.msgs[convID] = kept
	return n, nil
}

func (s *MemStore) ListMessages(_ context.Context, convID string, q MessageQuery) ([]Message, error) {
	limit := clampLimit(q.Limit, 50, 1000)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.convs[convID]; !ok {
		return nil, ErrNotFound
	}
	keep := func(m Message) bool {
		if q.BeforeSeq > 0 && m.Seq >= q.BeforeSeq {
			return false
		}
		if q.AfterSeq > 0 && m.Seq <= q.AfterSeq {
			return false
		}
		return q.IncludeTools || m.Kind == MsgMessage
	}
	all := s.msgs[convID]
	picked := []Message{}
	if q.AfterSeq > 0 {
		for _, m := range all {
			if len(picked) == limit {
				break
			}
			if keep(m) {
				picked = append(picked, publicMsg(m))
			}
		}
		return picked, nil
	}
	for i := len(all) - 1; i >= 0 && len(picked) < limit; i-- {
		if keep(all[i]) {
			picked = append(picked, publicMsg(all[i]))
		}
	}
	reverse(picked)
	return picked, nil
}

// memScanLimit is how many of the newest messages in scope a search looks
// through (the MySQL store's ScanLimit, set higher here: scoring a message
// in memory costs well under a microsecond).
const memScanLimit = 50000

func (s *MemStore) SearchMessages(_ context.Context, q SearchQuery) ([]Message, error) {
	if q.ConversationID == "" && q.ParticipantID == "" {
		return nil, inputErr("search needs a conversation_id or a participant")
	}
	limit := clampLimit(q.Limit, 10, 100)
	qv := s.embedder.Embed(q.Query)
	s.mu.RLock()
	defer s.mu.RUnlock()
	// The newest messages in scope, at most memScanLimit of them, are
	// scored where they are; only the best few are copied out. (No
	// pointers in what's gathered, so the garbage collector skips it.)
	type ref struct {
		c, i int32
		seq  int64
	}
	var lists [][]Message
	var refs []ref
	for cid, msgs := range s.msgs {
		if q.ConversationID != "" && cid != q.ConversationID {
			continue
		}
		if q.ParticipantID != "" && !s.convs[cid].IsMember(q.ParticipantKind, q.ParticipantID) {
			continue
		}
		lists = append(lists, msgs)
		taken := 0
		for i := len(msgs) - 1; i >= 0 && taken < memScanLimit; i-- {
			if m := &msgs[i]; m.Kind == MsgMessage && (q.BeforeSeq == 0 || m.Seq < q.BeforeSeq) {
				refs = append(refs, ref{int32(len(lists) - 1), int32(i), m.Seq})
				taken++
			}
		}
	}
	var cutoff int64 // the oldest message looked at
	if len(refs) > memScanLimit {
		seqs := make([]int64, len(refs))
		for k, r := range refs {
			seqs[k] = r.seq
		}
		slices.Sort(seqs)
		cutoff = seqs[len(seqs)-memScanLimit]
	}
	// The best `limit`, best first (scores as shown, then newest first).
	type hit struct {
		r     ref
		score float64
	}
	better := func(a, b hit) bool { return a.score > b.score || (a.score == b.score && a.r.seq > b.r.seq) }
	top := make([]hit, 0, limit+1)
	for _, r := range refs {
		if r.seq < cutoff {
			continue
		}
		sc := lists[r.c][r.i].vec.dot(qv)
		if sc <= 0 {
			continue
		}
		h := hit{r, math.Round(sc*1000) / 1000}
		if len(top) == limit && !better(h, top[limit-1]) {
			continue
		}
		k := sort.Search(len(top), func(k int) bool { return better(h, top[k]) })
		top = slices.Insert(top, k, h)
		if len(top) > limit {
			top = top[:limit]
		}
	}
	out := make([]Message, 0, len(top))
	for _, h := range top {
		m := publicMsg(lists[h.r.c][h.r.i])
		m.Score = h.score
		out = append(out, m)
	}
	return out, nil
}

// rankMessages returns the best `limit` candidates with a positive score.
func rankMessages(q []float32, candidates []Message, limit int) []Message {
	hits := []Message{}
	for _, m := range candidates {
		if sc := memory.Cosine(q, m.Vector); sc > 0 {
			c := publicMsg(m)
			c.Score = math.Round(sc*1000) / 1000
			hits = append(hits, c)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Seq > hits[j].Seq
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// ---------------------------------------------------------------- copies

func publicMsg(m Message) Message {
	m.Vector, m.vec = nil, nil
	m.Data = cloneData(m.Data)
	return m
}

func cloneData(d map[string]any) map[string]any {
	if d == nil {
		return nil
	}
	// Round-trip through JSON so stores behave identically (numbers become
	// float64, nested values are copied).
	b, err := json.Marshal(d)
	if err != nil {
		return nil
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func cloneProfile(p Profile) Profile {
	p.Traits = append([]string(nil), p.Traits...)
	return p
}

func cloneBot(b Bot) Bot {
	b.Tools = append([]string(nil), b.Tools...)
	b.Profile = cloneProfile(b.Profile)
	if b.Temperature != nil {
		t := *b.Temperature
		b.Temperature = &t
	}
	return b
}

func cloneUser(u User) User {
	u.Profile = cloneProfile(u.Profile)
	return u
}

func cloneConv(c Conversation) *Conversation {
	c.Participants = append([]Participant{}, c.Participants...)
	if c.Metadata != nil {
		md := make(map[string]string, len(c.Metadata))
		for k, v := range c.Metadata {
			md[k] = v
		}
		c.Metadata = md
	}
	return &c
}

func reverse[T any](s []T) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}
