package web

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/imagegen"
	"mcpserver/internal/mcp"
	"mcpserver/internal/videogen"
)

type method func(g *Gateway, ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error)

// methods is everything the browser may call. Each one checks permissions
// and fills in the caller's identity before dispatching to the MCP server.
var methods = map[string]method{
	"bootstrap":        (*Gateway).bootstrap,
	"updateMe":         (*Gateway).updateMe,
	"saveBot":          (*Gateway).saveBot,
	"deleteBot":        (*Gateway).deleteBot,
	"draftBot":         (*Gateway).draftBot,
	"backendModels":    (*Gateway).backendModels,
	"myConversations":  (*Gateway).myConversations,
	"listRooms":        passthrough("listRooms"),
	"createRoom":       (*Gateway).createRoom,
	"deleteRoom":       (*Gateway).deleteRoom,
	"archive":          (*Gateway).archive,
	"deleteDirect":     (*Gateway).deleteDirect,
	"openDirect":       (*Gateway).openDirect,
	"getConversation":  (*Gateway).getConversation,
	"getMessages":      (*Gateway).getMessages,
	"listImages":       (*Gateway).listImages,
	"photoDescription": (*Gateway).photoDescription,
	"searchMessages":   (*Gateway).searchMessages,
	"join":             (*Gateway).join,
	"invite":           (*Gateway).invite,
	"leave":            (*Gateway).leave,
	"removeBot":        (*Gateway).removeBot,
	"send":             (*Gateway).send,
	"botTurn":          (*Gateway).botTurn,

	"listImageBackends":  (*Gateway).listImageBackends,
	"saveImageBackend":   adminOnly("saveImageBackend"),
	"deleteImageBackend": adminOnly("deleteImageBackend"),
	"probeImageBackend":  adminOnly("probeImageBackend"),
	"generateImage":      (*Gateway).generateImage,
	"imageOptions":       (*Gateway).imageOptions,

	"listTTSBackends":  (*Gateway).listTTSBackends,
	"saveTTSBackend":   adminOnly("saveTTSBackend"),
	"deleteTTSBackend": adminOnly("deleteTTSBackend"),
	"probeTTSBackend":  adminOnly("probeTTSBackend"),
	"listVoices":       (*Gateway).listVoices,

	"listSTTBackends":  (*Gateway).listSTTBackends,
	"saveSTTBackend":   adminOnly("saveSTTBackend"),
	"deleteSTTBackend": adminOnly("deleteSTTBackend"),
	"probeSTTBackend":  adminOnly("probeSTTBackend"),

	"listVideoBackends":  (*Gateway).listVideoBackends,
	"saveVideoBackend":   adminOnly("saveVideoBackend"),
	"deleteVideoBackend": adminOnly("deleteVideoBackend"),
	"probeVideoBackend":  adminOnly("probeVideoBackend"),
	"listVideoModels":    adminOnly("listVideoModels"),
	"freeVideoBackend":   adminOnly("freeVideoBackend"),
	"generateVideo":      (*Gateway).generateVideo,
	"videoJobs":          (*Gateway).videoJobs,
	"cancelVideo":        (*Gateway).cancelVideo,
	"deleteMessage":      (*Gateway).deleteMessage,
	"stop":               (*Gateway).stop,
	"autoReplies":        (*Gateway).autoReplies,
	"setAutoReply":       (*Gateway).setAutoReply,
	"draftReply":         (*Gateway).draftReply,
}

// autoReplies lists a conversation's auto-reply settings, for anyone who can
// read it, with can_change saying which ones this person may change.
func (g *Gateway) autoReplies(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	res, e := g.call(ctx, "listAutoReplies", map[string]any{"conversation_id": c.ID})
	if e != nil {
		return nil, e
	}
	list, _ := res.(map[string]any)["auto_replies"].([]chat.AutoReply)
	out := []map[string]any{}
	for _, a := range list {
		item := map[string]any{"setting": a, "can_change": g.canSetAuto(ctx, me, &c, a.Kind, a.ID)}
		if a.Kind == chat.KindUser && a.ID != me.ID {
			a.Instructions, a.Model, a.Backend = "", "", "" // someone else's stand-in: private
			item["setting"] = a
		}
		out = append(out, item)
	}
	bots := map[string]bool{}
	for _, b := range c.Participants {
		if b.Kind == chat.KindBot {
			bots[b.ID] = g.canSetAuto(ctx, me, &c, chat.KindBot, b.ID)
		}
	}
	return map[string]any{"auto_replies": out, "bots_you_can_set": bots, "you_can_set_yours": c.IsMember(chat.KindUser, me.ID)}, nil
}

