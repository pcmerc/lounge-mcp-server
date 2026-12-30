// Package chat is a multi-bot, multi-user chat backend: bots with their own
// model, prompt and tools; conversations mixing people and bots; and full
// message history in a Store (in-memory or MySQL).
package chat

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/media"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

const (
	KindUser = "user"
	KindBot  = "bot"

	KindSystem = "system" // author of event messages

	MsgMessage    = "message"
	MsgToolCall   = "tool_call"
	MsgToolResult = "tool_result"
	MsgEvent      = "event" // joins, leaves, failed replies

	ConvGroup  = "group"  // unnamed multi-party conversation (API default)
	ConvRoom   = "room"   // named room people can browse and join
	ConvDirect = "direct" // exactly two participants, one per pair

	VisPublic  = "public"
	VisPrivate = "private"

	ScopeConversation = "conversation"
	ScopeUser         = "user"

	maxIDLen = 191
)

var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
	botNameRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	techniqueRe = regexp.MustCompile(`^[a-z0-9_]+([&|][a-z0-9_]+){0,5}$`)
	colorRe     = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// InputError marks a problem with caller-supplied input.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// ModelError marks a failure talking to an LLM backend.
type ModelError struct{ Err error }

func (e *ModelError) Error() string { return e.Err.Error() }
func (e *ModelError) Unwrap() error { return e.Err }

// Profile is the public face of a user or bot. Persona and traits describe
// character; bots act them out, and are told users' personas.
type Profile struct {
	Avatar  string   `json:"avatar,omitempty"`  // an emoji or 1-2 letters
	Picture string   `json:"picture,omitempty"` // uploaded picture or clip (media avatar name); shown instead of Avatar
	Color   string   `json:"color,omitempty"`   // #rrggbb
	Bio     string   `json:"bio,omitempty"`     // short public description
	Persona string   `json:"persona,omitempty"`
	Traits  []string `json:"traits,omitempty"`
	// Voice for reading this person's or bot's messages aloud.
	VoiceBackend string `json:"voice_backend,omitempty"`
	VoiceSpeaker string `json:"voice_speaker,omitempty"`
	// Dictation (people only): which speech recognition server, the language
	// they speak ("" = the server's default, "auto" = detect), and whether to
	// send the message as soon as it's transcribed.
	SpeechBackend  string `json:"speech_backend,omitempty"`
	SpeechLanguage string `json:"speech_language,omitempty"`
	SpeechAutoSend bool   `json:"speech_auto_send,omitempty"`
	// How big profile pictures show next to messages for this person:
	// small (default), medium or large.
	AvatarSize string `json:"avatar_size,omitempty"`
	// The Lounge's colours for this person (people only, private to them):
	// theme "light", "dark" or "" (match the system); palette "" = felt.
	Theme   string `json:"theme,omitempty"`
	Palette string `json:"palette,omitempty"`
	// Email notifications while away (people only, private to them).
	Notify *NotifyPrefs `json:"notify,omitempty"`
}

// NotifyPrefs: what someone wants an email about when they're away.
type NotifyPrefs struct {
	Email    bool `json:"email"`    // on at all
	Direct   bool `json:"direct"`   // messages from people in direct chats
	Mentions bool `json:"mentions"` // @mentions in rooms and groups
	Bots     bool `json:"bots"`     // bots' replies in their direct chats
	Preview  bool `json:"preview"`  // include the message text
	// Push: notifications on devices that allowed them (separate from
	// email; the kinds above apply to both).
	Push bool `json:"push,omitempty"`
}

// Palettes are the Lounge's colour themes ("" and "linen" are the default;
// felt was, before 0.55).
var Palettes = []string{"linen", "felt", "ocean", "plum", "ember", "graphite"}

var speechLangRe = regexp.MustCompile(`^[a-z]{2,3}$`)

