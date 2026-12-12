package server

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/imagegen"
	"mcpserver/internal/mcp"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

// Chat methods. The server trusts the caller's user IDs: put it behind your
// app's authentication rather than exposing it to end users directly.

func init() {
	for name, h := range map[string]methodHandler{
		"createBot":           (*Server).handleCreateBot,
		"getBot":              (*Server).handleGetBot,
		"listBots":            (*Server).handleListBots,
		"deleteBot":           (*Server).handleDeleteBot,
		"createConversation":  (*Server).handleCreateConversation,
		"getConversation":     (*Server).handleGetConversation,
		"listConversations":   (*Server).handleListConversations,
		"addParticipant":      (*Server).handleAddParticipant,
		"deleteConversation":  (*Server).handleDeleteConversation,
		"sendMessage":         (*Server).handleSendMessage,
		"botTurn":             (*Server).handleBotTurn,
		"getMessages":         (*Server).handleGetMessages,
		"listImages":          (*Server).handleListImages,
		"searchMessages":      (*Server).handleSearchMessages,
		"openDirect":          (*Server).handleOpenDirect,
		"leaveConversation":   (*Server).handleLeaveConversation,
		"listRooms":           (*Server).handleListRooms,
		"archiveConversation": (*Server).handleArchiveConversation,
		"archiveForUser":      (*Server).handleArchiveForUser,
		"listArchived":        (*Server).handleListArchived,
		"createUser":          (*Server).handleCreateUser,
		"updateUser":          (*Server).handleUpdateUser,
		"getUser":             (*Server).handleGetUser,
		"listUsers":           (*Server).handleListUsers,
		"listImageBackends":   (*Server).handleListImageBackends,
		"saveImageBackend":    (*Server).handleSaveImageBackend,
		"deleteImageBackend":  (*Server).handleDeleteImageBackend,
		"probeImageBackend":   (*Server).handleProbeImageBackend,
		"generateImage":       (*Server).handleGenerateImage,
		"listTTSBackends":     (*Server).handleListTTSBackends,
		"saveTTSBackend":      (*Server).handleSaveTTSBackend,
		"deleteTTSBackend":    (*Server).handleDeleteTTSBackend,
		"probeTTSBackend":     (*Server).handleProbeTTSBackend,
		"listVoices":          (*Server).handleListVoices,
		"speak":               (*Server).handleSpeak,
		"listSTTBackends":     (*Server).handleListSTTBackends,
		"saveSTTBackend":      (*Server).handleSaveSTTBackend,
		"deleteSTTBackend":    (*Server).handleDeleteSTTBackend,
		"probeSTTBackend":     (*Server).handleProbeSTTBackend,
		"transcribe":          (*Server).handleTranscribe,
		"speakMessage":        (*Server).handleSpeakMessage,
		"listVideoBackends":   (*Server).handleListVideoBackends,
		"saveVideoBackend":    (*Server).handleSaveVideoBackend,
		"deleteVideoBackend":  (*Server).handleDeleteVideoBackend,
		"probeVideoBackend":   (*Server).handleProbeVideoBackend,
		"listVideoModels":     (*Server).handleListVideoModels,
		"freeVideoBackend":    (*Server).handleFreeVideoBackend,
		"generateVideo":       (*Server).handleGenerateVideo,
		"listVideoJobs":       (*Server).handleListVideoJobs,
		"cancelVideo":         (*Server).handleCancelVideo,
		"deleteMessage":       (*Server).handleDeleteMessage,
		"stopReplies":         (*Server).handleStopReplies,
		"stopPicture":         (*Server).handleStopPicture,
		"listAutoReplies":     (*Server).handleListAutoReplies,
		"setAutoReply":        (*Server).handleSetAutoReply,
		"draftReply":          (*Server).handleDraftReply,
	} {
		handlers[name] = h
	}
}