// canSetAuto: your own stand-in only (nobody, admins included, can make a
// model write as someone else). A bot's: anyone in a direct or group
// conversation; in a room, its creator, the bot's maker, or an admin.
func (g *Gateway) canSetAuto(ctx context.Context, me *chat.User, c *chat.Conversation, kind, id string) bool {
	if c.Archived() || !c.IsMember(kind, id) {
		return false
	}
	if kind == chat.KindUser {
		return id == me.ID
	}
	if me.IsAdmin {
		return true
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return false
	}
	if b, err := g.chat.Store().GetBot(ctx, id); err != nil || !g.canUseBot(me, &b) {
		return false
	}
	if c.Kind != chat.ConvRoom || c.CreatedBy == me.ID {
		return true
	}
	b, err := g.chat.Store().GetBot(ctx, id)
	return err == nil && g.canManageBot(me, &b)
}

func (g *Gateway) setAutoReply(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var a chat.AutoReply
	if e := decode(raw, &a); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, a.ConversationID)
	if e != nil {
		return nil, e
	}
	if a.Kind == chat.KindUser && a.ID == "" {
		a.ID = me.ID
	}
	if !g.canSetAuto(ctx, me, &c, a.Kind, a.ID) {
		if a.Kind == chat.KindUser {
			return nil, forbidden("You can only turn on auto replies for yourself.")
		}
		return nil, forbidden("In a room, the room's creator, the bot's maker or an admin sets a bot's auto replies.")
	}
	a.ConversationID, a.SetBy = c.ID, me.ID
	return g.call(ctx, "setAutoReply", a)
}

// draftReply suggests your next message in a conversation, in your voice.
func (g *Gateway) draftReply(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.DraftParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return nil, forbidden("Join this room first.")
	}
	if g.drafts.blocked(me.ID) {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "That's a lot of suggestions for one hour; try again later.")
	}
	g.drafts.fail(me.ID) // counts toward the hourly limit
	p.ConversationID, p.UserID = c.ID, me.ID
	return g.call(ctx, "draftReply", p)
}

// deleteMessage: you can delete your own messages, replies from bots you
// made, and bot replies in your own direct conversation with that bot.
// Admins can delete any message.
func (g *Gateway) deleteMessage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		MessageID      string `json:"message_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	m, err := g.chat.Store().GetMessage(ctx, c.ID, p.MessageID)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That message is already gone.")
	} else if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	if !g.canDelete(ctx, me, &c, &m) {
		return nil, forbidden("You can delete your own messages, and replies from bots you made or talk to directly. Room moderators can delete any message in their room.")
	}
	return g.call(ctx, "deleteMessage", map[string]any{"conversation_id": c.ID, "message_id": m.ID})
}

func (g *Gateway) canDelete(ctx context.Context, me *chat.User, c *chat.Conversation, m *chat.Message) bool {
	switch {
	case me.IsAdmin, g.chat.IsModerator(c, me.ID): // moderators: anything in their room
		return true
	case m.AuthorKind == chat.KindUser:
		return m.AuthorID == me.ID
	case m.AuthorKind == chat.KindBot:
		if (c.Kind == chat.ConvDirect || chat.IsConsole(c)) && c.IsMember(chat.KindUser, me.ID) {
			return true
		}
		b, err := g.chat.Store().GetBot(ctx, m.AuthorID)
		return err == nil && g.canManageBot(me, &b)
	}
	return false
}

// stop stops work in progress in a conversation: bot replies (anyone taking
// part can stop them; bot "" = all) or your own picture.
func (g *Gateway) stop(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Bot            string `json:"bot"`
		Picture        bool   `json:"picture"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) && !me.IsAdmin {
		return nil, forbidden("Join this room first.")
	}
	if p.Picture {
		return g.call(ctx, "stopPicture", map[string]any{"conversation_id": c.ID, "user_id": me.ID, "by": me.Label()})
	}
	return g.call(ctx, "stopReplies", map[string]any{"conversation_id": c.ID, "bot": p.Bot, "by": me.Label()})
}

// listVideoBackends: admins get settings (never passwords or API keys);
// everyone else what the Animate and /video features need.
func (g *Gateway) listVideoBackends(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	res, e := g.call(ctx, "listVideoBackends", nil)
	if e != nil || me.IsAdmin {
		return res, e
	}
	list, _ := res.(map[string]any)["backends"].([]map[string]any)
	out := []map[string]any{}
	for _, c := range list {
		pub := map[string]any{}
		for _, k := range []string{"name", "label", "preset", "seconds", "max_seconds", "width", "height"} {
			pub[k] = c[k]
		}
		pub["can_animate"] = c["preset"] != videogen.PresetCustom || c["image_workflow"] != nil
		pub["can_imagine"] = c["preset"] != videogen.PresetCustom || c["workflow"] != nil
		out = append(out, pub)
	}
	return map[string]any{"backends": out}, nil
}

