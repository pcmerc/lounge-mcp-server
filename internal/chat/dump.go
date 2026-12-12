package chat

// Dump is everything a store holds, in one value: what the file store saves
// as its snapshot, and what backups carry. It's the same whichever store
// made it, so a backup from MySQL restores into the file store and back.

import (
	"context"
	"errors"
	"sort"
	"time"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

// DumpVersion is the format of Dump; newer servers read older dumps.
const DumpVersion = 1

type Dump struct {
	Version   int                             `json:"version"`
	Seq       int64                           `json:"seq"` // the highest message number given out
	Bots      []Bot                           `json:"bots"`
	Images    []imagegen.Config               `json:"image_backends"`
	Voices    []tts.Config                    `json:"tts_backends"`
	Listeners []stt.Config                    `json:"stt_backends"`
	Films     []videogen.Config               `json:"video_backends"`
	Settings  map[string]string               `json:"settings"`
	Records   []RecordRow                     `json:"records,omitempty"`
	Tokens    []TokenRecord                   `json:"tokens"`
	Usage     []UsageRow                      `json:"usage"`
	Autos     []AutoReply                     `json:"auto_replies"`
	Users     []UserRecord                    `json:"users"`
	Convs     []ConversationRecord            `json:"conversations"`
	Archived  map[string]map[string]time.Time `json:"archived"` // user → conversation → when
	Messages  []Message                       `json:"messages"` // oldest first (by Seq)
}

// RecordRow is one record (see Store.PutRecord).
type RecordRow struct {
	Kind  string `json:"kind"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// UserRecord is a user with the fields the API never shows.
type UserRecord struct {
	User
	PasswordHash  string `json:"password_hash,omitempty"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified,omitempty"`
}

func userRecord(u User) UserRecord {
	return UserRecord{User: u, PasswordHash: u.PasswordHash, Email: u.Email, EmailVerified: u.EmailVerified}
}

func (r UserRecord) user() User {
	u := r.User
	u.PasswordHash, u.Email, u.EmailVerified = r.PasswordHash, r.Email, r.EmailVerified
	return u
}

// TokenRecord is a one-time token with its hash.
type TokenRecord struct {
	Token
	Hash string `json:"hash"`
}

// ConversationRecord is a conversation with its direct key.
type ConversationRecord struct {
	Conversation
	DirectKey string `json:"direct_key,omitempty"`
}

func convRecord(c Conversation) ConversationRecord {
	return ConversationRecord{Conversation: c, DirectKey: c.DirectKey}
}

func (r ConversationRecord) conv() Conversation {
	c := r.Conversation
	c.DirectKey = r.DirectKey
	return c
}

// Dumper is a store that can hand over and take in everything at once.
type Dumper interface {
	Dump(ctx context.Context) (*Dump, error)
	// Load replaces everything with d. Stores may refuse to load into a
	// store that isn't empty unless replace is set.
	Load(ctx context.Context, d *Dump, replace bool) error
}

// ErrNotEmpty is returned by Load when the store already holds data.
var ErrNotEmpty = errors.New("this store already has accounts or conversations")

// Counts summarises a dump, for people.
func (d *Dump) Counts() map[string]int {
	return map[string]int{"users": len(d.Users), "bots": len(d.Bots), "conversations": len(d.Convs), "messages": len(d.Messages)}
}

// Dump implements Dumper.
func (s *MemStore) Dump(context.Context) (*Dump, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := &Dump{Version: DumpVersion, Seq: s.seq, Settings: map[string]string{}, Archived: map[string]map[string]time.Time{}}
	for _, b := range s.bots {
		d.Bots = append(d.Bots, cloneBot(b))
	}
	for _, c := range s.gens {
		d.Images = append(d.Images, c)
	}
	for _, c := range s.voices {
		d.Voices = append(d.Voices, c)
	}
	for _, c := range s.listeners {
		d.Listeners = append(d.Listeners, c)
	}
	for _, c := range s.films {
		d.Films = append(d.Films, c)
	}
	for k, v := range s.settings {
		d.Settings[k] = v
	}
	for kind, m := range s.records {
		for k, v := range m {
			d.Records = append(d.Records, RecordRow{Kind: kind, Key: k, Value: v})
		}
	}
	for h, t := range s.tokens {
		d.Tokens = append(d.Tokens, TokenRecord{Token: t, Hash: h})
	}
	for _, r := range s.usage {
		d.Usage = append(d.Usage, r)
	}
	for _, a := range s.autos {
		d.Autos = append(d.Autos, a)
	}
	for _, u := range s.users {
		d.Users = append(d.Users, userRecord(u))
	}
	for _, c := range s.convs {
		d.Convs = append(d.Convs, convRecord(*cloneConv(*c)))
	}
	for u, m := range s.archived {
		cp := map[string]time.Time{}
		for k, v := range m {
			cp[k] = v
		}
		d.Archived[u] = cp
	}
	for _, ms := range s.msgs {
		for _, m := range ms {
			d.Messages = append(d.Messages, publicMsg(m))
		}
	}
	d.sort()
	return d, nil
}

// sort puts a dump in a stable order (so dumps of the same data match).
func (d *Dump) sort() {
	sort.Slice(d.Bots, func(i, j int) bool { return d.Bots[i].Name < d.Bots[j].Name })
	sort.Slice(d.Images, func(i, j int) bool { return d.Images[i].Name < d.Images[j].Name })
	sort.Slice(d.Voices, func(i, j int) bool { return d.Voices[i].Name < d.Voices[j].Name })
	sort.Slice(d.Listeners, func(i, j int) bool { return d.Listeners[i].Name < d.Listeners[j].Name })
	sort.Slice(d.Films, func(i, j int) bool { return d.Films[i].Name < d.Films[j].Name })
	sort.Slice(d.Records, func(i, j int) bool {
		return d.Records[i].Kind+"\x00"+d.Records[i].Key < d.Records[j].Kind+"\x00"+d.Records[j].Key
	})
	sort.Slice(d.Tokens, func(i, j int) bool { return d.Tokens[i].Hash < d.Tokens[j].Hash })
	sort.Slice(d.Usage, func(i, j int) bool {
		return d.Usage[i].Scope+"|"+d.Usage[i].Period < d.Usage[j].Scope+"|"+d.Usage[j].Period
	})
	sort.Slice(d.Autos, func(i, j int) bool { return d.Autos[i].key() < d.Autos[j].key() })
	sort.Slice(d.Users, func(i, j int) bool { return d.Users[i].ID < d.Users[j].ID })
	sort.Slice(d.Convs, func(i, j int) bool { return d.Convs[i].ID < d.Convs[j].ID })
	sort.Slice(d.Messages, func(i, j int) bool { return d.Messages[i].Seq < d.Messages[j].Seq })
}

func (s *MemStore) empty() bool { return len(s.users) == 0 && len(s.convs) == 0 }

// Load implements Dumper.
func (s *MemStore) Load(_ context.Context, d *Dump, replace bool) error {
	if d.Version > DumpVersion {
		return errors.New("this backup is from a newer version of the server; update first")
	}
	// Embeddings are made outside the lock (they may be slow).
	vecs := make([]*compactVec, len(d.Messages))
	for i, m := range d.Messages {
		if m.Kind == MsgMessage {
			vecs[i] = compactOf(s.embedder.Embed(m.Content))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !replace && !s.empty() {
		return ErrNotEmpty
	}
	fresh := NewMemStore(s.embedder)
	fresh.seq = d.Seq
	for _, b := range d.Bots {
		fresh.bots[b.Name] = cloneBot(b)
	}
	for _, c := range d.Images {
		fresh.gens[c.Name] = c
	}
	for _, c := range d.Voices {
		fresh.voices[c.Name] = c
	}
	for _, c := range d.Listeners {
		fresh.listeners[c.Name] = c
	}
	for _, c := range d.Films {
		fresh.films[c.Name] = c
	}
	for k, v := range d.Settings {
		fresh.settings[k] = v
	}
	for _, r := range d.Records {
		if fresh.records[r.Kind] == nil {
			fresh.records[r.Kind] = map[string]string{}
		}
		fresh.records[r.Kind][r.Key] = r.Value
	}
	for _, t := range d.Tokens {
		fresh.tokens[t.Hash] = t.Token
	}
	for _, r := range d.Usage {
		fresh.usage[r.Scope+"|"+r.Period] = r
	}
	for _, a := range d.Autos {
		fresh.autos[a.key()] = a
	}
	for _, u := range d.Users {
		fresh.users[u.ID] = u.user()
	}
	for _, r := range d.Convs {
		c := r.conv()
		fresh.convs[c.ID] = cloneConv(c)
		if c.DirectKey != "" {
			fresh.direct[c.DirectKey] = c.ID
		}
	}
	for u, m := range d.Archived {
		cp := map[string]time.Time{}
		for k, v := range m {
			cp[k] = v
		}
		fresh.archived[u] = cp
	}
	for i, m := range d.Messages {
		if _, ok := fresh.convs[m.ConversationID]; !ok {
			continue // its conversation is gone
		}
		m.Data = cloneData(m.Data)
		m.Vector, m.vec = nil, vecs[i]
		fresh.msgs[m.ConversationID] = append(fresh.msgs[m.ConversationID], m)
		fresh.seq = max(fresh.seq, m.Seq)
	}
	for _, ms := range fresh.msgs {
		sort.Slice(ms, func(i, j int) bool { return ms[i].Seq < ms[j].Seq })
	}
	s.bots, s.gens, s.voices, s.listeners, s.films = fresh.bots, fresh.gens, fresh.voices, fresh.listeners, fresh.films
	s.settings, s.tokens, s.usage, s.autos, s.users = fresh.settings, fresh.tokens, fresh.usage, fresh.autos, fresh.users
	s.records = fresh.records
	s.convs, s.archived, s.direct, s.msgs, s.seq = fresh.convs, fresh.archived, fresh.direct, fresh.msgs, fresh.seq
	return nil
}

// Dumper is the store as given to NewService, for backups (secrets stay
// sealed in them), or nil if it can't be dumped.
func (s *Service) Dumper() Dumper {
	d, _ := s.rawStore.(Dumper)
	return d
}