func (s *Server) chatSvc() (*chat.Service, *mcp.Error) {
	if s.chat == nil {
		return nil, mcp.NewError(mcp.CodeInternal, "chat is not enabled on this server")
	}
	return s.chat, nil
}

func chatErr(err error) *mcp.Error {
	var ie *chat.InputError
	var me *chat.ModelError
	switch {
	case errors.Is(err, chat.ErrNotFound):
		return mcp.NewError(mcp.CodeNotFound, "not found")
	case errors.Is(err, chat.ErrExists):
		return mcp.NewError(mcp.CodeInvalidParams, "already exists")
	case errors.As(err, &ie):
		return mcp.NewError(mcp.CodeInvalidParams, "%s", ie.Msg)
	case errors.As(err, &me):
		return mcp.NewError(mcp.CodeModelFailed, "%v", err)
	case errors.Is(err, context.DeadlineExceeded):
		return mcp.NewError(mcp.CodeInternal, "timed out (raise -timeout for slow local models)")
	default:
		return mcp.NewError(mcp.CodeInternal, "%v", err)
	}
}

type nameParams struct {
	Name string `json:"name"`
}

type convParams struct {
	ConversationID string `json:"conversation_id"`
}

func (s *Server) handleCreateBot(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var b chat.Bot
	if e := bind(req, &b); e != nil {
		return nil, e
	}
	out, err := svc.SaveBot(ctx, b)
	if err != nil {
		return nil, chatErr(err)
	}
	return out, nil
}

func (s *Server) handleGetBot(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p nameParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	b, err := svc.Store().GetBot(ctx, p.Name)
	if err != nil {
		return nil, chatErr(err)
	}
	return b, nil
}

func (s *Server) handleListBots(ctx context.Context, _ mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	bots, err := svc.Store().ListBots(ctx)
	if err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"bots": bots}, nil
}

func (s *Server) handleDeleteBot(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p nameParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.Store().DeleteBot(ctx, p.Name); err != nil {
		return nil, chatErr(err)
	}
	_ = svc.ForgetLessons(ctx, p.Name) // a new bot with this name starts fresh
	_ = svc.ClearUsage(ctx, "bot:"+p.Name)
	return map[string]any{"deleted": p.Name}, nil
}

func (s *Server) handleCreateConversation(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p chat.NewConversation
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	c, err := svc.CreateConversation(ctx, p)
	if err != nil {
		return nil, chatErr(err)
	}
	return c, nil
}

func (s *Server) handleGetConversation(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p convParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	c, err := svc.Store().GetConversation(ctx, p.ConversationID)
	if err != nil {
		return nil, chatErr(err)
	}
	return c, nil
}