func (g *Gateway) generateVideo(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string  `json:"conversation_id"`
		Prompt         string  `json:"prompt"`
		NegativePrompt string  `json:"negative_prompt"`
		Shape          string  `json:"shape"`
		Backend        string  `json:"backend"`
		FromImage      string  `json:"from_image"`
		Seconds        float64 `json:"seconds"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) && !isPublicRoom(&c) {
		return nil, forbidden("Join this room first.")
	}
	if g.videos.blocked(me.ID) {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "That's a lot of videos for one hour; try again later.")
	}
	res, e := g.call(ctx, "generateVideo", chat.VideoParams{
		ConversationID: c.ID, User: chat.Participant{ID: me.ID, Name: me.Label()},
		Prompt: p.Prompt, NegativePrompt: p.NegativePrompt, Shape: p.Shape, Backend: p.Backend, FromImage: p.FromImage, Seconds: p.Seconds,
	})
	if e == nil {
		g.videos.fail(me.ID) // counts toward the hourly limit
	}
	return res, e
}

// videoJobs lists the clips being made in a conversation.
func (g *Gateway) videoJobs(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	return g.call(ctx, "listVideoJobs", map[string]any{"conversation_id": c.ID})
}

// cancelVideo stops a clip: your own, or any as an admin.
func (g *Gateway) cancelVideo(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		JobID          string `json:"job_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if me.ID == "" {
		return nil, forbidden("Sign in first.")
	}
	return g.call(ctx, "cancelVideo", map[string]any{"conversation_id": c.ID, "job_id": p.JobID, "user_id": me.ID, "admin": me.IsAdmin})
}

// listSTTBackends: admins get settings (never API keys); everyone else names
// and default languages.
func (g *Gateway) listSTTBackends(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	res, e := g.call(ctx, "listSTTBackends", nil)
	if e != nil || me.IsAdmin {
		return res, e
	}
	list, _ := res.(map[string]any)["backends"].([]map[string]any)
	out := []map[string]any{}
	for _, c := range list {
		out = append(out, map[string]any{"name": c["name"], "language": c["language"]})
	}
	return map[string]any{"backends": out}, nil
}

// listTTSBackends: admins get settings; everyone else just names.
func (g *Gateway) listTTSBackends(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	res, e := g.call(ctx, "listTTSBackends", nil)
	if e != nil || me.IsAdmin {
		return res, e
	}
	list, _ := res.(map[string]any)["backends"].([]map[string]any)
	out := []map[string]any{}
	for _, c := range list {
		out = append(out, map[string]any{"name": c["name"]})
	}
	return map[string]any{"backends": out}, nil
}

