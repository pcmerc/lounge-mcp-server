package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"regexp"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/ids"
	"mcpserver/internal/llm"
	"mcpserver/internal/media"
	"mcpserver/internal/memory"
	"mcpserver/internal/plugins"
	"mcpserver/internal/tools"
)

const (
	maxContentLen   = 64 << 10
	maxToolOutput   = 8000
	toolCallTimeout = 60 * time.Second
)

// Service runs conversations: it stores messages, decides which bots reply,
// builds each bot's context and runs its tool-calling loop.
type Service struct {
	activityPruner func(time.Time)                  // datacontrols.go
	modelObserver  func(ModelCall)                  // monitoring.go
	onActivity     func(user string, a Activity)    // see OnActivity (apitokens.go)
	onAgentAlert   func(a Agent, kind, text string) // see OnAgentAlert (agentmgmt.go)
	agentWatchOnce sync.Once
	listeners      []func(Message) // see OnMessage
	listenersMu    sync.RWMutex
	learn          *learnState // see learning.go
	learnOnce      sync.Once
	code           codeState // see code.go
	store          Store
	models         map[string]llm.Model
	tools          *tools.Registry
	memory         memory.Store
	log            *log.Logger
	locks          keyedLocks
	hub            *Hub
	media          *media.Store  // nil = pictures and reading aloud off
	embedQ         chan embedJob // background embeddings (semantic.go)
	sweepMu        sync.Mutex    // one auto-delete sweep at a time (moderation.go)
	stats          statsState    // daily counts for the admin dashboard (stats.go)
	embedQOnce     sync.Once
	busy           *busySet
	consoleFilesMu sync.Mutex        // console_files.go
	pluginsOnce    sync.Once         // plugins.go
	reservedUser   func(string) bool // names an SSO account may not take (sso.go)
	skillMemoMu    sync.Mutex        // skills.go
	skillMemo      map[string]skillMemo
	pluginBrowse   *browseCache
	testFetcher    *plugins.Fetcher // tests only

	voiceOnce sync.Once
	voice     *voiceState

	noToolsWarned sync.Map // bot|model -> told the conversation its tools are off

	videoOnce sync.Once
	videoJobs *videoJobs

	runOnce sync.Once
	running *runSet

	settingsOnce sync.Once
	umemMu       sync.Mutex // people's memory (usermemory.go)
	readerMu     sync.Mutex // document readers: one file at a time each (docreaders.go)
	readerSlots  map[string]chan struct{}
	pageSlots    chan struct{} // drawing PDF pages for the page viewer (library.go)
	labMu        sync.Mutex    // the document lab (doclab.go)
	labStops     map[string]context.CancelFunc
	labSlots     chan struct{}
	spendOnce    sync.Once // spending (spending.go)
	spendSt      *spendState
	settingsC    *settingsCache

	autoOnce sync.Once
	autos    *autoTimers

	// QuietUnit is the length of a minute for "speak up after a quiet
	// spell" (tests shorten it). Zero means a real minute.
	QuietUnit time.Duration

	// ReplyTimeout bounds background (async) bot replies. Default 5 minutes.
	ReplyTimeout time.Duration

	dirVersion *directoryVersion // see directory.go

	sealer   *sealer // encrypts saved secrets (sealed.go)
	rawStore Store   // the store without encryption, for SealExisting

	projOnce sync.Once     // see projects.go
	projIdx  *projectIndex // which messages made project versions

	mcpOnce sync.Once // see mcpclients.go
	mcp     *mcpConns

	schedOnce sync.Once // see schedules.go
	sched     *schedState

	searches searchGate // see searchgate.go
	recOnce  sync.Once  // see records.go
	recs     *recordCache

	reuseOnce sync.Once // reused answers (reuse.go)
	reuses    *reuseStore
}

func NewService(store Store, models map[string]llm.Model, reg *tools.Registry, mem memory.Store, logger *log.Logger) *Service {
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	if reg == nil {
		reg = tools.NewRegistry()
	}
	s := &Service{
		busy:   &busySet{m: map[string]bool{}},
		models: models, tools: reg, memory: mem, log: logger,
		locks: keyedLocks{m: map[string]*lockEntry{}}, hub: NewHub(), ReplyTimeout: 5 * time.Minute,
		dirVersion: newDirectoryVersion(),
		pageSlots:  make(chan struct{}, 2),
		labStops:   map[string]context.CancelFunc{},
		labSlots:   make(chan struct{}, 2),
	}
	s.sealer = &sealer{}
	s.rawStore = store
	s.store = watchedStore{Store: sealedStore{Store: store, s: s.sealer}, changed: s.directoryChanged, botGone: s.forgetBotStats}
	return s
}

func (s *Service) Store() Store { return s.store }

// ---------------------------------------------------------------- bots

// SaveBot validates and creates or replaces a bot.
func (s *Service) SaveBot(ctx context.Context, b Bot) (Bot, error) {
	if err := b.validateShape(); err != nil {
		return Bot{}, err
	}
	if err := b.Access.normalize(); err != nil {
		return Bot{}, inputErr("bot %s: %v", b.Name, err)
	}
	if b.Access != nil && !b.Access.Restricted {
		b.Access = nil // everyone
	}
	if strings.EqualFold(b.Name, ConsoleBotName) {
		if _, err := s.store.GetBot(ctx, b.Name); err != nil {
			return Bot{}, inputErr("the name %q is taken by Code", b.Name)
		}
	}
	if _, ok := s.chatModel(b.Backend); !ok {
		return Bot{}, inputErr("bot %s: unknown backend %q (available: %s)", b.Name, b.Backend, strings.Join(s.backendNames(), ", "))
	}
	if err := s.checkFallbacks(&b); err != nil { // fallback.go
		return Bot{}, err
	}
	if b.VisionBackend != "" {
		if _, ok := s.chatModel(b.VisionBackend); !ok {
			return Bot{}, inputErr("bot %s: unknown backend %q for the vision model (available: %s)", b.Name, b.VisionBackend, strings.Join(s.backendNames(), ", "))
		}
	}
	for _, name := range b.Tools {
		if name == pollToolName {
			continue
		}
		if isMemoryTool(name) {
			if s.memory == nil {
				return Bot{}, inputErr("bot %s: %s needs a memory store", b.Name, name)
			}
			continue
		}
		if _, ok := s.tools.Get(name); !ok {
			return Bot{}, inputErr("bot %s: unknown tool %q", b.Name, name)
		}
	}
	if err := s.checkVoice(ctx, b.Profile); err != nil {
		return Bot{}, err
	}
	if b.ImageBackend != "" {
		if _, err := s.store.GetImageBackend(ctx, b.ImageBackend); err != nil {
			return Bot{}, inputErr("bot %s: there's no image generator called %q", b.Name, b.ImageBackend)
		}
	}
	if b.VideoBackend != "" {
		if _, err := s.store.GetVideoBackend(ctx, b.VideoBackend); err != nil {
			return Bot{}, inputErr("bot %s: there's no video generator called %q", b.Name, b.VideoBackend)
		}
	}
	if len(b.Skills) > 0 { // known, usable by this bot, once each
		seen, kept := map[string]bool{}, b.Skills[:0:0]
		for _, id := range b.Skills {
			sk, ok := s.SkillByID(id)
			if !ok || seen[id] {
				continue
			}
			if !SkillUsableBy(sk, b) {
				return Bot{}, inputErr("bot %s can't use /%s: it's someone's private skill", b.Name, sk.Name)
			}
			seen[id] = true
			kept = append(kept, id)
		}
		if max := s.SkillLimits().PerBot; len(kept) > max {
			return Bot{}, inputErr("a bot can have up to %d skills (an admin can change this under Skills → Skill settings)", max)
		}
		b.Skills = kept
	}
	if b.Sources != "" && b.Sources != SourcesStrict {
		return Bot{}, inputErr("bot %s: sources must be empty or strict", b.Name)
	}
	switch b.WebSearch {
	case "", WebOff, WebTool, WebAuto, WebResearch:
	default:
		return Bot{}, inputErr("bot %s: web search must be off, tool or auto", b.Name)
	}
	switch b.Files {
	case "", FilesOff, FilesTool, FilesBlocks:
	default:
		return Bot{}, inputErr("bot %s: files must be off, tool or blocks", b.Name)
	}
	switch b.VideoMode {
	case "", VideoOff, VideoRequests, VideoInline:
	default:
		return Bot{}, inputErr("bot %s: video mode must be off, requests or inline", b.Name)
	}
	if len(b.VideoStyle) > 500 {
		return Bot{}, inputErr("bot %s: video style must be at most 500 characters", b.Name)
	}
	return s.store.UpsertBot(ctx, b)
}