func (s *Server) handleListConversations(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		UserID string    `json:"user_id"`
		Bot    string    `json:"bot"`
		Before time.Time `json:"before"`
		Limit  int       `json:"limit"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	f := chat.ConversationFilter{Before: p.Before, Limit: p.Limit}
	switch {
	case p.UserID != "" && p.Bot != "":
		return nil, mcp.NewError(mcp.CodeInvalidParams, "filter by user_id or bot, not both")
	case p.UserID != "":
		f.ParticipantKind, f.ParticipantID = chat.KindUser, p.UserID
	case p.Bot != "":
		f.ParticipantKind, f.ParticipantID = chat.KindBot, p.Bot
	}
	list, err := svc.Store().ListConversations(ctx, f)
	if err != nil {
		return nil, chatErr(err)
	}
	out := map[string]any{"conversations": list}
	if n := len(list); n > 0 && n == clamp(p.Limit, 20, 200) {
		out["next_before"] = list[n-1].UpdatedAt
	}
	return out, nil
}

func (s *Server) handleAddParticipant(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string            `json:"conversation_id"`
		User           *chat.Participant `json:"user"`
		Bot            string            `json:"bot"`
		By             string            `json:"by"` // user who added them, for the notice
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	var part chat.Participant
	switch {
	case p.User != nil && p.Bot != "":
		return nil, mcp.NewError(mcp.CodeInvalidParams, "give user or bot, not both")
	case p.User != nil:
		part = *p.User
		part.Kind = chat.KindUser
	case p.Bot != "":
		part = chat.Participant{Kind: chat.KindBot, ID: p.Bot}
	default:
		return nil, mcp.NewError(mcp.CodeInvalidParams, "user or bot is required")
	}
	c, err := svc.AddParticipant(ctx, p.ConversationID, part, p.By)
	if err != nil {
		return nil, chatErr(err)
	}
	return c, nil
}

func (s *Server) handleDeleteConversation(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p convParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.DeleteConversation(ctx, p.ConversationID); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"deleted": p.ConversationID}, nil
}

func (s *Server) handleSendMessage(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p chat.SendParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	res, err := svc.Send(ctx, p)
	if err != nil {
		me := chatErr(err)
		if res.Message.ID != "" {
			// The user's message was stored even though a bot failed.
			me.Data = res
		}
		return nil, me
	}
	return res, nil
}

func (s *Server) handleBotTurn(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		Bot            string `json:"bot"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if p.Bot == "" {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "bot is required")
	}
	m, err := svc.BotTurn(ctx, p.ConversationID, p.Bot)
	if err != nil {
		return nil, chatErr(err)
	}
	return m, nil
}

func (s *Server) handleGetMessages(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		Limit          int    `json:"limit"`
		BeforeSeq      int64  `json:"before_seq"`
		AfterSeq       int64  `json:"after_seq"`
		IncludeTools   bool   `json:"include_tools"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	msgs, err := svc.Store().ListMessages(ctx, p.ConversationID, chat.MessageQuery{
		BeforeSeq: p.BeforeSeq, AfterSeq: p.AfterSeq, Limit: p.Limit, IncludeTools: p.IncludeTools,
	})
	if err != nil {
		return nil, chatErr(err)
	}
	out := map[string]any{"conversation_id": p.ConversationID, "messages": msgs}
	if n := len(msgs); n > 0 && n == clamp(p.Limit, 50, 1000) && p.AfterSeq == 0 {
		out["next_before_seq"] = msgs[0].Seq
	}
	return out, nil
}

// handleListImages lists every picture in a conversation, oldest first
// (for slideshows).
func (s *Server) handleListImages(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	imgs, err := svc.ConversationImages(ctx, p.ConversationID)
	if err != nil {
		return nil, chatErr(err)
	}
	if imgs == nil {
		imgs = []chat.SharedImage{}
	}
	return map[string]any{"conversation_id": p.ConversationID, "images": imgs}, nil
}

func (s *Server) handleSearchMessages(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		Query          string `json:"query"`
		ConversationID string `json:"conversation_id"`
		UserID         string `json:"user_id"`
		Bot            string `json:"bot"`
		Limit          int    `json:"limit"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if p.Query == "" {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "query is required")
	}
	q := chat.SearchQuery{Query: p.Query, ConversationID: p.ConversationID, Limit: p.Limit}
	switch {
	case p.ConversationID != "":
	case p.UserID != "":
		q.ParticipantKind, q.ParticipantID = chat.KindUser, p.UserID
	case p.Bot != "":
		q.ParticipantKind, q.ParticipantID = chat.KindBot, p.Bot
	default:
		return nil, mcp.NewError(mcp.CodeInvalidParams, "give conversation_id, user_id or bot to scope the search")
	}
	hits, err := svc.SearchMessages(ctx, q)
	if err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"query": p.Query, "messages": hits}, nil
}

