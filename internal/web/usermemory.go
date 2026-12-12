package web

// Your memory (chat/usermemory.go): what bots know about you in every one of
// your private chats. Each person only ever sees and changes their own.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["myMemory"] = (*Gateway).myMemory
	methods["saveMemoryItem"] = (*Gateway).saveMemoryItem
	methods["deleteMemoryItem"] = (*Gateway).deleteMemoryItem
	methods["approveMemory"] = (*Gateway).approveMemory
	methods["saveMemorySettings"] = (*Gateway).saveMemorySettings
	methods["saveMemoryProject"] = (*Gateway).saveMemoryProject
	methods["deleteMemoryProject"] = (*Gateway).deleteMemoryProject
	methods["setChatProject"] = (*Gateway).setChatProject
	methods["importMemory"] = (*Gateway).importMemory
	methods["previewMemoryImport"] = (*Gateway).previewMemoryImport
	methods["exportMemory"] = (*Gateway).exportMemory
	for _, m := range []string{"saveMemoryItem", "deleteMemoryItem", "approveMemory", "saveMemoryProject", "deleteMemoryProject", "setChatProject"} {
		setLimit(m, 300, time.Hour)
	}
	setLimit("importMemory", 20, time.Hour)
	setLimit("previewMemoryImport", 30, time.Hour)
	setLimit("saveMemorySettings", 60, time.Hour)
}

// memoryBrief is what the app needs everywhere: projects, which chat is in
// which, and how many suggestions wait.
func (g *Gateway) memoryBrief(userID string) map[string]any {
	m := g.chat.UserMemoryOf(userID)
	chats := m.Chats
	if chats == nil {
		chats = map[string]string{}
	}
	return map[string]any{"on": g.chat.FeatureOn(chat.FeatureUserMemory), "projects": m.Projects, "chats": chats, "pending": len(m.Pending), "off": m.Off}
}

func (g *Gateway) memoryReply(m chat.UserMemory) map[string]any {
	if m.Chats == nil {
		m.Chats = map[string]string{}
	}
	return map[string]any{"memory": m, "on": g.chat.FeatureOn(chat.FeatureUserMemory)}
}

func (g *Gateway) myMemory(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return g.memoryReply(g.chat.UserMemoryOf(me.ID)), nil
}

// memoryWritable: adding needs the feature on; looking, downloading and
// deleting never do (it's the person's data).
func (g *Gateway) memoryWritable() *mcp.Error {
	if !g.chat.FeatureOn(chat.FeatureUserMemory) {
		return inputOrInternal(&chat.InputError{Msg: "memory is turned off on this server"})
	}
	return nil
}

func (g *Gateway) saveMemoryItem(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct{ ID, Text, Project string }
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := g.memoryWritable(); e != nil {
		return nil, e
	}
	m, err := g.chat.SaveMemoryItem(ctx, me.ID, p.ID, p.Text, p.Project)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.memoryReply(m), nil
}

func (g *Gateway) deleteMemoryItem(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct{ ID string }
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	m, err := g.chat.DeleteMemoryItem(ctx, me.ID, p.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.memoryReply(m), nil
}

func (g *Gateway) approveMemory(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct{ ID, Text, Project string }
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := g.memoryWritable(); e != nil {
		return nil, e
	}
	m, err := g.chat.ApproveMemory(ctx, me.ID, p.ID, p.Text, p.Project)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.memoryReply(m), nil
}

func (g *Gateway) saveMemorySettings(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct{ Cloud, Off bool }
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	m, err := g.chat.SaveMemorySettings(ctx, me.ID, p.Cloud, p.Off)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.memoryReply(m), nil
}

func (g *Gateway) saveMemoryProject(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct{ Old, Name string }
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	m, err := g.chat.RenameMemoryProject(ctx, me.ID, p.Old, p.Name)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.memoryReply(m), nil
}

func (g *Gateway) deleteMemoryProject(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct{ Name string }
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	m, err := g.chat.DeleteMemoryProject(ctx, me.ID, p.Name)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.memoryReply(m), nil
}

func (g *Gateway) setChatProject(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ConversationID string `json:"conversation_id"`
		Project        string `json:"project"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, e := g.readable(ctx, me, p.ConversationID)
	if e != nil {
		return nil, e
	}
	m, err := g.chat.SetChatProject(ctx, me.ID, c.ID, p.Project)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return g.memoryReply(m), nil
}

// previewMemoryImport reads an uploaded memory file (a memory.md, or a
// claude.ai memory export .zip) and says what it would add. Nothing is saved.
func (g *Gateway) previewMemoryImport(_ context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Name string `json:"name"`
		Data string `json:"data"` // base64
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := g.memoryWritable(); e != nil {
		return nil, e
	}
	if len(p.Data) > base64.StdEncoding.EncodedLen(512<<10)+8 {
		return nil, badParams("that file is too big (up to 512 KB)")
	}
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		return nil, badParams("couldn't read that file")
	}
	prev, err := g.chat.PreviewMemoryImport(me.ID, p.Name, data)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return prev, nil
}

// importMemory saves the notes picked from a preview ("notes"), or reads a
// memory.md straight in ("markdown", for programs).
func (g *Gateway) importMemory(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Markdown string            `json:"markdown"`
		Notes    []chat.ImportNote `json:"notes"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := g.memoryWritable(); e != nil {
		return nil, e
	}
	var m chat.UserMemory
	var n int
	var err error
	if p.Notes != nil {
		m, n, err = g.chat.ImportMemoryNotes(ctx, me.ID, p.Notes)
	} else {
		m, n, err = g.chat.ImportMemory(ctx, me.ID, p.Markdown)
	}
	if err != nil {
		return nil, inputOrInternal(err)
	}
	out := g.memoryReply(m)
	out["added"] = n
	return out, nil
}

func (g *Gateway) exportMemory(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"markdown": g.chat.UserMemoryOf(me.ID).Markdown(me.Label())}, nil
}