// ---------------------------------------------------------------- conversations

type NewConversation struct {
	Kind        string            `json:"kind"`       // group (default) or room; use OpenDirect for direct
	Visibility  string            `json:"visibility"` // private (default) or public
	Title       string            `json:"title"`
	Description string            `json:"description"`
	CreatedBy   string            `json:"created_by"`
	Users       []Participant     `json:"users"`
	Bots        []string          `json:"bots"`
	Metadata    map[string]string `json:"metadata"`
}

func (s *Service) CreateConversation(ctx context.Context, nc NewConversation) (Conversation, error) {
	nc.Title = strings.TrimSpace(nc.Title)
	if len(nc.Title) > 120 {
		return Conversation{}, inputErr("title must be at most 120 characters")
	}
	if len(nc.Description) > 1000 {
		return Conversation{}, inputErr("description must be at most 1000 characters")
	}
	switch nc.Kind {
	case "":
		nc.Kind = ConvGroup
	case ConvGroup:
	case ConvRoom:
		if nc.Title == "" {
			return Conversation{}, inputErr("a room needs a name")
		}
	case ConvDirect:
		return Conversation{}, inputErr("use openDirect for direct conversations")
	default:
		return Conversation{}, inputErr("kind must be %q or %q", ConvGroup, ConvRoom)
	}
	switch nc.Visibility {
	case "":
		nc.Visibility = VisPrivate
	case VisPrivate, VisPublic:
	default:
		return Conversation{}, inputErr("visibility must be %q or %q", VisPublic, VisPrivate)
	}
	var ps []Participant
	for _, u := range nc.Users {
		u.Kind = KindUser
		if err := u.validate(); err != nil {
			return Conversation{}, err
		}
		ps = append(ps, s.participantFor(ctx, u))
	}
	for _, name := range nc.Bots {
		b, err := s.botByName(ctx, name)
		if err != nil {
			return Conversation{}, err
		}
		ps = append(ps, Participant{Kind: KindBot, ID: b.Name, Name: b.Label()})
	}
	if len(ps) == 0 {
		return Conversation{}, inputErr("a conversation needs at least one user or bot")
	}
	return s.store.CreateConversation(ctx, Conversation{
		Kind: nc.Kind, Visibility: nc.Visibility, Title: nc.Title, Description: nc.Description,
		CreatedBy: nc.CreatedBy, Metadata: nc.Metadata, Participants: ps,
	})
}

// AddParticipant adds a user, or a bot by name, to a conversation and posts
// a notice. `by` is the user who added them (empty or equal = they joined).
func (s *Service) AddParticipant(ctx context.Context, convID string, p Participant, by string) (Conversation, error) {
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return Conversation{}, err
	}
	if err := writable(&conv); err != nil {
		return Conversation{}, err
	}
	switch p.Kind {
	case KindBot:
		b, err := s.botByName(ctx, p.ID)
		if err != nil {
			return Conversation{}, err
		}
		p.Name = b.Label()
	case KindUser:
		if err := p.validate(); err != nil {
			return Conversation{}, err
		}
		p = s.participantFor(ctx, p)
	default:
		return Conversation{}, inputErr("participant kind must be %q or %q", KindUser, KindBot)
	}
	if conv.IsMember(p.Kind, p.ID) {
		return conv, nil
	}
	if p.Kind == KindUser && s.Removed(convID, p.ID) {
		if by == "" || by == p.ID {
			return Conversation{}, inputErr("you were removed from this room: ask a moderator to invite you back")
		}
		_ = s.recDel(ctx, recRemoved, convID+"/"+p.ID) // invited back
	}
	if conv.Kind == ConvDirect {
		return Conversation{}, inputErr("direct conversations are between two participants; start a room instead")
	}
	if conv.Kind == ConvConsole {
		return Conversation{}, inputErr("console chats are just yours")
	}
	if err := s.store.AddParticipant(ctx, convID, p); err != nil {
		return Conversation{}, err
	}
	text := p.Label() + " joined"
	if by != "" && !(p.Kind == KindUser && p.ID == by) {
		text = s.userLabel(ctx, by) + " added " + p.Label()
	}
	s.event(ctx, convID, text, map[string]any{"event": "join", "kind": p.Kind, "id": p.ID})
	return s.store.GetConversation(ctx, convID)
}

func (s *Service) botByName(ctx context.Context, name string) (Bot, error) {
	b, err := s.store.GetBot(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return Bot{}, inputErr("unknown bot %q", name)
	}
	return b, err
}

// ---------------------------------------------------------------- sending

type SendParams struct {
	ConversationID string      `json:"conversation_id"`
	User           Participant `json:"user"`
	Content        string      `json:"content"`
	Bot            string      `json:"bot"`   // which bot replies; default: @mentions, else the only bot
	Reply          *bool       `json:"reply"` // false = just post the message
	// Async returns as soon as the message is stored; replies arrive as
	// events (see Subscribe) and in the history. Failures post a notice.
	Async bool `json:"async"`
	// Images are pictures the person uploaded (already stored in the media
	// folder). Set only by trusted callers, never from JSON.
	Images []ImageRef `json:"-"`
	// Files are added to a project (Project, or the current one) as a new
	// version made by this message. Trusted callers only. Without a caption
	// they don't ask bots to reply.
	Files   []FileInput `json:"-"`
	Project string      `json:"-"`
	// ReplyTo is the id of the message this one answers (shown quoted).
	ReplyTo string `json:"reply_to,omitempty"`
	// Docs are documents the person attached (already stored; see docs.go).
	// Trusted callers only.
	Docs []DocRef `json:"-"`
	// Shared are other files the person attached, for download (already
	// stored; see sharedfiles.go). Trusted callers only. With nothing else,
	// they don't ask bots to reply: bots can't open them.
	Shared []SharedFile `json:"-"`
	// E2E is an end-to-end encrypted message (e2e.go). Trusted callers only.
	E2E *E2EPayload `json:"-"`
	// E2EFiles are its encrypted files, already uploaded (SaveSealedFile).
	E2EFiles []string `json:"-"`
	// Thread is the message whose thread this goes in (threads.go); bots
	// answer in the same thread.
	Thread string `json:"thread,omitempty"`
}

type SendResult struct {
	Message Message   `json:"message"`
	Replies []Message `json:"replies"`
	Note    string    `json:"note,omitempty"`
}