func clamp(n, def, max int) int {
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func (s *Server) handleOpenDirect(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		A chat.Participant `json:"a"`
		B chat.Participant `json:"b"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	c, err := svc.OpenDirect(ctx, p.A, p.B)
	if err != nil {
		return nil, chatErr(err)
	}
	return c, nil
}

func (s *Server) handleLeaveConversation(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		UserID         string `json:"user_id"`
		Bot            string `json:"bot"`
		By             string `json:"by"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	kind, id := chat.KindUser, p.UserID
	if p.Bot != "" {
		kind, id = chat.KindBot, p.Bot
	}
	if id == "" {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "user_id or bot is required")
	}
	if err := svc.Leave(ctx, p.ConversationID, kind, id, p.By); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"left": id}, nil
}

func (s *Server) handleListRooms(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		Before          time.Time `json:"before"`
		Limit           int       `json:"limit"`
		IncludeArchived bool      `json:"include_archived"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	rooms, err := svc.Store().ListConversations(ctx, chat.ConversationFilter{
		Kind: chat.ConvRoom, Visibility: chat.VisPublic, Before: p.Before, Limit: p.Limit,
	})
	if err != nil {
		return nil, chatErr(err)
	}
	if !p.IncludeArchived { // archived rooms aren't advertised
		open := rooms[:0]
		for _, r := range rooms {
			if !r.Archived() {
				open = append(open, r)
			}
		}
		rooms = open
	}
	return map[string]any{"rooms": rooms}, nil
}

// handleArchiveConversation archives a room for everyone (read-only), or
// reopens it.
func (s *Server) handleArchiveConversation(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string           `json:"conversation_id"`
		Archived       bool             `json:"archived"`
		User           chat.Participant `json:"user"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	c, err := svc.SetArchived(ctx, p.ConversationID, p.User, p.Archived)
	if err != nil {
		return nil, chatErr(err)
	}
	return c, nil
}

// handleArchiveForUser puts a conversation in or out of one person's Archived list.
func (s *Server) handleArchiveForUser(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		UserID         string `json:"user_id"`
		ConversationID string `json:"conversation_id"`
		Archived       bool   `json:"archived"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if p.UserID == "" {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "user_id is required")
	}
	if err := svc.SetArchivedForMe(ctx, p.UserID, p.ConversationID, p.Archived); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"conversation_id": p.ConversationID, "archived": p.Archived}, nil
}

func (s *Server) handleListArchived(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		UserID string `json:"user_id"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	m, err := svc.Store().UserArchived(ctx, p.UserID)
	if err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"archived": m}, nil
}

func (s *Server) handleCreateUser(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var u chat.User
	if e := bind(req, &u); e != nil {
		return nil, e
	}
	u.IsAdmin = false // admins are set by the web UI's -admins flag
	out, err := svc.CreateUser(ctx, u)
	if err != nil {
		return nil, chatErr(err)
	}
	return out, nil
}

func (s *Server) handleUpdateUser(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var u chat.User
	if e := bind(req, &u); e != nil {
		return nil, e
	}
	out, err := svc.UpdateProfile(ctx, u)
	if err != nil {
		return nil, chatErr(err)
	}
	return out, nil
}

func (s *Server) handleGetUser(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ID string `json:"id"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	u, err := svc.Store().GetUser(ctx, p.ID)
	if err != nil {
		return nil, chatErr(err)
	}
	return u, nil
}

func (s *Server) handleListUsers(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		Limit int `json:"limit"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	users, err := svc.Store().ListUsers(ctx, p.Limit)
	if err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"users": users}, nil
}

// ---------------------------------------------------------------- images

// redact hides a generator's password; has_password says whether one is set.
func redact(c imagegen.Config) map[string]any {
	return map[string]any{
		"name": c.Name, "kind": c.Kind, "url": c.URL, "username": c.Username, "has_password": c.Password != "",
		"checkpoint": c.Checkpoint, "width": c.Width, "steps": c.Steps, "cfg_scale": c.CFGScale,
		"sampler": c.Sampler, "negative_prompt": c.NegativePrompt, "prompt_prefix": c.PromptPrefix,
		"timeout_seconds": c.TimeoutSec, "created_at": c.CreatedAt, "updated_at": c.UpdatedAt,
		"scheduler": c.Scheduler, "clip_skip": c.ClipSkip, "vae": c.VAE, "hires_fix": c.HiresFix, "hires_scale": c.HiresScale,
		"hires_upscaler": c.HiresUpscaler, "hires_steps": c.HiresSteps, "hires_denoise": c.HiresDenoise,
		"restore_faces": c.RestoreFaces, "tiling": c.Tiling, "refiner": c.Refiner, "refiner_switch_at": c.RefinerSwitchAt,
	}
}

