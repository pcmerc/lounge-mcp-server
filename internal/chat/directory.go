package chat

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

// The directory is what every open page keeps a copy of: people, bots,
// switches and settings, generators and servers. When it changes, the
// version changes and a "directory" event goes out, so pages that are
// already open reload it instead of showing stale names until a refresh.
//
// The version lives in this process. With several servers sharing one
// MySQL database, a page notices another server's changes when it next
// talks to that server, or when it's reloaded.

// directoryChannel is the hub key for directory events; never a conversation ID.
const directoryChannel = "\x00directory"

// directoryVersion is per process: start time plus a counter, so a restart
// also tells pages to reload.
type directoryVersion struct {
	start string
	n     atomic.Int64
}

func newDirectoryVersion() *directoryVersion {
	return &directoryVersion{start: strconv.FormatInt(time.Now().UnixNano(), 36)}
}

func (v *directoryVersion) String() string {
	return v.start + "." + strconv.FormatInt(v.n.Load(), 10)
}

// DirectoryVersion changes whenever the directory does.
func (s *Service) DirectoryVersion() string { return s.dirVersion.String() }

// SubscribeDirectory delivers an event each time the directory changes.
func (s *Service) SubscribeDirectory() (<-chan Event, func()) {
	return s.hub.Subscribe(directoryChannel)
}

func (s *Service) directoryChanged() {
	s.dirVersion.n.Add(1)
	s.hub.Publish(Event{Type: "directory", ConversationID: directoryChannel, Name: s.dirVersion.String()})
}

// watchedStore passes everything to the real store and notes directory
// changes, so every path (the Lounge, the MCP endpoint, startup files, sign
// ups) is covered without each remembering to.
type watchedStore struct {
	Store
	changed func()
	botGone func(name string) // a bot was deleted
}

func (w watchedStore) note(err error) error {
	if err == nil {
		w.changed()
	}
	return err
}

func (w watchedStore) UpsertBot(ctx context.Context, b Bot) (Bot, error) {
	out, err := w.Store.UpsertBot(ctx, b)
	return out, w.note(err)
}
func (w watchedStore) DeleteBot(ctx context.Context, name string) error {
	err := w.note(w.Store.DeleteBot(ctx, name))
	if err == nil && w.botGone != nil {
		w.botGone(name)
	}
	return err
}
func (w watchedStore) CreateUser(ctx context.Context, u User) (User, error) {
	out, err := w.Store.CreateUser(ctx, u)
	return out, w.note(err)
}
func (w watchedStore) UpdateUser(ctx context.Context, u User) (User, error) {
	out, err := w.Store.UpdateUser(ctx, u)
	return out, w.note(err)
}
func (w watchedStore) SetUserAdmin(ctx context.Context, id string, admin bool) error {
	return w.note(w.Store.SetUserAdmin(ctx, id, admin))
}
func (w watchedStore) DeleteUser(ctx context.Context, id string) error {
	return w.note(w.Store.DeleteUser(ctx, id))
}
func (w watchedStore) SetSetting(ctx context.Context, name, value string) error {
	return w.note(w.Store.SetSetting(ctx, name, value))
}
func (w watchedStore) UpsertImageBackend(ctx context.Context, c imagegen.Config) (imagegen.Config, error) {
	out, err := w.Store.UpsertImageBackend(ctx, c)
	return out, w.note(err)
}
func (w watchedStore) DeleteImageBackend(ctx context.Context, name string) error {
	return w.note(w.Store.DeleteImageBackend(ctx, name))
}
func (w watchedStore) UpsertVideoBackend(ctx context.Context, c videogen.Config) (videogen.Config, error) {
	out, err := w.Store.UpsertVideoBackend(ctx, c)
	return out, w.note(err)
}
func (w watchedStore) DeleteVideoBackend(ctx context.Context, name string) error {
	return w.note(w.Store.DeleteVideoBackend(ctx, name))
}
func (w watchedStore) UpsertTTSBackend(ctx context.Context, c tts.Config) (tts.Config, error) {
	out, err := w.Store.UpsertTTSBackend(ctx, c)
	return out, w.note(err)
}
func (w watchedStore) DeleteTTSBackend(ctx context.Context, name string) error {
	return w.note(w.Store.DeleteTTSBackend(ctx, name))
}
func (w watchedStore) UpsertSTTBackend(ctx context.Context, c stt.Config) (stt.Config, error) {
	out, err := w.Store.UpsertSTTBackend(ctx, c)
	return out, w.note(err)
}
func (w watchedStore) DeleteSTTBackend(ctx context.Context, name string) error {
	return w.note(w.Store.DeleteSTTBackend(ctx, name))
}