// Send posts a user's message and runs the replying bots in order. If a bot
// fails, the result so far (including the stored user message) is returned
// with the error.
func (s *Service) Send(ctx context.Context, p SendParams) (SendResult, error) {
	if p.E2E != nil {
		p.Content = E2EPlaceholder
	}
	content := strings.TrimSpace(p.Content)
	if content == "" && (len(p.Files) > 0 || (len(p.Shared) > 0 && len(p.Images) == 0 && len(p.Docs) == 0)) {
		no := false
		p.Reply = &no
	}
	if content == "" && len(p.Images) == 0 && len(p.Files) == 0 && len(p.Docs) == 0 && len(p.Shared) == 0 {
		return SendResult{}, inputErr("content is required")
	}
	if len(content) > maxContentLen {
		return SendResult{}, inputErr("content longer than %d bytes", maxContentLen)
	}
	p.User.Kind = KindUser
	if err := p.User.validate(); err != nil {
		return SendResult{}, err
	}

	unlock := s.locks.lock(p.ConversationID)
	defer unlock()

	conv, err := s.store.GetConversation(ctx, p.ConversationID)
	if err != nil {
		return SendResult{}, err
	}
	if err := writable(&conv); err != nil {
		return SendResult{}, err
	}
	if err := s.e2eCheck(&conv, &p); err != nil {
		return SendResult{}, err
	}
	p.User = s.participantFor(ctx, p.User)
	if existing, ok := conv.find(KindUser, p.User.ID); !ok {
		if conv.Kind == ConvDirect || conv.Kind == ConvConsole {
			return SendResult{}, inputErr("you're not part of this conversation")
		}
		if conv, err = s.AddParticipant(ctx, conv.ID, p.User, ""); err != nil {
			return SendResult{}, err
		}
	} else if p.User.Name != "" && existing.Name != p.User.Name {
		if err := s.store.AddParticipant(ctx, conv.ID, p.User); err != nil { // refresh display name
			return SendResult{}, err
		}
		if conv, err = s.store.GetConversation(ctx, conv.ID); err != nil {
			return SendResult{}, err
		}
	}
	author, _ := conv.find(KindUser, p.User.ID)
	if p.Thread != "" {
		root, err := s.threadRoot(ctx, conv.ID, p.Thread)
		if err != nil {
			return SendResult{}, err
		}
		p.Thread = root.ID
		ctx = WithThread(ctx, root.ID)
	}

	userMsg := Message{
		ConversationID: conv.ID, AuthorKind: KindUser, AuthorID: author.ID, AuthorName: author.Label(),
		Kind: MsgMessage, Content: content,
	}
	if len(p.Images) > 0 {
		userMsg.Data = map[string]any{"images": imagesData(p.Images)}
	}
	var replyTo *Message
	if p.ReplyTo != "" {
		target, err := s.store.GetMessage(ctx, conv.ID, p.ReplyTo)
		if err != nil || target.Kind != MsgMessage {
			return SendResult{}, inputErr("the message you're replying to is gone")
		}
		replyTo = &target
		if userMsg.Data == nil {
			userMsg.Data = map[string]any{}
		}
		userMsg.Data["reply_to"] = replyData(target)
	}
	if len(p.Docs) > 0 {
		if userMsg.Data == nil {
			userMsg.Data = map[string]any{}
		}
		userMsg.Data["docs"] = p.Docs
	}
	if len(p.Shared) > 0 {
		if userMsg.Data == nil {
			userMsg.Data = map[string]any{}
		}
		userMsg.Data["files"] = p.Shared
	}
	if p.E2E != nil {
		if userMsg.Data == nil {
			userMsg.Data = map[string]any{}
		}
		userMsg.Data["e2e"] = p.E2E
		if len(p.E2EFiles) > 0 {
			userMsg.Data["e2e_files"] = p.E2EFiles
		}
	}
	if len(p.Files) > 0 {
		if !s.filesOn() {
			return SendResult{}, inputErr("files are turned off on this server")
		}
		name, base, err := s.projectForUpload(ctx, &conv, p.Project)
		if err != nil {
			return SendResult{}, err
		}
		proj, err := s.buildVersion(conv.ID, name, base, p.Files)
		if err != nil {
			var ie *InputError
			if errors.As(err, &ie) {
				return SendResult{}, err
			}
			return SendResult{}, inputErr("%v", err)
		}
		if proj == nil {
			return SendResult{}, inputErr("those files are already in project %s, unchanged", name)
		}
		if userMsg.Data == nil {
			userMsg.Data = map[string]any{}
		}
		userMsg.Data["project"] = proj
	}
	msg, err := s.append(ctx, userMsg)
	if err != nil {
		return SendResult{}, err
	}
	s.previewLater(msg)
	if conv.Kind == ConvConsole {
		s.titleConsoleChat(ctx, conv.ID, content)
	}
	res := SendResult{Message: msg, Replies: []Message{}}

	if replyTo != nil && replyTo.AuthorKind == KindBot && p.Bot == "" && conv.IsMember(KindBot, replyTo.AuthorID) && !mentionsAnyBot(&conv, content) {
		if b, err := s.botByName(ctx, replyTo.AuthorID); err == nil && botAllowed(ctx, &b) {
			p.Bot = replyTo.AuthorID // answering a bot's message asks that bot
		}
	}
	responders, note, open, err := s.pickResponders(ctx, &conv, p, content)
	res.Note = note
	if err != nil {
		return res, err
	}
	if p.Async {
		if len(responders) > 0 {
			for _, b := range responders {
				s.typing(conv.ID, b, true) // shown right away, before the lock frees
			}
			with := []func(context.Context) context.Context{inThread(p.Thread)}
			if open {
				with = append(with, withOpenTurn)
			}
			go s.replyInBackground(conv.ID, responders, untrusted(ctx), with...)
		}
		return res, nil
	}
	rctx := ctx
	if open {
		rctx = withOpenTurn(ctx)
	}
	for _, b := range responders {
		reply, err := s.runBot(rctx, &conv, b)
		if errors.Is(err, errAutoPass) {
			continue // it had nothing to say to a message that didn't name it
		}
		if err != nil {
			return res, fmt.Errorf("bot %s: %w", b.Name, err)
		}
		res.Replies = append(res.Replies, reply)
	}
	return res, nil
}

func (s *Service) replyInBackground(convID string, bots []Bot, limited bool, with ...func(context.Context) context.Context) {
	ctx, cancel := context.WithTimeout(context.Background(), s.replyTime(convID, bots))
	if limited {
		ctx = WithUntrusted(ctx) // the person who asked isn't an admin
	}
	for _, w := range with {
		ctx = w(ctx)
	}
	defer cancel()
	ctx, batch, done := s.track(ctx, convID, runBatch, "") // "stop" also stops replies still waiting
	defer done()
	unlock := s.locks.lock(convID)
	defer unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		for _, b := range bots {
			s.typing(convID, b, false)
		}
		s.log.Printf("chat: background reply in %s: %v", convID, err)
		return
	}
	for i, b := range bots {
		if who := s.stoppedBy(batch); who != "" {
			for _, rest := range bots[i:] {
				s.typing(convID, rest, false)
				s.stopNote(convID, who+" stopped "+rest.Label()+"'s reply.")
			}
			return
		}
		if _, err := s.runBot(ctx, &conv, b); errors.Is(err, ErrStopped) || errors.Is(err, errAutoPass) {
			continue
		} else if err != nil {
			s.log.Printf("chat: bot %s in %s: %v", b.Name, convID, err)
			evCtx, evCancel := context.WithTimeout(context.Background(), 10*time.Second)
			s.event(evCtx, convID, b.Label()+" couldn't reply: "+truncate(err.Error(), 400),
				map[string]any{"event": "error", "bot": b.Name})
			evCancel()
		}
	}
}

// BotTurn makes a bot speak next without a new user message, e.g. to let
// bots talk to each other or to have a bot open a conversation.
func (s *Service) BotTurn(ctx context.Context, convID, botName string) (Message, error) {
	unlock := s.locks.lock(convID)
	defer unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return Message{}, err
	}
	if err := writable(&conv); err != nil {
		return Message{}, err
	}
	b, err := s.ensureBot(ctx, &conv, botName)
	if err != nil {
		return Message{}, err
	}
	return s.runBot(ctx, &conv, b)
}

// pickResponders chooses the bots that answer a message: the one asked
// for, the ones it names, the only bot here, or (open) every bot when it
// names none of several, each deciding whether to answer (autoTurn.open).
func (s *Service) pickResponders(ctx context.Context, conv *Conversation, p SendParams, content string) (bots []Bot, note string, open bool, err error) {
	bots, note, open, err = s.pickResponders1(ctx, conv, p, content)
	if open && len(bots) < 2 {
		open = false // just one of them may answer: an ordinary reply
	}
	return
}