func (s *Server) handleListImageBackends(ctx context.Context, _ mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	list, err := svc.Store().ListImageBackends(ctx)
	if err != nil {
		return nil, chatErr(err)
	}
	out := []map[string]any{}
	for _, c := range list {
		out = append(out, redact(c))
	}
	return map[string]any{"backends": out}, nil
}

func (s *Server) handleSaveImageBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c imagegen.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	out, err := svc.SaveImageBackend(ctx, c)
	if err != nil {
		return nil, chatErr(err)
	}
	return redact(out), nil
}

func (s *Server) handleDeleteImageBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p nameParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.Store().DeleteImageBackend(ctx, p.Name); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"deleted": p.Name}, nil
}

func (s *Server) handleProbeImageBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		imagegen.Config
		Rescan bool `json:"rescan"` // ask the server to look for new checkpoint files first
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	inv, err := svc.ProbeImageBackend(ctx, p.Config, p.Rescan)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, chatErr(err)
		}
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "checkpoints": inv.Checkpoints, "samplers": inv.Samplers,
		"schedulers": inv.Schedulers, "upscalers": inv.Upscalers, "vaes": inv.VAEs,
		"loaded": inv.Loaded, "rescanned": inv.Rescanned}, nil
}

func (s *Server) handleGenerateImage(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p chat.ImageParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	m, err := svc.Imagine(ctx, p)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) || errors.Is(err, chat.ErrNotFound) {
			return nil, chatErr(err)
		}
		return nil, mcp.NewError(mcp.CodeToolFailed, "%v", err)
	}
	if p.Async {
		return map[string]any{"queued": true}, nil
	}
	return m, nil
}

// ---------------------------------------------------------------- voices (TTS)

func (s *Server) handleListTTSBackends(ctx context.Context, _ mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	list, err := svc.Store().ListTTSBackends(ctx)
	if err != nil {
		return nil, chatErr(err)
	}
	out := []map[string]any{}
	for _, c := range list { // never the API key; has_api_key says whether one is set
		out = append(out, c.Redacted())
	}
	return map[string]any{"backends": out}, nil
}

func (s *Server) handleSaveTTSBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c tts.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	out, err := svc.SaveTTSBackend(ctx, c)
	if err != nil {
		return nil, chatErr(err)
	}
	return out, nil
}

func (s *Server) handleDeleteTTSBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p nameParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.Store().DeleteTTSBackend(ctx, p.Name); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"deleted": p.Name}, nil
}

func (s *Server) handleProbeTTSBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c tts.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	res, err := svc.ProbeTTSBackend(ctx, c)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, chatErr(err)
		}
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "voices": voiceIDs(res.Voices), "details": voiceDetails(res.Voices),
		"test_voice": res.Voice, "sample_seconds": res.SampleSeconds, "took_seconds": res.TookSeconds, "sample_error": res.SampleError}, nil
}

func voiceIDs(vs []tts.Voice) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.ID
	}
	return out
}

func voiceDetails(vs []tts.Voice) []map[string]string {
	out := make([]map[string]string, len(vs))
	for i, v := range vs {
		out[i] = map[string]string{"id": v.ID, "language": v.Language, "language_name": tts.LanguageName(v.Language)}
	}
	return out
}