func (p *Profile) validateProfile() error {
	switch p.Theme {
	case "", "light", "dark":
	case "system":
		p.Theme = ""
	default:
		return inputErr("theme must be light, dark or system")
	}
	if p.Palette == "linen" {
		p.Palette = ""
	}
	if p.Palette != "" && !slices.Contains(Palettes, p.Palette) {
		return inputErr("unknown colour theme %q", p.Palette)
	}
	if len(p.Avatar) > 32 {
		return inputErr("avatar must be an emoji or a couple of letters")
	}
	if p.Picture != "" && !media.IsAvatarName(p.Picture) {
		return inputErr("picture must be an uploaded profile picture")
	}
	if p.Color != "" && !colorRe.MatchString(p.Color) {
		return inputErr("color must look like #3a7bd5")
	}
	if len(p.Bio) > 500 {
		return inputErr("bio must be at most 500 characters")
	}
	if len(p.Persona) > 4000 {
		return inputErr("persona must be at most 4000 characters")
	}
	if len(p.Traits) > 12 {
		return inputErr("at most 12 traits")
	}
	for _, t := range p.Traits {
		if strings.TrimSpace(t) == "" || len(t) > 40 {
			return inputErr("each trait must be 1-40 characters")
		}
	}
	if len(p.VoiceBackend) > 64 || len(p.VoiceSpeaker) > 100 {
		return inputErr("voice name is too long")
	}
	switch p.AvatarSize {
	case "", "small", "medium", "large":
	default:
		return inputErr("picture size must be small, medium or large")
	}
	if len(p.SpeechBackend) > 64 {
		return inputErr("speech recognition server name is too long")
	}
	if l := p.SpeechLanguage; l != "" && l != "auto" && !speechLangRe.MatchString(l) {
		return inputErr("speech language must be a code like en or de, or auto")
	}
	if (p.VoiceBackend == "") != (p.VoiceSpeaker == "") {
		return inputErr("choose both a voice server and a voice, or neither")
	}
	return nil
}