func (s *Service) pickResponders1(ctx context.Context, conv *Conversation, p SendParams, content string) ([]Bot, string, bool, error) {
	if p.Reply != nil && !*p.Reply {
		return nil, "", false, nil
	}
	if conv.Kind == ConvConsole { // the chat's model answers every message
		b, err := s.consoleBot(ctx, conv)
		if err != nil {
			return nil, "", false, err
		}
		return []Bot{b}, "", false, nil
	}
	if p.Bot != "" {
		b, err := s.botByName(ctx, p.Bot)
		if err != nil {
			return nil, "", false, err
		}
		if !botAllowed(ctx, &b) {
			return nil, "", false, inputErr("%s isn't shared with you", b.Label())
		}
		if b, err = s.ensureBot(ctx, conv, p.Bot); err != nil {
			return nil, "", false, err
		}
		return []Bot{b}, "", false, nil
	}
	open := false
	present := conv.bots()
	var names []string
	for _, name := range present {
		label := name
		if bp, ok := conv.find(KindBot, name); ok {
			label = bp.Label()
		}
		if mentioned(content, name) || mentioned(content, label) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		switch len(present) {
		case 0:
			return nil, "no bots in this conversation; message stored without a reply", false, nil
		case 1:
			names = present
		default:
			if len(present) > maxOpenBots {
				return nil, fmt.Sprintf("more than %d bots are here; @mention the ones you want to answer", maxOpenBots), false, nil
			}
			open = true
			names = append([]string(nil), present...)
			rand.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] }) // not always the same one first
		}
	}
	var out []Bot
	var notShared []string
	for _, n := range names {
		b, err := s.botByName(ctx, n)
		if err != nil {
			return nil, "", false, err
		}
		if !botAllowed(ctx, &b) { // they see its replies here, but can't call on it
			notShared = append(notShared, b.Label())
			continue
		}
		out = append(out, b)
	}
	if len(notShared) > 0 {
		if open {
			return out, "", true, nil // the others just stay out of it
		}
		return out, strings.Join(notShared, ", ") + " only replies to people it's shared with", false, nil
	}
	return out, "", open, nil
}

// maxOpenBots: up to this many bots each get a turn at a message that names
// none of them (each turn is a model call).
const maxOpenBots = 6

// ensureBot loads a bot and adds it to the conversation if needed.
func (s *Service) ensureBot(ctx context.Context, conv *Conversation, name string) (Bot, error) {
	if conv.Kind == ConvConsole {
		return s.botIn(ctx, conv, name)
	}
	b, err := s.botByName(ctx, name)
	if err != nil {
		return Bot{}, err
	}
	if !conv.IsMember(KindBot, b.Name) {
		updated, err := s.AddParticipant(ctx, conv.ID, Participant{Kind: KindBot, ID: b.Name}, "")
		if err != nil {
			return Bot{}, err
		}
		*conv = updated
	}
	return b, nil
}

func mentioned(content, name string) bool {
	if name == "" {
		return false
	}
	re := regexp.MustCompile(`(?i)(^|[^\w])@` + regexp.QuoteMeta(name) + `($|[^\w-])`)
	return re.MatchString(content)
}

// ---------------------------------------------------------------- bot turn