func (s *Server) handleListVoices(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		Backend string `json:"backend"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	voices, err := svc.Voices(ctx, p.Backend)
	if err != nil {
		return nil, ttsErr(err)
	}
	return map[string]any{"backend": p.Backend, "voices": voiceIDs(voices), "details": voiceDetails(voices)}, nil
}

// ---------------------------------------------------------------- speech recognition

// handleListSTTBackends never returns API keys; has_api_key says whether one is set.
func (s *Server) handleListSTTBackends(ctx context.Context, _ mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	list, err := svc.Store().ListSTTBackends(ctx)
	if err != nil {
		return nil, chatErr(err)
	}
	out := []map[string]any{}
	for _, c := range list {
		out = append(out, c.Redacted())
	}
	return map[string]any{"backends": out}, nil
}

func (s *Server) handleSaveSTTBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c stt.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	out, err := svc.SaveSTTBackend(ctx, c)
	if err != nil {
		return nil, chatErr(err)
	}
	return out.Redacted(), nil
}

func (s *Server) handleDeleteSTTBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p nameParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.Store().DeleteSTTBackend(ctx, p.Name); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"deleted": p.Name}, nil
}

func (s *Server) handleProbeSTTBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c stt.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	res, err := svc.ProbeSTTBackend(ctx, c)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, chatErr(err)
		}
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "sample_seconds": res.SampleSeconds, "took_seconds": res.TookSeconds, "heard": res.Heard}, nil
}

// handleTranscribe turns base64 WAV (16 kHz mono works best) into text,
// using user_id's dictation settings.
func (s *Server) handleTranscribe(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		UserID      string `json:"user_id"`
		AudioBase64 string `json:"audio_base64"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	wav, err := base64.StdEncoding.DecodeString(p.AudioBase64)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "audio_base64 isn't valid base64")
	}
	out, err := svc.Transcribe(ctx, p.UserID, wav)
	if err != nil {
		return nil, ttsErr(err)
	}
	return out, nil
}

// handleSpeak reads any text aloud and returns base64 WAV.
func (s *Server) handleSpeak(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		Backend string `json:"backend"`
		Speaker string `json:"speaker"`
		Text    string `json:"text"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	wav, err := svc.SpeakText(ctx, p.Backend, p.Speaker, p.Text)
	if err != nil {
		return nil, ttsErr(err)
	}
	return map[string]any{"mime": "audio/wav", "audio_base64": base64.StdEncoding.EncodeToString(wav)}, nil
}

// handleSpeakMessage reads a stored message in its author's voice.
func (s *Server) handleSpeakMessage(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	path, err := svc.Speak(ctx, p.ConversationID, p.MessageID)
	if err != nil {
		return nil, ttsErr(err)
	}
	wav, err := os.ReadFile(path)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return map[string]any{"mime": "audio/wav", "audio_base64": base64.StdEncoding.EncodeToString(wav)}, nil
}

// ttsErr reports voice-server failures as tool failures, not internal errors.
func ttsErr(err error) *mcp.Error {
	var ie *chat.InputError
	if errors.As(err, &ie) || errors.Is(err, chat.ErrNotFound) {
		return chatErr(err)
	}
	return mcp.NewError(mcp.CodeToolFailed, "%v", err)
}

// ---------------------------------------------------------------- video clips

// handleListVideoBackends never returns passwords or API keys.
func (s *Server) handleListVideoBackends(ctx context.Context, _ mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	list, err := svc.Store().ListVideoBackends(ctx)
	if err != nil {
		return nil, chatErr(err)
	}
	out := []map[string]any{}
	for _, c := range list {
		out = append(out, c.Redacted())
	}
	return map[string]any{"backends": out, "presets": videogen.Presets(), "placeholders": videogen.Placeholders}, nil
}

func (s *Server) handleSaveVideoBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c videogen.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	out, err := svc.SaveVideoBackend(ctx, c)
	if err != nil {
		return nil, chatErr(err)
	}
	return out.Redacted(), nil
}

func (s *Server) handleDeleteVideoBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p nameParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.Store().DeleteVideoBackend(ctx, p.Name); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"deleted": p.Name}, nil
}

func (s *Server) handleProbeVideoBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c videogen.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	res, err := svc.ProbeVideoBackend(ctx, c)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, chatErr(err)
		}
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": len(res.Problems) == 0, "result": res}, nil
}

// handleListVideoModels lists a ComfyUI machine's model files by kind.
func (s *Server) handleListVideoModels(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var c videogen.Config
	if e := bind(req, &c); e != nil {
		return nil, e
	}
	files, err := svc.VideoModels(ctx, c)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, chatErr(err)
		}
		return map[string]any{"ok": false, "error": err.Error(), "kinds": videogen.ModelKinds}, nil
	}
	return map[string]any{"ok": true, "files": files, "kinds": videogen.ModelKinds}, nil
}

func (s *Server) handleFreeVideoBackend(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p nameParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.FreeVideoBackend(ctx, p.Name); err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, chatErr(err)
		}
		return nil, mcp.NewError(mcp.CodeToolFailed, "%v", err)
	}
	return map[string]any{"freed": p.Name}, nil
}

// handleGenerateVideo starts a clip and returns the job; the clip is posted
// to the conversation when it's ready.
func (s *Server) handleGenerateVideo(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p chat.VideoParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	job, err := svc.MakeVideo(ctx, p)
	if err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"queued": true, "job": job}, nil
}

func (s *Server) handleListVideoJobs(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p convParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	return map[string]any{"jobs": svc.VideoJobs(p.ConversationID)}, nil
}

func (s *Server) handleCancelVideo(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		JobID          string `json:"job_id"`
		UserID         string `json:"user_id"`
		Admin          bool   `json:"admin"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	if err := svc.CancelVideo(p.ConversationID, p.JobID, p.UserID, p.Admin || p.UserID == ""); err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"stopping": p.JobID}, nil
}