func (g *Gateway) listVoices(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Backend string `json:"backend"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	return g.call(ctx, "listVoices", p)
}

// adminOnly passes the params straight through, for admins only.
func adminOnly(name string) method {
	return func(g *Gateway, ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
		if !me.IsAdmin {
			return nil, forbidden("Only admins can change server settings.")
		}
		return g.call(ctx, name, raw)
	}
}

func passthrough(name string) method {
	return func(g *Gateway, ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
		return g.call(ctx, name, map[string]any{"limit": 1000})
	}
}

func forbidden(msg string) *mcp.Error { return mcp.NewError(codeForbidden, "%s", msg) }

func decode(raw json.RawMessage, v any) *mcp.Error {
	if err := json.Unmarshal(raw, v); err != nil {
		return mcp.NewError(mcp.CodeInvalidParams, "invalid params: %v", err)
	}
	return nil
}

// ---------------------------------------------------------------- permissions

func (g *Gateway) conversation(ctx context.Context, id string) (chat.Conversation, *mcp.Error) {
	c, err := g.chat.Store().GetConversation(ctx, id)
	if errors.Is(err, chat.ErrNotFound) {
		return c, mcp.NewError(mcp.CodeNotFound, "That conversation doesn't exist.")
	}
	if err != nil {
		return c, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return c, nil
}

func isPublicRoom(c *chat.Conversation) bool {
	return c.Kind == chat.ConvRoom && c.Visibility == chat.VisPublic
}

// canRead: members, plus anyone for public rooms (so people can look before joining).
func canRead(me *chat.User, c *chat.Conversation) bool {
	return c.IsMember(chat.KindUser, me.ID) || isPublicRoom(c)
}

func (g *Gateway) readable(ctx context.Context, me *chat.User, id string) (chat.Conversation, *mcp.Error) {
	c, e := g.conversation(ctx, id)
	if e != nil {
		return c, e
	}
	if !canRead(me, &c) {
		return c, mcp.NewError(mcp.CodeNotFound, "That conversation doesn't exist.") // don't reveal private rooms
	}
	return c, nil
}

func (g *Gateway) membership(ctx context.Context, me *chat.User, id string) (chat.Conversation, *mcp.Error) {
	c, e := g.readable(ctx, me, id)
	if e != nil {
		return c, e
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return c, forbidden("Join this room first.")
	}
	return c, nil
}

// ---------------------------------------------------------------- profile & directory

func (g *Gateway) bootstrap(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	// Read the version first: a change while this loads makes the page load again.
	version := g.chat.DirectoryVersion()
	users, e := g.visibleUsers(ctx, me)
	if e != nil {
		return nil, e
	}
	bots, e := g.visibleBots(ctx, me)
	if e != nil {
		return nil, e
	}
	backends := g.chat.Backends()
	names := []string{}
	for _, b := range backends {
		names = append(names, b.Name)
	}
	models := map[string]any{"models": names}
	var toolList []map[string]any
	for _, t := range g.tools.List() {
		toolList = append(toolList, map[string]any{"name": t.Name(), "restricted": chat.IsRestrictedTool(t.Name())})
	}
	for _, name := range []string{"memory_add", "memory_search", "create_poll"} {
		toolList = append(toolList, map[string]any{"name": name, "restricted": false})
	}
	gens, e := g.listImageBackends(ctx, me, nil)
	if e != nil {
		return nil, e
	}
	voices, e := g.listTTSBackends(ctx, &chat.User{}, nil) // names only
	if e != nil {
		return nil, e
	}
	speech, e := g.listSTTBackends(ctx, &chat.User{}, nil) // names only
	if e != nil {
		return nil, e
	}
	films, e := g.listVideoBackends(ctx, &chat.User{}, nil) // no addresses
	if e != nil {
		return nil, e
	}
	return map[string]any{"directory_version": version, "test_copy": g.testCopy, "semantic": g.chat.SemanticOn(), "files": map[string]any{"enabled": g.chat.FilesOn()}, "me": me, "users": users, "bots": bots, "models": models, "tools": toolList,
		"speech":         map[string]any{"servers": speech.(map[string]any)["backends"]},
		"videos":         map[string]any{"enabled": g.media != nil, "generators": films.(map[string]any)["backends"]},
		"features":       g.chat.FeatureStates(),
		"apps":           g.appsOn(), // connected apps people may connect (connectors.go)
		"prefs":          g.chat.Prefs(me.ID),
		"memory":         g.memoryBrief(me.ID),
		"docreaders":     g.chat.DocReadersOn(), // scans and pictures can be documents (docreaders.go)
		"doclab":         g.chat.FeatureOn(chat.FeatureDocLab) && g.chat.DocumentsOn(),
		"spending":       g.chat.FeatureOn(chat.FeatureSpending),
		"shares":         g.chat.SharesFor(me),                                                                                                                                                               // network shares this person may import from (netshares.go)
		"documents":      map[string]any{"marks": g.chat.FeatureOn(chat.FeatureDocCloud), "collections": len(g.chat.CollectionsFor(me)), "heic": g.chat.HEICReady(), "files": fileKinds(g.chat.FileKinds())}, // My documents and collections (mydocs.go); kinds of file to share (uploads.go)
		"agents_managed": len(g.chat.AgentsFor(*me)) + map[bool]int{true: 1}[me.IsAdmin && g.apiOn()],                                                                                                        // the Agents screen (agents.go)
		"translation":    map[string]any{"on": g.chat.TranslateOn(), "cloud": g.chat.TranslatorCloud(), "languages": chat.Languages},
		"console":        g.consoleInfo(me),
		"default_tools":  g.chat.DefaultTools(),
		"web":            g.webInfo(ctx),
		"backends":       backends,
		"images":         map[string]any{"enabled": g.media != nil, "generators": gens.(map[string]any)["backends"]},
		"voices":         map[string]any{"enabled": g.media != nil, "servers": voices.(map[string]any)["backends"]}}, nil
}

// listImageBackends: admins get full settings (never passwords); everyone
// else just names and sizes.
func (g *Gateway) listImageBackends(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	res, e := g.call(ctx, "listImageBackends", nil)
	if e != nil || me.IsAdmin {
		return res, e
	}
	list, _ := res.(map[string]any)["backends"].([]map[string]any)
	out := []map[string]any{}
	for _, c := range list {
		// The defaults people's pictures start from (no address or login).
		out = append(out, map[string]any{"name": c["name"], "width": c["width"], "steps": c["steps"], "cfg_scale": c["cfg_scale"],
			"sampler": c["sampler"], "scheduler": c["scheduler"], "hires_fix": c["hires_fix"]})
	}
	return map[string]any{"backends": out}, nil
}

func (g *Gateway) generateImage(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Prompt         string `json:"prompt"`
		NegativePrompt string `json:"negative_prompt"`
		Shape          string `json:"shape"`
		Backend        string `json:"backend"`
		imagegen.Options
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) && !isPublicRoom(&c) {
		return nil, forbidden("Join this room first.")
	}
	return g.call(ctx, "generateImage", chat.ImageParams{
		ConversationID: c.ID, User: chat.Participant{ID: me.ID, Name: me.Label()},
		Prompt: p.Prompt, NegativePrompt: p.NegativePrompt, Shape: p.Shape, Backend: p.Backend, Options: p.Options, Async: true,
	})
}

// imageOptions lists a generator's samplers, schedulers, LoRAs and
// embeddings (names only), for the "More options" of Create a picture.
func (g *Gateway) imageOptions(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Backend string `json:"backend"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	inv, err := g.chat.ImageOptions(ctx, p.Backend)
	if err != nil {
		return map[string]any{"samplers": []string{}, "schedulers": []string{}, "loras": []string{}, "embeddings": []string{}, "error": sentence(err.Error())}, nil
	}
	return map[string]any{"samplers": nonNil(inv.Samplers), "schedulers": nonNil(inv.Schedulers),
		"loras": nonNil(inv.Loras), "embeddings": nonNil(inv.Embeddings)}, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (g *Gateway) updateMe(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		DisplayName string `json:"display_name"`
		chat.Profile
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if strings.TrimSpace(p.DisplayName) == "" {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "Your display name can't be empty.")
	}
	if p.Picture != me.Picture {
		if e := g.checkPicture(p.Picture); e != nil {
			return nil, e
		}
	}
	p.Theme, p.Palette, p.Notify = me.Theme, me.Palette, me.Notify // changed on their own, not by the profile form
	res, e := g.call(ctx, "updateUser", chat.User{ID: me.ID, DisplayName: strings.TrimSpace(p.DisplayName), Profile: p.Profile})
	if e == nil && p.Picture != me.Picture {
		g.dropPicture(ctx, me.Picture)
	}
	return res, e
}