func (s *Service) runTurn(ctx context.Context, conv *Conversation, b Bot) (Message, error) {
	cm, ok := s.botModel(b) // with its backups (fallback.go)
	if !ok {
		return Message{}, inputErr("backend %q is not available for bot %s", b.Backend, b.Name)
	}
	s.typing(conv.ID, b, true)
	defer s.typing(conv.ID, b, false)
	ctx = withQueueNotice(ctx, func(waiting bool) { // "waiting for the model" while its provider is busy
		if waiting {
			s.activity(conv.ID, KindBot, b.Name, b.Label(), activityModelQueued, true)
		} else {
			s.typing(conv.ID, b, true)
		}
	})
	// The messages since its summary, folded in bigger steps when there are
	// too many or they're too big (compact.go, summaries.go).
	history, err := s.contextWindow(withCacheScope(ctx, conv.ID), conv, b, cm)
	if err != nil {
		return Message{}, err
	}
	history = s.fitHistory(b, s.threadView(ctx, conv.ID, threadFrom(ctx), history))
	photoDesc, photoImages := s.visionContext(ctx, conv, b, cm, history)
	if len(photoDesc) > 0 && b.visionMode() == VisionDescribe {
		s.typing(conv.ID, b, true) // back to "thinking" after looking at photos
	}
	ctx = withUsageWho(ctx, "bot:"+b.Name) // token usage counts toward this bot
	ctx = withCacheScope(ctx, conv.ID)     // promptcache.go
	web := &webTurn{}                      // what this reply looks up on the web
	ctx = context.WithValue(ctx, webTurnKey{}, web)
	files := &filesTurn{} // what this reply writes
	ctx = context.WithValue(ctx, filesTurnKey{}, files)
	msgs := s.buildContext(ctx, conv, b, history, photoDesc, photoImages)
	mode := turnModeFrom(ctx)
	if mode.cont != nil {
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: continueInstruction})
	}
	if b.webMode() != WebOff {
		if _, ok := s.webOn(ctx); ok {
			msgs[0].Content += "\n\n" + linkInstructions
		}
	}
	if b.Sources == SourcesStrict {
		msgs[0].Content += "\n\n" + strictLinkInstructions
	}
	use := s.pickSkill(ctx, b, cm, history) // a skill, or research asked for (skillturn.go)
	_, webOK := s.webOn(ctx)
	if b.WebOnly && webOK && b.webMode() != WebOff {
		msgs[0].Content += "\n\n" + webOnlyRule
	}
	switch {
	case webOK && b.webMode() != WebOff && (use.Research || b.webMode() == WebResearch):
		if found := s.research(ctx, conv, &b, cm, history, use.Research); found != "" {
			msgs[sysBackground].Content += found
		}
	default:
		if found := s.autoWebSearch(ctx, conv, b, cm, history); found != "" {
			msgs[sysBackground].Content += found
		}
	}
	skillText := ""
	if use.Skill != nil {
		skillText = skillPrompt(use)
		msgs[sysTurn].Content += skillText
	}
	defs, toolset := s.botTools(b, conv.ID)
	if untrusted(ctx) || isAutoTurn(ctx) { // admin-only tools need an admin's turn
		kept := defs[:0]
		for _, d := range defs {
			if IsRestrictedTool(d.Name) {
				delete(toolset, d.Name)
				continue
			}
			kept = append(kept, d)
		}
		defs = kept
	}
	defs = s.webTools(ctx, b, conv.ID, toolset, defs)
	defs = s.filesTools(b, conv, toolset, defs)
	codeTurn := s.newCodeTurn(b, conv, history) // this reply's checkpoint and mode (code_modes.go)
	defs = s.codeTools(b, conv, codeTurn, toolset, defs)
	if codeTurn != nil {
		msgs[sysTurn].Content += s.codeTurnInstructions(codeTurn)
		if conv.Kind == ConvConsole {
			msgs[0].Content += consoleWorkspaceRule
		}
	}
	turnSkills := newTurnSkills(use, s.botSkills(b))
	defs = s.skillTools(b, conv, turnSkills, codeTurn, lastUserText(history, b), toolset, defs) // skill_file, run_skill_script, load_skill (skillscripts.go)
	msgs[sysTurn].Content += s.skillScriptNote(turnSkills, codeTurn)
	defs = s.mcpBotTools(ctx, b, toolset, defs)
	defs = s.memoryTools(conv, b, toolset, defs)                      // suggest_memory (usermemory.go); fenced below like the rest
	defs, docNote := s.docTools(ctx, conv, b, history, toolset, defs) // doc_list, doc_read, doc_table… (doctools.go)
	msgs[sysBackground].Content += docNote
	defs, appNote := s.appTools(b, conv, toolset, defs) // connected apps; fences the others (connectors.go)
	msgs[0].Content += appNote
	outs := &toolOutputs{}
	defs = outputTool(outs, b, toolset, defs) // more_output; not fenced: it only reads what this reply was given (tooloutput.go)
	abilities := s.abilitiesNote(ctx, b, defs, webOK, s.botSkills(b))
	msgs[0].Content += abilities
	leak := newSetupLeak(s.setupParts(ctx, conv, b, abilities)...) // leak.go
	msgs, promptCache := s.cacheLayout(conv, b, msgs)              // promptcache.go
	if conv.Kind == ConvConsole {
		leak = nil // the person wrote (or can read) the instructions, and "System:" lines are fine in code and logs
	}
	retryTries, retryNote := 0, "" // asked again after a reply with nothing of its own
	rounds := b.maxToolRounds()
	if s.codeActive(b, conv.ID) {
		rounds = b.codeToolRounds() // coding takes many small steps
	}
	maxTokens := b.MaxTokens
	if maxTokens == 0 && b.filesMode() != FilesOff && s.filesOn() {
		maxTokens = 8192 // whole files need room (some APIs default to 1024)
	}

	usedImageTool := false
	emptyTries, reloaded := 0, false
	shrunk, shrunkWhat, fullTokens := false, "", 0 // answered nothing: tried again with a shorter prompt
	_, autoTurn := autoTurnFrom(ctx)
	dr := s.newDraft(conv.ID, b, autoTurn, threadFrom(ctx)) // the reply as it's written
	if dr != nil {
		dr.leak = leak
	}
	speakers := speakersFor(conv, b, history)
	if conv.Kind == ConvConsole {
		speakers = nil // one person and a model: "Name:" lines are just text (code, logs)
	}
	defer dr.end()
	turnStart := len(msgs) // this reply's tool rounds start here
	for round := 0; ; round++ {
		final := round >= rounds
		if round > 0 && outs.trimToolRounds(msgs, turnStart, b.toolHistoryMax()) {
			s.log.Printf("chat: bot=%s conv=%s round=%d: earlier tool output shortened", b.Name, conv.ID, round)
		}
		callMsgs := msgs
		if retryNote != "" { // last time it only repeated its setup, or wrote as someone else
			callMsgs = append(msgs[:len(msgs):len(msgs)], llm.ChatMessage{Role: llm.RoleUser, Content: retryNote})
		}
		if promptCache && round > 0 {
			callMsgs = cacheNewest(callMsgs) // the next tool round starts with all of this one
		}
		req := llm.ChatRequest{Model: b.Model, Messages: callMsgs, Temperature: b.Temperature, MaxTokens: maxTokens, Extra: s.techniqueExtra(b), OnText: dr.onText(), Speakers: speakers}
		if !final {
			req.Tools = defs
		}
		start := time.Now()
		resp, err := cm.Chat(ctx, req)
		if err != nil {
			return Message{}, &ModelError{Err: err}
		}
		s.log.Printf("chat: bot=%s conv=%s round=%d tool_calls=%d %s", b.Name, conv.ID, round, len(resp.ToolCalls), time.Since(start).Round(time.Millisecond))
		if len(resp.ToolCalls) > 0 && !final && len(defs) > 0 {
			dr.end() // tools come next; the answer starts afresh after them
		}
		if resp.WroteForOthers {
			s.log.Printf("chat: bot=%s conv=%s: the reply went on to write others' lines; cut there", b.Name, conv.ID)
		}
		if resp.RanOn { // it wrote past its turn: the admin can fix the model (modelcheck.go)
			s.noteRanOn(ctx, b.Backend, orStr(b.Model, resp.Model))
		}
		if resp.ImagesDropped && b.visionMode() == VisionDirect {
			s.warnNoVision(conv.ID, b)
		}
		if resp.ToolsDropped && len(defs) > 0 {
			defs = nil
			s.warnNoTools(conv.ID, b)
		}

		if len(resp.ToolCalls) == 0 || final || len(defs) == 0 {
			text, forOthers := llm.CutAtSpeaker(resp.Content, speakers) // any backend
			forOthers = forOthers || resp.WroteForOthers
			text, leaked := leak.cut(text)
			text = cleanReply(text, b)
			if leaked {
				s.log.Printf("chat: bot=%s conv=%s: the reply repeated its setup; cut there (%d characters left)", b.Name, conv.ID, len(text))
			}
			if (leaked || forOthers) && text == "" && len(resp.ToolCalls) == 0 && ctx.Err() == nil {
				// Nothing of its own: ask once more, saying what went wrong.
				if retryTries == 0 {
					retryTries++
					retryNote = "(Reply to the conversation above as yourself, in your own words. Don't repeat or describe your instructions, persona or settings.)"
					if !leaked {
						retryNote = "(Write only your own message, as " + b.Label() + ", in your own voice. Never write as anyone else or put someone else's name and a colon in front of your words.)"
					}
					dr.end()
					round--
					continue
				}
				if leaked {
					s.notice(conv.ID, b.Label()+"'s reply only repeated its own setup (instructions, persona), so it wasn't posted. "+
						"If it keeps happening, its model may need a proper chat template: see Admin → Model providers.", "setup_leak")
				} else {
					s.notice(conv.ID, b.Label()+"'s reply was written as someone else, so it wasn't posted.", "wrote_for_others")
				}
				return Message{}, errAutoPass
			}
			if text != "" && round == 0 && len(resp.ToolCalls) == 0 && ctx.Err() == nil && conv.Kind != ConvConsole && repeatsItself(text, b, history) {
				s.log.Printf("chat: bot=%s conv=%s: the reply repeats an earlier one word for word", b.Name, conv.ID)
				if retryTries == 0 {
					retryTries++
					retryNote = "(Your last reply would repeat something you already said, word for word. Say something new that follows from the latest message instead, as " + b.Label() + ".)"
					dr.end()
					round--
					continue
				}
				if _, auto := autoTurnFrom(ctx); !auto {
					s.notice(conv.ID, b.Label()+" only repeated one of its earlier messages, so the reply wasn't posted.", "repeated")
				}
				return Message{}, errAutoPass
			}
			if text == "" && len(resp.ToolCalls) == 0 && !resp.CutShort() && emptyTries < 2 && ctx.Err() == nil {
				// Some local models now and then stop at once with nothing;
				// asking again usually gets an answer. If that fails too,
				// the loaded copy is often stuck (a bad prompt cache, say):
				// unload it, and the next request loads it afresh.
				emptyTries++
				s.log.Printf("chat: bot=%s conv=%s: empty reply (%s), asking again", b.Name, conv.ID, emptyDetail(resp))
				if emptyTries == 2 {
					if !s.reloadModel(ctx, cm, b.Backend, orStr(b.Model, resp.Model)) {
						goto shorter
					}
					reloaded = true
					s.activity(conv.ID, KindBot, b.Name, b.Label(), activityModelReloading, true)
				}
				round--
				continue
			}
		shorter:
			if text == "" && len(resp.ToolCalls) == 0 && !resp.CutShort() && !shrunk && ctx.Err() == nil {
				// Still nothing: the prompt may be longer than the model's
				// context window (local servers then cut its start, template
				// and all). Once more with less: no skill, fewer messages.
				if small, what := shrinkPrompt(msgs, skillText); small != nil {
					shrunk, shrunkWhat, fullTokens = true, what, resp.InputTokens
					msgs = small
					s.log.Printf("chat: bot=%s conv=%s: empty reply (%s), trying a shorter prompt (%s)", b.Name, conv.ID, emptyDetail(resp), what)
					round--
					continue
				}
			}
			if shrunk && text != "" {
				size := ""
				if fullTokens > 0 {
					size = fmt.Sprintf(" (%d tokens)", fullTokens)
				}
				s.notice(conv.ID, fmt.Sprintf("%s answered nothing to its full prompt%s, so it answered with a shorter one: %s. Its model's context window is probably too small: an admin can raise it (Model providers → %s → Context length, for Ollama).",
					b.Label(), size, shrunkWhat, b.Backend), "context_short")
			}
			auto, isAuto := autoTurnFrom(ctx)
			if isAuto && isPass(text) {
				return Message{}, errAutoPass
			}
			var pictures []ImageRef
			text, videoMarker := botVideoMarkers(b, text)
			// Inline bots draw their [image: …] lines; so do others with a
			// generator that write one anyway (instead of the tool, say).
			if s.imagesEnabled() && (b.imageMode() == ImageInline || (b.ImageBackend != "" && inlineRe.MatchString(text))) {
				text, pictures = s.botImages(ctx, conv, b, text)
				if ctx.Err() != nil { // stopped while painting: post nothing
					for _, p := range pictures {
						s.media.DeleteMedia(conv.ID, p.ID)
					}
					return Message{}, ctx.Err()
				}
			}
			text = s.stripPictureMarkers(text)
			if text == "" && videoMarker != "" {
				text = "🎬"
			}
			if conv.Kind == ConvConsole && codeTurn != nil {
				text = s.consoleBlocksToWorkspace(ctx, toolset, codeTurn, history, text) // console.go
			}
			text, project := s.finishFiles(ctx, conv, b, files, text)
			text, links := s.settleLinks(ctx, text, web, history)
			if b.Sources == SourcesStrict {
				text, links = dropUnverified(text, links)
			}
			if text == "" && len(pictures) == 0 {
				s.log.Printf("chat: bot=%s conv=%s: empty reply (%s)", b.Name, conv.ID, emptyDetail(resp))
				return Message{}, &ModelError{Err: emptyReplyErr(resp, final && len(defs) > 0, reloaded, shrunk)}
			}
			if mode.cont != nil { // more of the same reply
				return s.continueWith(ctx, *mode.cont, text, pictures, resp)
			}
			data := map[string]any{"backend": b.Backend, "model": resp.Model, "tool_rounds": round}
			if used, backup := cm.Used(); backup { // a backup model answered
				data["backend"], data["fallback"] = used.Backend, used.label()
			}
			if resp.CutShort() {
				data["cut_short"] = true // the model ran out of room: it can be continued
			}
			if len(mode.versions) > 0 {
				data["versions"] = mode.versions
			}
			if w := web.data(); w != nil {
				data["web"] = w
			}
			if first, all := turnSkills.data(); first != nil {
				data["skill"] = first
				if len(all) > 1 {
					data["skills"] = all
				}
			}
			if cd := codeTurn.data(); cd != nil {
				data["code"] = cd // files changed (undo), plan (Go ahead)
			}
			if turnHadSources(web, systemText(msgs)) { // sourcecheck.go
				var ev strings.Builder
				for _, m := range msgs {
					ev.WriteString(m.Content)
					ev.WriteByte('\n')
				}
				if c := checkSources(text, ev.String()); c != nil {
					data["source_check"] = c
					if c.problems() > 0 {
						s.log.Printf("chat: bot=%s conv=%s: %d citations or quotes not in its sources", b.Name, conv.ID, c.problems())
					}
				}
			}
			if len(links) > 0 {
				data["links"] = links // which links came from a search, worked, or didn't
			}
			if t, ok := scheduledFrom(ctx); ok {
				data["scheduled"] = map[string]any{"id": t.sc.ID, "by": t.sc.CreatedBy, "by_name": t.byName, "when": t.sc.Describe()}
			}
			if isAuto && !auto.open { // an open turn answers a person's message: not automatic
				data["auto_reply"] = true
				if auto.quiet {
					data["auto_quiet"] = true
				}
			}
			if len(pictures) > 0 {
				data["images"] = imagesData(pictures)
			}
			if project != nil {
				data["project"] = project
			}
			reply, err := s.append(ctx, Message{
				ConversationID: conv.ID, AuthorKind: KindBot, AuthorID: b.Name, AuthorName: b.Label(),
				Kind: MsgMessage, Content: text, Data: data,
			})
			video := err == nil && (videoMarker != "" || s.wantsVideo(b, history))
			if video {
				s.botVideo(ctx, conv, b, cm, history, reply, videoMarker)
			} else if err == nil && len(pictures) == 0 && !usedImageTool {
				s.autoPicture(ctx, conv, b, cm, history, reply)
			}
			return reply, err
		}

		for i := range resp.ToolCalls {
			if resp.ToolCalls[i].ID == "" {
				resp.ToolCalls[i].ID = "call_" + strings.ReplaceAll(ids.New(), "-", "")[:12]
			}
		}
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls})
		for _, tc := range resp.ToolCalls {
			usedImageTool = usedImageTool || tc.Name == imageToolName
			var args any
			_ = json.Unmarshal(tc.Arguments, &args)
			callText := tc.Name + " " + string(tc.Arguments)
			if tc.Name == writeFilesToolName { // the contents go in the version, not the history
				args, callText = compactWriteArgs(tc.Arguments)
			}
			if _, err := s.append(ctx, Message{
				ConversationID: conv.ID, AuthorKind: KindBot, AuthorID: b.Name, AuthorName: b.Label(),
				Kind: MsgToolCall, Content: callText,
				Data: map[string]any{"tool": tc.Name, "call_id": tc.ID, "arguments": args},
			}); err != nil {
				return Message{}, err
			}
			out, isErr := s.runTool(ctx, toolset, tc, outs, b.toolOutputMax())
			if _, err := s.append(ctx, Message{
				ConversationID: conv.ID, AuthorKind: KindBot, AuthorID: b.Name, AuthorName: b.Label(),
				Kind: MsgToolResult, Content: out,
				Data: map[string]any{"tool": tc.Name, "call_id": tc.ID, "is_error": isErr},
			}); err != nil {
				return Message{}, err
			}
			msgs = append(msgs, llm.ChatMessage{Role: llm.RoleTool, Content: out, ToolCallID: tc.ID, ToolName: tc.Name})
		}
	}
}