// User is a person's profile. PasswordHash is only used by the web UI.
type User struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Profile
	IsAdmin      bool   `json:"is_admin,omitempty"`
	PasswordHash string `json:"-"`
	// Email is private: never part of the public profile. It's verified
	// once its owner follows the link sent to it.
	Email         string    `json:"-"`
	EmailVerified bool      `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (u *User) Label() string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.ID
}

func (u *User) validate() error {
	if strings.TrimSpace(u.ID) == "" || len(u.ID) > maxIDLen {
		return inputErr("user id must be 1-%d characters", maxIDLen)
	}
	if len(u.DisplayName) > 80 {
		return inputErr("display name must be at most 80 characters")
	}
	return u.validateProfile()
}

// Bot is a configured chat persona.
type Bot struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Profile
	Owner string `json:"owner,omitempty"` // user id of the creator; empty = admin-managed
	// Access: who can use the bot (see access.go). nil = everyone.
	Access  *BotAccess `json:"access,omitempty"`
	Backend string     `json:"backend"`         // echo, ollama, openai, claude
	Model   string     `json:"model,omitempty"` // e.g. llama3.1:8b; empty = backend default
	// Fallbacks are backup models, tried in order when its own fails (fallback.go).
	Fallbacks    []ModelChoice `json:"fallbacks,omitempty"`
	SystemPrompt string        `json:"system_prompt,omitempty"`
	Temperature  *float64      `json:"temperature,omitempty"`
	MaxTokens    int           `json:"max_tokens,omitempty"`
	// Tools the bot may call: registry tool names plus memory_add / memory_search.
	Tools []string `json:"tools,omitempty"`
	// HistoryLimit is how many recent messages are sent as context (default 30).
	HistoryLimit int `json:"history_limit,omitempty"`
	// PromptCache: what may be cached, for providers with caching on: ""
	// nothing (the default), "system" instructions and tools (background
	// with the instructions), "latest" the conversation too (background in
	// the newest message); promptcache.go.
	PromptCache string `json:"prompt_cache,omitempty"`
	// CompactKeep: the messages kept when the ones before them are folded
	// into the summary (0 = two-thirds of HistoryLimit; compact.go).
	CompactKeep int `json:"compact_keep,omitempty"`
	// ShortenOver: older messages longer than this many characters are sent
	// shortened (0 = 8000, -1 = never; compact.go).
	ShortenOver int `json:"shorten_over,omitempty"`
	// ToolOutputMax: the characters of one tool result sent (0 = 16000;
	// the rest is read with more_output). ToolHistoryMax: a reply's tool
	// output before the earlier rounds' is shortened (0 = 48000, -1 =
	// never; tooloutput.go).
	ToolOutputMax  int `json:"tool_output_max,omitempty"`
	ToolHistoryMax int `json:"tool_history_max,omitempty"`
	// Recall adds up to this many older, relevant messages to the context.
	Recall int `json:"recall,omitempty"`
	// RecallScope: "conversation" (default) or "user" (all of the speaking
	// user's conversations).
	RecallScope   string `json:"recall_scope,omitempty"`
	MaxToolRounds int    `json:"max_tool_rounds,omitempty"` // default 5
	// Pictures: which generator the bot uses, how it asks for pictures
	// ("tool" or "inline", see images.go), a style added to its prompts,
	// and what to leave out of every picture (its negative prompt).
	ImageBackend  string `json:"image_backend,omitempty"`
	ImageMode     string `json:"image_mode,omitempty"`
	ImageStyle    string `json:"image_style,omitempty"`
	ImageNegative string `json:"image_negative,omitempty"`
	// Automatic pictures, decided by the server: "requests" (when someone
	// asks to see something) or "moments" (also at good moments, at most
	// every ImageEvery replies). Appearance keeps the bot looking the same.
	ImageAuto  string `json:"image_auto,omitempty"`
	ImageEvery int    `json:"image_every,omitempty"`
	ImageMax   int    `json:"image_max,omitempty"` // most pictures per reply (default 4, at most 8)
	Appearance string `json:"appearance,omitempty"`
	// Seeing photos people share (see vision.go): "direct" sends them to the
	// bot's own model (a vision model); "describe" has VisionModel, on
	// VisionBackend ("" = the bot's own backend), describe each photo once,
	// for text-only models.
	Vision        string `json:"vision,omitempty"`
	VisionModel   string `json:"vision_model,omitempty"`
	VisionBackend string `json:"vision_backend,omitempty"`
	// Video clips (see videos.go): which generator, and when the bot makes
	// one: "requests" (when someone asks for a video) or "inline" (also when
	// the bot writes [video: ...] itself). VideoStill paints a picture with
	// the bot's image generator first and animates it, which keeps the bot
	// looking like its pictures.
	VideoBackend string `json:"video_backend,omitempty"`
	VideoMode    string `json:"video_mode,omitempty"`
	VideoStyle   string `json:"video_style,omitempty"`
	VideoStill   bool   `json:"video_still,omitempty"`
	// Web search (see websearch.go): "tool" (the model searches when it
	// decides to; needs tool calling) or "auto" (the server looks things up
	// for questions that need it; works with any model).
	WebSearch string `json:"web_search,omitempty"`
	// Sources (links.go): "" marks links that don't check out (⚠);
	// "strict" leaves them out. LibraryOnly: the bot answers only from its
	// reference library, citing document and page (docs.go).
	Sources     string `json:"sources,omitempty"`
	LibraryOnly bool   `json:"library_only,omitempty"`
	// WebOnly: the bot answers factual questions only from what its web
	// searches find this turn, and says so when they find nothing.
	WebOnly bool `json:"web_only,omitempty"`
	// Skills are the skill ids the bot can use (skills.go).
	Skills []string `json:"skills,omitempty"`
	// NoSkillLoading: the bot doesn't get load_skill (to bring in more of
	// its skills while it answers): for small models that do best with one.
	NoSkillLoading bool `json:"no_skill_loading,omitempty"`
	// Files (see projects.go): "tool" (write_files and read_file tools) or
	// "blocks" (code blocks named with a file path become files; any model).
	Files string `json:"files,omitempty"`
	// optillm (backends of kind optillm only): the technique for each reply,
	// e.g. "spl", "re2" or "spl&memory", and whether SPL may learn new
	// strategies from this bot's conversations (see learning.go for the
	// Lounge's own lessons).
	Technique         string `json:"technique,omitempty"`
	TechniqueLearning bool   `json:"technique_learning,omitempty"`
	// Code: works in the conversation's code session (code_tools.go).
	Code bool `json:"code,omitempty"`
	// MCPServers: other MCP servers whose tools the bot can use (mcpclients.go).
	MCPServers []string `json:"mcp_servers,omitempty"`
	// The Lounge's own learning (see learning.go): reflect on room
	// conversations and ratings and suggest lessons for the owner to review.
	Learning    bool      `json:"learning,omitempty"`
	LearnDirect bool      `json:"learn_direct,omitempty"` // also from direct chats
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (b *Bot) Label() string {
	if b.DisplayName != "" {
		return b.DisplayName
	}
	return b.Name
}

func (b *Bot) historyLimit() int {
	if b.HistoryLimit <= 0 {
		return 30
	}
	return min(b.HistoryLimit, 500)
}

// codeToolRounds: steps in one reply while working in a code session.
func (b *Bot) codeToolRounds() int {
	if b.MaxToolRounds > 20 {
		return min(b.MaxToolRounds, 60)
	}
	return 40
}

func (b *Bot) maxToolRounds() int {
	if b.MaxToolRounds <= 0 {
		return 5
	}
	return min(b.MaxToolRounds, 20)
}

func (b *Bot) validateShape() error {
	if !botNameRe.MatchString(b.Name) {
		return inputErr("bot name must be 1-64 letters, digits, '-' or '_'")
	}
	seen, servers := map[string]bool{}, b.MCPServers[:0:0]
	for _, n := range b.MCPServers {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || seen[n] {
			continue
		}
		if !mcpNameRe.MatchString(n) {
			return inputErr("bad MCP server name %q", n)
		}
		seen[n] = true
		servers = append(servers, n)
	}
	if len(servers) > 20 {
		return inputErr("a bot can use at most 20 MCP servers")
	}
	b.MCPServers = servers
	b.Technique = strings.ToLower(strings.TrimSpace(b.Technique))
	if b.Technique != "" && !techniqueRe.MatchString(b.Technique) {
		return inputErr("bot %s: technique must be optillm slugs like spl, re2 or spl&memory", b.Name)
	}
	if b.Backend == "" {
		return inputErr("bot %s: backend is required", b.Name)
	}
	if b.HistoryLimit < 0 || b.Recall < 0 || b.MaxToolRounds < 0 || b.MaxTokens < 0 {
		return inputErr("bot %s: limits must not be negative", b.Name)
	}
	if b.CompactKeep < 0 || b.CompactKeep > 500 || b.ShortenOver < -1 {
		return inputErr("bot %s: compaction settings out of range", b.Name)
	}
	if b.ToolOutputMax < 0 || b.ToolOutputMax > 200000 || b.ToolHistoryMax < -1 || b.ToolHistoryMax > 2000000 {
		return inputErr("bot %s: tool output settings out of range", b.Name)
	}
	switch b.PromptCache {
	case PromptCacheOff, PromptCacheSystem, PromptCacheLatest, promptCacheOldOff:
	default:
		return inputErr("bot %s: prompt caching must be system, latest, or empty for nothing", b.Name)
	}
	if len(b.DisplayName) > 80 {
		return inputErr("bot %s: display name must be at most 80 characters", b.Name)
	}
	if err := b.validateProfile(); err != nil {
		return err
	}
	switch b.ImageMode {
	case "", ImageOff, ImageTool, ImageInline:
	default:
		return inputErr("bot %s: image_mode must be %q, %q or %q", b.Name, ImageOff, ImageTool, ImageInline)
	}
	if len(b.ImageStyle) > 500 {
		return inputErr("bot %s: image style must be at most 500 characters", b.Name)
	}
	if len(b.ImageNegative) > 500 {
		return inputErr("bot %s: what to leave out of pictures must be at most 500 characters", b.Name)
	}
	switch b.ImageAuto {
	case "", AutoOff, AutoRequests, AutoMoments:
	default:
		return inputErr("bot %s: image_auto must be %q, %q or %q", b.Name, AutoOff, AutoRequests, AutoMoments)
	}
	if b.ImageMax < 0 || b.ImageMax > maxImageMax {
		return inputErr("bot %s: pictures per reply must be 1-%d", b.Name, maxImageMax)
	}
	if b.ImageEvery < 0 || b.ImageEvery > 50 {
		return inputErr("bot %s: pictures can be at most every 1-50 replies", b.Name)
	}
	if len(b.Appearance) > 1000 {
		return inputErr("bot %s: appearance must be at most 1000 characters", b.Name)
	}
	b.VisionModel = strings.TrimSpace(b.VisionModel)
	b.VisionBackend = strings.TrimSpace(b.VisionBackend)
	if b.VisionBackend == b.Backend || b.Vision != VisionDescribe {
		b.VisionBackend = "" // the bot's own
	}
	switch b.Vision {
	case "", VisionOff, VisionDirect:
	case VisionDescribe:
		if b.VisionModel == "" {
			return inputErr("bot %s: name the vision model that describes photos, e.g. gemma3:4b", b.Name)
		}
	default:
		return inputErr("bot %s: vision must be %q, %q or %q", b.Name, VisionOff, VisionDirect, VisionDescribe)
	}
	if len(b.VisionModel) > 200 {
		return inputErr("bot %s: vision model name is too long", b.Name)
	}
	if b.Recall > 50 {
		return inputErr("bot %s: recall must be at most 50", b.Name)
	}
	switch b.RecallScope {
	case "", ScopeConversation, ScopeUser:
	default:
		return inputErr("bot %s: recall_scope must be %q or %q", b.Name, ScopeConversation, ScopeUser)
	}
	return nil
}

type Participant struct {
	Kind     string    `json:"kind"` // user or bot
	ID       string    `json:"id"`   // user id, or bot name
	Name     string    `json:"name,omitempty"`
	JoinedAt time.Time `json:"joined_at"`
}

func (p Participant) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return p.ID
}

func (p Participant) validate() error {
	if p.Kind != KindUser && p.Kind != KindBot {
		return inputErr("participant kind must be %q or %q", KindUser, KindBot)
	}
	if strings.TrimSpace(p.ID) == "" {
		return inputErr("participant id is required")
	}
	if len(p.ID) > maxIDLen || len(p.Name) > 255 {
		return inputErr("participant id or name too long")
	}
	return nil
}

type Conversation struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"`       // group, room or direct
	Visibility   string            `json:"visibility"` // public or private
	Title        string            `json:"title"`
	Description  string            `json:"description,omitempty"`
	CreatedBy    string            `json:"created_by,omitempty"`
	DirectKey    string            `json:"-"`
	Metadata     map[string]string `json:"metadata,omitempty"`
	Participants []Participant     `json:"participants"`
	// A room archived for everyone is read-only until it's reopened.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	ArchivedBy string     `json:"archived_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// Archived reports whether the conversation is archived for everyone.