// ---------------------------------------------------------------- bots

func (g *Gateway) canManageBot(me *chat.User, b *chat.Bot) bool {
	return me.IsAdmin || (b.Owner != "" && b.Owner == me.ID)
}

func (g *Gateway) saveBot(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot   chat.Bot `json:"bot"`
		IsNew bool     `json:"is_new"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	existing, err := g.chat.Store().GetBot(ctx, p.Bot.Name)
	switch {
	case err == nil && p.IsNew:
		return nil, mcp.NewError(mcp.CodeInvalidParams, "A bot called %q already exists. Pick another name.", p.Bot.Name)
	case err == nil:
		if !g.canManageBot(me, &existing) {
			return nil, forbidden("Only this bot's creator or an admin can change it.")
		}
		p.Bot.Owner = existing.Owner
	case errors.Is(err, chat.ErrNotFound):
		if !me.IsAdmin && !g.chat.FeatureOn(chat.FeatureUserBots) {
			return nil, forbidden("Only admins can create bots on this server.")
		}
		p.Bot.Owner = me.ID
	default:
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	var old *chat.Bot
	if err == nil {
		old = &existing
	}
	if e := g.checkAccessEdit(ctx, me, &p.Bot, old); e != nil {
		return nil, e
	}
	if added := g.chat.AdminMCPAdded(&p.Bot, old); len(added) > 0 {
		if !me.IsAdmin {
			return nil, forbidden("Only admins can give bots the " + added[0] + " MCP server.")
		}
		if !recentlyAuthenticated(ctx) {
			return nil, reauthError() // its tools can reach other systems: confirm it's really you
		}
	}
	if p.Bot.HasRestrictedTools() && !recentlyAuthenticated(ctx) {
		return nil, reauthError() // a bot that can run server commands: confirm it's really you
	}
	if !me.IsAdmin {
		for _, t := range p.Bot.Tools {
			if chat.IsRestrictedTool(t) {
				return nil, forbidden("Only admins can give bots the " + t + " tool.")
			}
		}
		// Recall across all of a person's conversations: admins only.
		if p.Bot.RecallScope == chat.ScopeUser && existing.RecallScope != chat.ScopeUser {
			return nil, forbidden("Only admins can let a bot recall from all of a person's conversations.")
		}
	}
	if p.Bot.Picture != existing.Picture {
		if e := g.checkPicture(p.Bot.Picture); e != nil {
			return nil, e
		}
	}
	res, e := g.call(ctx, "createBot", p.Bot)
	if e == nil && p.Bot.Picture != existing.Picture {
		g.dropPicture(ctx, existing.Picture)
	}
	return res, e
}

// backendModels lists the models a backend has right now (for Ollama, the
// ones pulled on that machine), for the bot editor's model picker.
func (g *Gateway) backendModels(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Backend string `json:"backend"`
		Fresh   bool   `json:"fresh"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Fresh {
		if g.modelLists.blocked(me.ID) {
			p.Fresh = false // asked a lot: the last answer will do
		} else {
			g.modelLists.fail(me.ID)
		}
	}
	list, err := g.chat.BackendModels(ctx, p.Backend, p.Fresh)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, badParams(sentence(ie.Msg) + ".")
		}
		return map[string]any{"models": []any{}, "error": sentence(err.Error())}, nil
	}
	return map[string]any{"models": list}, nil
}