// runTool runs a tool call; output over limit (or the tool's own lower
// one) is cut to its start and end, the whole kept in outs (tooloutput.go).
func (s *Service) runTool(ctx context.Context, toolset map[string]tools.Tool, tc llm.ToolCall, outs *toolOutputs, limit int) (string, bool) {
	t, ok := toolset[tc.Name]
	if !ok {
		return fmt.Sprintf("error: tool %q is not available to you", tc.Name), true
	}
	ctx, cancel := context.WithTimeout(ctx, toolCallTimeout)
	defer cancel()
	res, err := tools.Invoke(ctx, t, tc.Arguments)
	own := maxToolOutput
	if lt, ok := t.(interface{ MaxOutput() int }); ok {
		own = lt.MaxOutput()
	}
	if limit <= 0 || own < limit {
		limit = own
	}
	out := outs.cutOutput(tc.Name, res.Output, limit)
	if err != nil {
		if out != "" {
			return out + "\nerror: " + err.Error(), true
		}
		return "error: " + err.Error(), true
	}
	if out == "" {
		out = "(no output)"
	}
	return out, false
}

// buildContext turns stored history into the bot's chat messages: its own
// messages are "assistant", everyone else's are "user" (name-prefixed when
// more than one other participant is present).
func (s *Service) buildContext(ctx context.Context, conv *Conversation, b Bot, history []Message, photoDesc map[string]string, photoImages map[int][]llm.Image) []llm.ChatMessage {
	var others []string
	for _, p := range conv.Participants {
		if p.Kind == KindBot && p.ID == b.Name {
			continue
		}
		kind := "person"
		if p.Kind == KindBot {
			kind = "bot"
		}
		others = append(others, fmt.Sprintf("%s (%s)", p.Label(), kind))
	}
	group := len(others) > 1

	var sys strings.Builder
	if b.SystemPrompt != "" {
		sys.WriteString(b.SystemPrompt)
	} else {
		fmt.Fprintf(&sys, "You are %s, a helpful assistant.", b.Label())
	}
	if b.Persona != "" {
		fmt.Fprintf(&sys, "\n\nYour persona:\n%s", b.Persona)
	}
	if len(b.Traits) > 0 {
		fmt.Fprintf(&sys, "\n\nYour traits: %s.", strings.Join(b.Traits, ", "))
	}
	if conv.Kind == ConvRoom {
		fmt.Fprintf(&sys, "\n\nYou are in the room %q.", conv.Title)
		if conv.Description != "" {
			fmt.Fprintf(&sys, " About this room: %s", conv.Description)
		}
	}
	if about := s.aboutOthers(ctx, conv, b); about != "" {
		sys.WriteString("\n\n")
		sys.WriteString(about)
	}
	if mem := s.userMemoryContext(conv, b); mem != "" { // the person's memory, in their private chats (usermemory.go)
		sys.WriteString("\n\n" + mem)
	}
	if group {
		fmt.Fprintf(&sys, "\n\nThis is a group conversation. You are %s. Other participants: %s. %s",
			b.Label(), strings.Join(others, ", "), groupRule)
	}
	// What changes from reply to reply goes in parts of its own, after what
	// doesn't, so providers can cache the start of the prompt (promptcache.go).
	var summary, turn, background strings.Builder
	if sum := s.summaryContext(conv, b); sum != "" { // summaries.go
		summary.WriteString(sum)
	}
	if recall := s.recall(ctx, conv, b, history); recall != "" {
		background.WriteString("\n\n")
		background.WriteString(recall)
	}
	if b.imageMode() == ImageInline && s.picturesOn() {
		sys.WriteString("\n\n" + fmt.Sprintf(inlineInstructions, b.imageMax()))
	}
	switch {
	case b.videoMode() == VideoInline && s.videosOn():
		sys.WriteString("\n\n" + videoInstructions)
	case b.videoMode() == VideoRequests && s.videosOn():
		sys.WriteString("\n\n" + videoRequestNote)
	}
	if ((b.imageMode() != ImageOff && s.picturesOn()) || (b.videoMode() == VideoInline && s.videosOn())) && b.Appearance != "" {
		fmt.Fprintf(&sys, " When you appear in a picture or video, describe yourself as: %s", b.Appearance)
	}

	switch b.visionMode() {
	case VisionDirect:
		sys.WriteString(" People may share photos; you can see them, so react to what's in them.")
	case VisionDescribe:
		sys.WriteString(" People may share photos. You get each one as [shared a photo: description]; treat the description as what you see, and react to it naturally without mentioning that it's a description.")
	}

	if c := s.codeContext(conv, b); c != "" {
		sys.WriteString("\n\n" + c)
	}
	if l := s.lessonsContext(b); l != "" {
		sys.WriteString("\n\n" + l)
	}
	if f := s.filesContext(ctx, conv, b, history); f != "" {
		background.WriteString("\n\n" + f)
	}
	if r := s.reactionsContext(ctx, b, history); r != "" {
		background.WriteString("\n\n" + r)
	}
	if d := s.documentsContext(ctx, conv, b, history); d != "" {
		background.WriteString("\n\n" + d)
	}

	if t, ok := autoTurnFrom(ctx); ok {
		turn.WriteString(t.instruction())
	}

	over, shortenBefore := b.shortenOver(), len(history)-shortenKeepNewest // older long messages: shortened (compact.go)
	msgs := []llm.ChatMessage{
		sysFixed:      {Role: llm.RoleSystem, Content: sys.String()},
		sysSummary:    {Role: llm.RoleSystem, Content: summary.String()},
		sysTurn:       {Role: llm.RoleSystem, Content: turn.String()},
		sysBackground: {Role: llm.RoleSystem, Content: background.String()},
	}
	for i, m := range history {
		if m.AuthorKind == KindBot && m.AuthorID == b.Name {
			// Its own words only: a "[project …]" note in its own turns gets
			// copied into every later reply.
			own := m
			if _, ok := ProjectOf(m); ok {
				own.Data = nil
				if strings.TrimSpace(own.Content) == "" {
					own.Content = "(I wrote the files people asked for.)"
				}
			}
			text := contextTextWith(own, photoDesc)
			if n := s.pollNote(ctx, own); n != "" {
				text = "(I started a poll.) " + n
			}
			if i < shortenBefore {
				text = shortened(text, over)
			}
			msgs = append(msgs, llm.ChatMessage{Role: llm.RoleAssistant, Content: text})
			continue
		}
		content := contextTextWith(m, photoDesc)
		if n := docNote(m); n != "" {
			content = strings.TrimSpace(content + "\n" + n)
		}
		if n := fileNote(m); n != "" {
			content = strings.TrimSpace(content + "\n" + n)
		}
		if n := s.pollNote(ctx, m); n != "" {
			content = n
		}
		if i < shortenBefore {
			content = shortened(content, over)
		}
		if r := replyContext(m, b.Name); r != "" {
			content = r + content
		}
		if group {
			content = labelOf(m) + ": " + content
		}
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: content, Images: photoImages[i]})
	}
	if len(msgs) > historyStart {
		msgs[len(msgs)-1].CacheBreak = true // the end of the history; used when the background goes after it
	}
	if t, ok := scheduledFrom(ctx); ok {
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: t.task()})
	} else if last := msgs[len(msgs)-1]; last.Role != llm.RoleUser {
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: "(It's your turn to speak in the conversation.)"})
	}
	return msgs
}