// ---------------------------------------------------------------- deleting and stopping

func (s *Server) handleDeleteMessage(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	ids, err := svc.DeleteMessage(ctx, p.ConversationID, p.MessageID)
	if err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"deleted": ids}, nil
}

// handleStopReplies stops bot replies in progress: one bot's, or all of them.
func (s *Server) handleStopReplies(_ context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		Bot            string `json:"bot"`
		By             string `json:"by"` // who stopped them, for the note in the conversation
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	return map[string]any{"stopped": svc.StopReplies(p.ConversationID, p.Bot, p.By)}, nil
}

func (s *Server) handleStopPicture(_ context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p struct {
		ConversationID string `json:"conversation_id"`
		UserID         string `json:"user_id"`
		By             string `json:"by"`
	}
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	return map[string]any{"stopped": svc.StopPicture(p.ConversationID, p.UserID, p.By)}, nil
}

// ---------------------------------------------------------------- auto replies and suggestions

func (s *Server) handleListAutoReplies(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p convParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	list, err := svc.AutoReplies(ctx, p.ConversationID)
	if err != nil {
		return nil, chatErr(err)
	}
	return map[string]any{"auto_replies": list}, nil
}

func (s *Server) handleSetAutoReply(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var a chat.AutoReply
	if e := bind(req, &a); e != nil {
		return nil, e
	}
	out, err := svc.SetAutoReply(ctx, a)
	if err != nil {
		return nil, chatErr(err)
	}
	return out, nil
}

// handleDraftReply suggests a person's next message; nothing is posted.
func (s *Server) handleDraftReply(ctx context.Context, req mcp.Request) (any, *mcp.Error) {
	svc, e := s.chatSvc()
	if e != nil {
		return nil, e
	}
	var p chat.DraftParams
	if e := bind(req, &p); e != nil {
		return nil, e
	}
	d, err := svc.DraftReply(ctx, p)
	if err != nil {
		return nil, chatErr(err)
	}
	return d, nil
}