// draftBot fills in a new bot from a description, for the editor to show.
// Nothing is saved.
func (g *Gateway) draftBot(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	if !me.IsAdmin && !g.chat.FeatureOn(chat.FeatureUserBots) {
		return nil, forbidden("Only admins can create bots on this server.")
	}
	var p chat.BotDraftParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if g.botDrafts.blocked(me.ID) {
		return nil, badParams("That's a lot of bots for one hour; try again later.")
	}
	g.botDrafts.fail(me.ID) // counts toward the hourly limit
	p.UserID = me.ID
	d, err := g.chat.DraftBot(ctx, p)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, badParams(sentence(ie.Msg) + ".")
		}
		return nil, mcp.NewError(mcp.CodeInternal, "Couldn't write the bot: %v", err)
	}
	return d, nil
}

func (g *Gateway) deleteBot(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	b, err := g.chat.Store().GetBot(ctx, p.Name)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That bot doesn't exist.")
	}
	if !g.canManageBot(me, &b) {
		return nil, forbidden("Only this bot's creator or an admin can delete it.")
	}
	res, e := g.call(ctx, "deleteBot", p)
	if e == nil {
		g.dropPicture(ctx, b.Picture)
		g.chat.DropLibrary(ctx, b.Name)
		g.chat.DropBotEvals(ctx, b.Name)
	}
	return res, e
}

// usableBot refuses bots that can run admin-only tools to everyone else.
func (g *Gateway) usableBot(ctx context.Context, me *chat.User, name string) *mcp.Error {
	if me.IsAdmin || name == "" {
		return nil
	}
	b, err := g.chat.Store().GetBot(ctx, name)
	if err != nil {
		return nil // unknown bots fail later with a clearer message
	}
	if b.HasRestrictedTools() {
		return forbidden(b.Label() + " can run commands on the server, so only admins can talk to it.")
	}
	if !g.canUseBot(me, &b) {
		return forbidden(b.Label() + " isn't shared with you.")
	}
	return nil
}

// ---------------------------------------------------------------- conversations