func (c *Conversation) Archived() bool { return c.ArchivedAt != nil }

func (c *Conversation) find(kind, id string) (Participant, bool) {
	for _, p := range c.Participants {
		if p.Kind == kind && p.ID == id {
			return p, true
		}
	}
	return Participant{}, false
}

// IsMember reports whether the given participant is in the conversation.
func (c *Conversation) IsMember(kind, id string) bool {
	_, ok := c.find(kind, id)
	return ok
}

func (c *Conversation) bots() []string {
	var out []string
	for _, p := range c.Participants {
		if p.Kind == KindBot {
			out = append(out, p.ID)
		}
	}
	return out
}

type Message struct {
	Seq            int64          `json:"seq"`
	ID             string         `json:"id"`
	ConversationID string         `json:"conversation_id"`
	AuthorKind     string         `json:"author_kind"`
	AuthorID       string         `json:"author_id"`
	AuthorName     string         `json:"author_name,omitempty"`
	Kind           string         `json:"kind"` // message, tool_call, tool_result
	Content        string         `json:"content"`
	Data           map[string]any `json:"data,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	Score          float64        `json:"score,omitempty"`
	Vector         []float32      `json:"-"`
	vec            *compactVec    // the in-memory stores' word vector (vecs.go)
}

type ConversationFilter struct {
	ParticipantKind string
	ParticipantID   string
	Kind            string    // optional: only this kind
	Visibility      string    // optional: only this visibility
	Before          time.Time // only conversations updated before this (cursor)
	Limit           int
}

type MessageQuery struct {
	BeforeSeq    int64 // 0 = latest
	AfterSeq     int64 // if set: the first Limit messages after this seq
	Limit        int
	IncludeTools bool
}

// SearchQuery ranks chat messages (kind=message only) by similarity. It must
// be scoped to a conversation or to a participant's conversations.
type SearchQuery struct {
	Query           string
	ConversationID  string
	ParticipantKind string
	ParticipantID   string
	BeforeSeq       int64
	Limit           int
	// Filter narrows the search (Service.SearchMessages only; stores ignore it).
	Filter SearchFilter
	// By is who's searching, for sharing out turns (searchgate.go); empty
	// counts it against the participant or conversation searched.
	By string
}

// Store persists bots, conversations and messages.
type Store interface {
	UpsertBot(ctx context.Context, b Bot) (Bot, error)
	GetBot(ctx context.Context, name string) (Bot, error)
	ListBots(ctx context.Context) ([]Bot, error)
	DeleteBot(ctx context.Context, name string) error

	UpsertImageBackend(ctx context.Context, c imagegen.Config) (imagegen.Config, error)
	GetImageBackend(ctx context.Context, name string) (imagegen.Config, error)
	ListImageBackends(ctx context.Context) ([]imagegen.Config, error) // sorted by name
	DeleteImageBackend(ctx context.Context, name string) error

	UpsertTTSBackend(ctx context.Context, c tts.Config) (tts.Config, error)
	GetTTSBackend(ctx context.Context, name string) (tts.Config, error)
	ListTTSBackends(ctx context.Context) ([]tts.Config, error) // sorted by name
	DeleteTTSBackend(ctx context.Context, name string) error

	UpsertSTTBackend(ctx context.Context, c stt.Config) (stt.Config, error)
	GetSTTBackend(ctx context.Context, name string) (stt.Config, error)
	ListSTTBackends(ctx context.Context) ([]stt.Config, error) // sorted by name
	DeleteSTTBackend(ctx context.Context, name string) error

	UpsertVideoBackend(ctx context.Context, c videogen.Config) (videogen.Config, error)
	GetVideoBackend(ctx context.Context, name string) (videogen.Config, error)
	ListVideoBackends(ctx context.Context) ([]videogen.Config, error) // sorted by name
	DeleteVideoBackend(ctx context.Context, name string) error

	CreateUser(ctx context.Context, u User) (User, error) // ErrExists if taken
	UpdateUser(ctx context.Context, u User) (User, error) // profile fields only
	GetUser(ctx context.Context, id string) (User, error)
	ListUsers(ctx context.Context, limit int) ([]User, error)
	SetUserAdmin(ctx context.Context, id string, admin bool) error
	SetUserPassword(ctx context.Context, id, hash string) error
	// SetUserEmail sets (or with "" clears) an account's email; ErrExists if
	// another account uses it. Emails are compared case-insensitively.
	SetUserEmail(ctx context.Context, id, email string, verified bool) error
	UserByEmail(ctx context.Context, email string) (User, error)

	// One-time tokens for links sent by email (verify, invite, reset). Only a
	// hash of each token is stored.
	SaveToken(ctx context.Context, t Token) error
	GetToken(ctx context.Context, hash string) (Token, error) // ErrNotFound if missing or expired
	DeleteToken(ctx context.Context, hash string) error
	DeleteUserTokens(ctx context.Context, kind, userID string) error
	// DeleteUser removes the account along with its archive marks and
	// auto-reply settings. Conversations and messages are the caller's job.
	DeleteUser(ctx context.Context, id string) error

	// Settings are server-wide switches set by admins (name → value).
	Settings(ctx context.Context) (map[string]string, error)
	SetSetting(ctx context.Context, name, value string) error

	// Records are small items kept one per row, for lists that grow (pins,
	// saved messages, schedules, libraries, encryption keys): a kind and a
	// key name each one. Records lists a kind's items whose keys start with
	// prefix ("" = all); DeleteRecords removes them.
	PutRecord(ctx context.Context, kind, key, value string) error
	DeleteRecord(ctx context.Context, kind, key string) error
	Records(ctx context.Context, kind, prefix string) (map[string]string, error)
	DeleteRecords(ctx context.Context, kind, prefix string) error

	// Token usage, added up per scope ("provider:claude", "bot:kai",
	// "user:ann") and period ("2026-10-27" for a day, "2026-10" for a month).
	AddUsage(ctx context.Context, scope, period string, t TokenCount) error
	GetUsage(ctx context.Context, scope, period string) (UsageRow, error) // zero row if none
	ListUsage(ctx context.Context, period string) ([]UsageRow, error)
	// DeleteUsage removes a scope's counts for every period ("" = everything).
	DeleteUsage(ctx context.Context, scope string) error
	UsageScopes(ctx context.Context) ([]string, error) // every scope with counts, any period

	// CreateConversation returns ErrExists if a direct conversation with the
	// same DirectKey already exists.
	CreateConversation(ctx context.Context, c Conversation) (Conversation, error)
	GetDirect(ctx context.Context, directKey string) (Conversation, error)
	GetConversation(ctx context.Context, id string) (Conversation, error)
	ListConversations(ctx context.Context, f ConversationFilter) ([]Conversation, error)
	AddParticipant(ctx context.Context, conversationID string, p Participant) error
	RemoveParticipant(ctx context.Context, conversationID, kind, id string) error
	DeleteConversation(ctx context.Context, id string) error
	// SetConversationArchived archives a conversation for everyone (at set)
	// or reopens it (at nil).
	SetConversationArchived(ctx context.Context, id string, at *time.Time, by string) error
	// Personal archive: conversations a user has put away for themselves.
	SetUserArchived(ctx context.Context, userID, convID string, archived bool) error
	UserArchived(ctx context.Context, userID string) (map[string]time.Time, error)

	// AppendMessage assigns ID, Seq and CreatedAt and bumps the
	// conversation's UpdatedAt.
	AppendMessage(ctx context.Context, m Message) (Message, error)
	GetMessage(ctx context.Context, conversationID, messageID string) (Message, error)
	// UpdateMessage changes a message's Content and Data (an edit, or a
	// reply that was continued); its id, number and time stay.
	UpdateMessage(ctx context.Context, m Message) (Message, error)
	// DeleteMessages removes messages from a conversation; ids that aren't
	// there are ignored. It returns how many were removed.
	DeleteMessages(ctx context.Context, conversationID string, ids []string) (int, error)

	// Auto replies (see autoreply.go), one setting per participant per conversation.
	SetAutoReply(ctx context.Context, a AutoReply) (AutoReply, error)
	DeleteAutoReply(ctx context.Context, conversationID, kind, id string) error
	ListAutoReplies(ctx context.Context, conversationID string) ([]AutoReply, error) // "" = every conversation
	// ListMessages returns up to Limit messages before BeforeSeq, oldest first.
	ListMessages(ctx context.Context, conversationID string, q MessageQuery) ([]Message, error)
	SearchMessages(ctx context.Context, q SearchQuery) ([]Message, error)
}

func now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// storedTime is t as the stores keep it: UTC, to the microsecond (MySQL's
// DATETIME(6) holds no more, and the driver drops the rest), so every
// store, and a backup moved between them, gives back the same time.
func storedTime(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func clampLimit(n, def, max int) int {
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// Token is a one-time link sent by email.
type Token struct {
	Hash      string    `json:"-"`
	Kind      string    `json:"kind"` // verify, invite, reset
	UserID    string    `json:"user_id,omitempty"`
	Email     string    `json:"email,omitempty"`
	Data      string    `json:"data,omitempty"` // e.g. an invite's display name and admin flag (JSON)
	CreatedBy string    `json:"created_by,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

// UsageRow is token usage for one scope in one period.
type UsageRow struct {
	Scope        string `json:"scope"`
	Period       string `json:"period"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Calls        int64  `json:"calls"`
	// The parts of InputTokens read from and written to a provider's
	// prompt cache (promptcache.go).
	CacheReadTokens  int64 `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64 `json:"cache_write_tokens,omitempty"`
}

// TokenCount is one call's tokens, as usage adds them up.
type TokenCount struct {
	In, Out, CacheRead, CacheWrite int
}