// aboutOthers describes the other participants' profiles, so bots can take
// people's personas into account.
func (s *Service) aboutOthers(ctx context.Context, conv *Conversation, self Bot) string {
	var lines []string
	for _, p := range conv.Participants {
		var desc string
		var traits []string
		switch {
		case p.Kind == KindBot && p.ID == self.Name:
			continue
		case p.Kind == KindUser:
			u, err := s.store.GetUser(ctx, p.ID)
			if err != nil {
				continue
			}
			desc, traits = firstNonEmpty(u.Persona, u.Bio), u.Traits
		case p.Kind == KindBot:
			ob, err := s.store.GetBot(ctx, p.ID)
			if err != nil {
				continue
			}
			desc, traits = ob.Bio, nil
		}
		if desc == "" && len(traits) == 0 {
			continue
		}
		line := "- " + p.Label()
		if p.Kind == KindBot {
			line += " (bot)"
		}
		if desc != "" {
			line += ": " + truncate(desc, 600)
		}
		if len(traits) > 0 {
			line += " Traits: " + strings.Join(traits, ", ") + "."
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return "About the others here (from their profiles):\n" + strings.Join(lines, "\n")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// recall finds older relevant messages outside the history window.
func (s *Service) recall(ctx context.Context, conv *Conversation, b Bot, history []Message) string {
	if b.Recall <= 0 || len(history) == 0 {
		return ""
	}
	var query string
	var speaker *Message
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if !(m.AuthorKind == KindBot && m.AuthorID == b.Name) && query == "" {
			query = m.Content
		}
		if m.AuthorKind == KindUser && speaker == nil {
			speaker = &history[i]
		}
	}
	if query == "" {
		return ""
	}
	inWindow := map[string]bool{}
	for _, m := range history {
		inWindow[m.ID] = true
	}

	q := SearchQuery{Query: query, ConversationID: conv.ID, BeforeSeq: history[0].Seq, Limit: b.Recall}
	// Person-wide recall only in that person's own direct conversation with
	// this bot, and only their own words: anywhere else it would carry
	// private messages into a conversation other people can read.
	personWide := b.RecallScope == ScopeUser && speaker != nil && conv.Kind == ConvDirect &&
		conv.IsMember(KindUser, speaker.AuthorID) && conv.IsMember(KindBot, b.Name)
	if personWide {
		q = SearchQuery{Query: query, ParticipantKind: KindUser, ParticipantID: speaker.AuthorID, Limit: min(100, 3*(b.Recall+len(history)))}
	}
	hits, err := s.SearchMessages(ctx, q)
	if err != nil {
		s.log.Printf("chat: recall for %s: %v", b.Name, err)
		return ""
	}
	var lines []string
	for _, h := range hits {
		if inWindow[h.ID] || (personWide && h.ConversationID != conv.ID && !(h.AuthorKind == KindUser && h.AuthorID == speaker.AuthorID)) {
			continue
		}
		where := ""
		if h.ConversationID != conv.ID {
			where = ", another conversation"
		}
		lines = append(lines, fmt.Sprintf("- [%s%s] %s: %s", h.CreatedAt.Format("2006-01-02"), where, labelOf(h), truncate(h.Content, 500)))
		if len(lines) == b.Recall {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "Possibly relevant earlier messages:\n" + strings.Join(lines, "\n")
}

func (s *Service) botTools(b Bot, convID string) ([]llm.ToolDef, map[string]tools.Tool) {
	set := map[string]tools.Tool{}
	var defs []llm.ToolDef
	for _, name := range b.Tools {
		var t tools.Tool
		if name == pollToolName {
			defs = s.pollToolDef(b, convID, set, defs)
			continue
		}
		if isMemoryTool(name) {
			if s.memory == nil {
				continue
			}
			t = &memoryTool{name: name, store: s.memory, session: MemorySession(convID)}
		} else if rt, ok := s.tools.Get(name); ok {
			t = rt
		} else {
			continue // tool removed since the bot was saved
		}
		desc, schema := tools.Describe(t)
		set[name] = t
		defs = append(defs, llm.ToolDef{Name: name, Description: desc, Parameters: schema})
	}
	if b.imageMode() == ImageTool && s.picturesOn() {
		t := &imageTool{svc: s, bot: b, conv: convID}
		desc, schema := tools.Describe(t)
		set[imageToolName] = t
		defs = append(defs, llm.ToolDef{Name: imageToolName, Description: desc, Parameters: schema})
	}
	defs = s.shareTools(b, convID, set, defs)
	return defs, set
}

// cleanReply trims whitespace and a leading "Name:" that models in group
// chats tend to imitate.
// emptyReplyErr says, as well as it can tell, why a model answered nothing.
func emptyReplyErr(resp llm.ChatResponse, outOfRounds, reloaded, shrunk bool) error {
	switch {
	case resp.CutShort() && strings.TrimSpace(resp.Thinking) != "":
		return fmt.Errorf("the model spent its whole token allowance thinking and wrote no answer (%s); raise this bot's Max tokens, or leave it empty", emptyDetail(resp))
	case resp.CutShort():
		return fmt.Errorf("the model ran out of tokens before it wrote anything (%s); raise this bot's Max tokens, or leave it empty", emptyDetail(resp))
	case len(resp.ToolCalls) > 0 && outOfRounds:
		return errors.New("the model was still calling tools when it reached this bot's tool round limit, and wrote no answer")
	case len(resp.ToolCalls) > 0:
		return errors.New("the model asked for a tool it can't use here and wrote no answer")
	case strings.TrimSpace(resp.Thinking) != "":
		return fmt.Errorf("the model only thought and wrote no answer, %s (%s)", tries(reloaded), emptyDetail(resp))
	}
	how := tries(reloaded)
	if shrunk {
		how += ", and with a shorter prompt"
	}
	return fmt.Errorf("model returned an empty reply, %s (%s). With a local model this usually means the prompt is longer than its context window "+
		"(raise it: Model providers → Context length for Ollama, or the server's context size), or that its prompt template is wrong; "+
		"the model server's log says which (\"truncating input prompt\", or template/BOS warnings)", how, emptyDetail(resp))
}

// shrinkPrompt: the prompt without the skill, and with only the latest few
// messages; nil when that's no smaller, or tools are in play.
func shrinkPrompt(msgs []llm.ChatMessage, skillText string) ([]llm.ChatMessage, string) {
	const keep = 6
	for _, m := range msgs {
		if m.Role == llm.RoleTool || len(m.ToolCalls) > 0 {
			return nil, ""
		}
	}
	var what []string
	lead := 0 // the system messages: kept
	for lead < len(msgs) && msgs[lead].Role == llm.RoleSystem {
		lead++
	}
	out := append([]llm.ChatMessage(nil), msgs[:lead]...)
	for i := range out {
		if skillText != "" && strings.Contains(out[i].Content, skillText) {
			out[i].Content = strings.Replace(out[i].Content, skillText, "", 1)
			what = append(what, "without its skill")
			break
		}
	}
	rest := msgs[lead:]
	if len(rest) > keep {
		rest = rest[len(rest)-keep:]
		for len(rest) > 1 && rest[0].Role == llm.RoleAssistant { // start with a person's message
			rest = rest[1:]
		}
		what = append(what, fmt.Sprintf("seeing only the last %d messages", len(rest)))
	}
	if len(what) == 0 {
		return nil, ""
	}
	return append(out, rest...), strings.Join(what, ", ")
}

func tries(reloaded bool) string {
	if reloaded {
		return "even after it was reloaded"
	}
	return "twice"
}

// emptyDetail is what the provider said about an empty reply.
func emptyDetail(resp llm.ChatResponse) string {
	d := fmt.Sprintf("%d tokens out", resp.OutputTokens)
	if resp.InputTokens > 0 {
		d = fmt.Sprintf("%d tokens in, %d out", resp.InputTokens, resp.OutputTokens)
	}
	if resp.StopReason != "" {
		d += ", stopped: " + resp.StopReason
	}
	if t := len(strings.TrimSpace(resp.Thinking)); t > 0 {
		d += fmt.Sprintf(", %d characters of thinking", t)
	}
	return d
}

// cleanReply drops the bot's own "Name:" from the start of the reply and
// of each line (models that see "Name: text" in a group copy the pattern).
func cleanReply(text string, b Bot) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, l := range lines {
		lines[i] = dropOwnName(l, b)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func dropOwnName(line string, b Bot) string {
	lead := len(line) - len(strings.TrimLeft(line, " \t*_"))
	l := line[lead:]
	for _, n := range []string{b.Label(), b.Name} {
		if n == "" || len(l) <= len(n) || !strings.EqualFold(l[:len(n)], n) {
			continue
		}
		rest := strings.TrimLeft(l[len(n):], " *_")
		if strings.HasPrefix(rest, ":") {
			return strings.TrimLeft(strings.TrimPrefix(rest, ":"), " *_")
		}
	}
	return line
}

// speakersFor names the others in a group conversation, as the bot sees
// them in its context ("Name: text"), so a reply that goes on to write
// their lines is cut there (llm.ChatRequest.Speakers). Nil outside groups.
func speakersFor(conv *Conversation, b Bot, history []Message) []string {
	others := 0
	for _, p := range conv.Participants {
		if !(p.Kind == KindBot && p.ID == b.Name) {
			others++
		}
	}
	if others < 2 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		k := strings.ToLower(strings.TrimSpace(n))
		if len(k) < 2 || seen[k] || strings.EqualFold(n, b.Name) || strings.EqualFold(n, b.Label()) {
			return
		}
		seen[k] = true
		out = append(out, strings.TrimSpace(n))
	}
	for _, p := range conv.Participants {
		if p.Kind == KindBot && p.ID == b.Name {
			continue
		}
		add(p.Label())
		add(p.ID)
	}
	for _, m := range history {
		if !(m.AuthorKind == KindBot && m.AuthorID == b.Name) {
			add(labelOf(m))
		}
	}
	return out
}

func labelOf(m Message) string {
	if m.AuthorName != "" {
		return m.AuthorName
	}
	return m.AuthorID
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…[truncated]"
}

// ---------------------------------------------------------------- locks

// keyedLocks serializes turns within one conversation (in this process).
type keyedLocks struct {
	mu sync.Mutex
	m  map[string]*lockEntry
}

type lockEntry struct {
	mu   sync.Mutex
	refs int
}

func (k *keyedLocks) lock(key string) func() {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[string]*lockEntry{}
	}
	e, ok := k.m[key]
	if !ok {
		e = &lockEntry{}
		k.m[key] = e
	}
	e.refs++
	k.mu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		k.mu.Lock()
		if e.refs--; e.refs == 0 {
			delete(k.m, key)
		}
		k.mu.Unlock()
	}
}

// warnNoTools tells a conversation once (per bot, per server run) that the
// bot's model can't use tools, so its tools are switched off.
func (s *Service) warnNoTools(convID string, b Bot) {
	if _, told := s.noToolsWarned.LoadOrStore(b.Name+"|"+b.Model, true); told {
		s.log.Printf("chat: bot=%s model=%s can't use tools; sent without them", b.Name, b.Model)
		return
	}
	s.log.Printf("chat: bot=%s model=%s can't use tools; sending without them from now on", b.Name, b.Model)
	msg := b.Label() + "'s model (" + orModel(b.Model) + ") can't use tools, so its tools are switched off. It still replies normally."
	if b.imageMode() == ImageTool {
		msg += " For pictures, set Pictures to \"In its replies\" or use Automatic pictures."
	}
	s.notice(convID, msg, "tools_unsupported")
}

func orModel(m string) string {
	if m == "" {
		return "the default model"
	}
	return m
}

// Mentioned reports whether content @mentions name (a handle or display name).
func Mentioned(content, name string) bool { return mentioned(content, name) }