func (g *Gateway) myConversations(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	res, e := g.call(ctx, "listConversations", map[string]any{"user_id": me.ID, "limit": 200})
	if e != nil {
		return nil, e
	}
	mine, err := g.chat.Store().UserArchived(ctx, me.ID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	// directory_version: the page reloads people, bots and settings when it changes.
	// archived: conversation id -> when I archived it; muted: -> until ("" for until unmuted)
	out := map[string]any{"archived": mine, "directory_version": g.chat.DirectoryVersion(), "muted": g.chat.Mutes(me.ID), "private": g.chat.Private(me.ID),
		"activity_unread": g.chat.UnreadActivity(me.ID)}
	for k, v := range res.(map[string]any) {
		out[k] = v
	}
	// Direct chats with bots that aren't shared with them any more drop out.
	if list, ok := out["conversations"].([]chat.Conversation); ok && !me.IsAdmin {
		keep := list[:0:0]
		for i := range list {
			if _, hidden := g.directBotHidden(ctx, me, &list[i]); !hidden {
				keep = append(keep, list[i])
			}
		}
		out["conversations"] = keep
	}
	if list, ok := out["conversations"].([]chat.Conversation); ok {
		out["online"] = g.online(me, list)
	}
	out["console"] = g.chat.ConsoleChats(me.ID)
	out["console_info"] = g.consoleInfo(me)
	return out, nil
}

// archive: "everyone" makes a room read-only for all (its creator or an
// admin); otherwise it moves the conversation to the caller's Archived list.
func (g *Gateway) archive(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Archived       bool   `json:"archived"`
		Everyone       bool   `json:"everyone"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if p.Everyone {
		if c.Kind != chat.ConvRoom || !(me.IsAdmin || g.chat.IsModerator(&c, me.ID)) {
			return nil, forbidden("Only the room's creator, its moderators or an admin can archive it for everyone.")
		}
		return g.call(ctx, "archiveConversation", map[string]any{"conversation_id": c.ID, "archived": p.Archived,
			"user": chat.Participant{ID: me.ID, Name: me.Label()}})
	}
	if !c.IsMember(chat.KindUser, me.ID) {
		return nil, forbidden("Join this room first.")
	}
	return g.call(ctx, "archiveForUser", map[string]any{"user_id": me.ID, "conversation_id": c.ID, "archived": p.Archived})
}

func (g *Gateway) createRoom(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	if !me.IsAdmin && !g.chat.FeatureOn(chat.FeatureUserRooms) {
		return nil, forbidden("Only admins can create rooms on this server.")
	}
	var p struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Visibility  string   `json:"visibility"`
		Bots        []string `json:"bots"`
		Users       []string `json:"users"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	for _, b := range p.Bots {
		if e := g.usableBot(ctx, me, b); e != nil {
			return nil, e
		}
	}
	users := []chat.Participant{{ID: me.ID, Name: me.Label()}}
	if !me.IsAdmin && len(p.Users) > 0 {
		if g.adds.blocked(me.ID) {
			return nil, mcp.NewError(mcp.CodeInvalidParams, "That's a lot of people added for one hour; try again later.")
		}
		for range p.Users {
			g.adds.fail(me.ID)
		}
	}
	for _, id := range p.Users {
		u, err := g.chat.Store().GetUser(ctx, id)
		if err != nil {
			return nil, mcp.NewError(mcp.CodeInvalidParams, "There's no one called %q.", id)
		}
		users = append(users, chat.Participant{ID: u.ID, Name: u.Label()})
	}
	return g.call(ctx, "createConversation", chat.NewConversation{
		Kind: chat.ConvRoom, Visibility: p.Visibility, Title: p.Title, Description: p.Description,
		CreatedBy: me.ID, Users: users, Bots: p.Bots,
	})
}

func (g *Gateway) deleteRoom(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if c.Kind != chat.ConvRoom || !(me.IsAdmin || c.CreatedBy == me.ID) {
		return nil, forbidden("Only the room's creator or an admin can delete it.")
	}
	return g.call(ctx, "deleteConversation", p)
}

// deleteDirect lets either person in a direct conversation delete it, for
// both of them.
func (g *Gateway) deleteDirect(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if c.Kind != chat.ConvDirect {
		return nil, forbidden("Only direct conversations can be deleted this way.")
	}
	return g.call(ctx, "deleteConversation", p)
}

func (g *Gateway) openDirect(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	other := chat.Participant{Kind: p.Kind, ID: p.ID}
	if p.Kind == chat.KindBot {
		if e := g.usableBot(ctx, me, p.ID); e != nil {
			return nil, e
		}
	}
	if p.Kind == chat.KindUser {
		u, err := g.chat.Store().GetUser(ctx, p.ID)
		if err != nil {
			return nil, mcp.NewError(mcp.CodeInvalidParams, "There's no one called %q.", p.ID)
		}
		other.Name = u.Label()
	}
	return g.call(ctx, "openDirect", map[string]any{
		"a": chat.Participant{Kind: chat.KindUser, ID: me.ID, Name: me.Label()}, "b": other,
	})
}

func (g *Gateway) getConversation(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	return c, nil
}

func (g *Gateway) getMessages(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		BeforeSeq      int64  `json:"before_seq"`
		AfterSeq       int64  `json:"after_seq"`
		Limit          int    `json:"limit"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.readable(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	return g.call(ctx, "getMessages", map[string]any{
		"conversation_id": p.ConversationID, "before_seq": p.BeforeSeq, "after_seq": p.AfterSeq,
		"limit": p.Limit, "include_tools": true,
	})
}

// listImages: every picture in a conversation the caller can read.
func (g *Gateway) listImages(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.readable(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	return g.call(ctx, "listImages", p)
}

// photoDescription: what a vision model saw in a shared photo ("" if nothing yet).
func (g *Gateway) photoDescription(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		ImageID        string `json:"image_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.readable(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	return map[string]string{"description": g.chat.PhotoDescription(p.ConversationID, p.ImageID)}, nil
}

func (g *Gateway) searchMessages(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Query          string    `json:"query"`
		ConversationID string    `json:"conversation_id"`
		From           string    `json:"from"` // user:ID or bot:NAME
		After          time.Time `json:"after"`
		Before         time.Time `json:"before"`
		HasFile        bool      `json:"has_file"`
		Threads        string    `json:"threads"` // only, none
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	q := chat.SearchQuery{Query: p.Query, Limit: 30, By: chat.KindUser + ":" + me.ID, Filter: chat.SearchFilter{After: p.After, Before: p.Before, HasFile: p.HasFile}}
	if p.From != "" {
		kind, id, ok := strings.Cut(p.From, ":")
		if !ok || (kind != chat.KindUser && kind != chat.KindBot) || id == "" {
			return nil, badParams("Choose whose messages to look for.")
		}
		q.Filter.FromKind, q.Filter.FromID = kind, id
	}
	switch p.Threads {
	case "", "only", "none":
		q.Filter.Threads = p.Threads
	default:
		return nil, badParams("threads is only or none.")
	}
	if strings.TrimSpace(p.Query) == "" && !q.Filter.Active() {
		return nil, badParams("Type something to look for, or choose a filter.")
	}
	if p.ConversationID != "" {
		if _, e := g.readable(ctx, me, p.ConversationID); e != nil {
			return nil, e
		}
		q.ConversationID = p.ConversationID
	} else {
		q.ParticipantKind, q.ParticipantID = chat.KindUser, me.ID
	}
	hits, err := g.chat.SearchMessages(ctx, q)
	if e := inputOrInternal(err); e != nil {
		return nil, e
	}
	if hits == nil {
		hits = []chat.Message{}
	}
	return map[string]any{"query": p.Query, "messages": hits}, nil
}

type convParams struct {
	ConversationID string `json:"conversation_id"`
	UserID         string `json:"user_id"`
	Bot            string `json:"bot"`
	Content        string `json:"content"`
	ReplyTo        string `json:"reply_to"`
	Thread         string `json:"thread"`
}

func (g *Gateway) join(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !isPublicRoom(&c) && !c.IsMember(chat.KindUser, me.ID) {
		return nil, forbidden("This room is private. Ask a member to invite you.")
	}
	return g.call(ctx, "addParticipant", map[string]any{
		"conversation_id": c.ID, "user": chat.Participant{ID: me.ID, Name: me.Label()}, "by": me.ID,
	})
}

func (g *Gateway) invite(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if c.Kind == chat.ConvDirect {
		return nil, forbidden("Direct conversations are just the two of you. Start a room to bring more people in.")
	}
	if p.UserID != "" && g.chat.Removed(c.ID, p.UserID) && !g.canModerate(me, &c) {
		return nil, forbidden("They were removed from this room: only its creator, moderators or an admin can invite them back.")
	}
	params := map[string]any{"conversation_id": c.ID, "by": me.ID}
	switch {
	case p.Bot != "":
		if e := g.usableBot(ctx, me, p.Bot); e != nil {
			return nil, e
		}
		params["bot"] = p.Bot
	case p.UserID != "":
		if !me.IsAdmin && g.adds.blocked(me.ID) {
			return nil, mcp.NewError(mcp.CodeInvalidParams, "That's a lot of people added for one hour; try again later.")
		}
		g.adds.fail(me.ID)
		u, err := g.chat.Store().GetUser(ctx, p.UserID)
		if err != nil {
			return nil, mcp.NewError(mcp.CodeInvalidParams, "There's no one called %q.", p.UserID)
		}
		params["user"] = chat.Participant{ID: u.ID, Name: u.Label()}
	default:
		return nil, mcp.NewError(mcp.CodeInvalidParams, "Choose someone to invite.")
	}
	return g.call(ctx, "addParticipant", params)
}

func (g *Gateway) leave(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.membership(ctx, me, p.ConversationID); e != nil {
		return nil, e
	}
	return g.call(ctx, "leaveConversation", map[string]any{"conversation_id": p.ConversationID, "user_id": me.ID, "by": me.ID})
}

func (g *Gateway) removeBot(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if c.Kind == chat.ConvDirect {
		return nil, forbidden("You can't remove someone from a direct conversation.")
	}
	// The room's creator, the bot's maker or an admin (audit L6).
	if !me.IsAdmin && !g.chat.IsModerator(&c, me.ID) {
		if b, err := g.chat.Store().GetBot(ctx, p.Bot); err != nil || !g.canManageBot(me, &b) {
			return nil, forbidden("Only the room's creator or moderators, the bot's maker or an admin can remove it.")
		}
	}
	return g.call(ctx, "leaveConversation", map[string]any{"conversation_id": c.ID, "bot": p.Bot, "by": me.ID})
}

func (g *Gateway) send(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindUser, me.ID) && !isPublicRoom(&c) {
		return nil, forbidden("Join this room first.")
	}
	if name, hidden := g.directBotHidden(ctx, me, &c); hidden {
		return nil, forbidden(name + " isn't shared with you any more.")
	}
	ctx = g.withBotFilter(ctx, me)
	params := map[string]any{
		"conversation_id": c.ID, "content": p.Content, "async": true,
		"user": chat.Participant{ID: me.ID, Name: me.Label()},
	}
	if p.Bot != "" {
		if !c.IsMember(chat.KindBot, p.Bot) {
			return nil, mcp.NewError(mcp.CodeInvalidParams, "That bot isn't in this conversation.")
		}
		params["bot"] = p.Bot
	}
	if p.ReplyTo != "" {
		params["reply_to"] = p.ReplyTo
	}
	if p.Thread != "" {
		params["thread"] = p.Thread
	}
	res, e := g.call(ctx, "sendMessage", params)
	if e == nil {
		g.unarchiveForMe(ctx, me, c.ID)
	}
	return res, e
}

// unarchiveForMe: posting in a conversation you archived brings it back.
func (g *Gateway) unarchiveForMe(ctx context.Context, me *chat.User, convID string) {
	if mine, err := g.chat.Store().UserArchived(ctx, me.ID); err == nil {
		if _, ok := mine[convID]; ok {
			_ = g.chat.SetArchivedForMe(ctx, me.ID, convID, false)
		}
	}
}

func (g *Gateway) botTurn(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p convParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.membership(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	if !c.IsMember(chat.KindBot, p.Bot) {
		return nil, mcp.NewError(mcp.CodeInvalidParams, "That bot isn't in this conversation.")
	}
	if e := g.usableBot(ctx, me, p.Bot); e != nil {
		return nil, e
	}
	return g.call(ctx, "botTurn", map[string]any{"conversation_id": c.ID, "bot": p.Bot})
}

// webInfo tells the bot editor whether web search is available.
func (g *Gateway) webInfo(ctx context.Context) map[string]any {
	c, ok := g.chat.WebSearchConfig(ctx)
	return map[string]any{"ready": ok, "pages": ok && c.Pages}
}
