package web

// /lounge/mcp: the Lounge as an MCP server for agents (Hermes and any other
// MCP client), with a personal API token (apiaccess.go). Streamable HTTP:
// JSON-RPC requests by POST, JSON answers; no server-sent stream (GET is
// refused, which the protocol allows). The tools act as the token's owner,
// through the same methods the browser uses.
//
// Hermes (~/.hermes/config.yaml):
//
//	mcp_servers:
//	  lounge:
//	    url: "https://lounge.example.com/lounge/mcp"
//	    headers:
//	      Authorization: "Bearer lng_…"

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/llm"
	"mcpserver/internal/mcp"
)

const mcpProtocol = "2025-06-18"

type agentTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	scope       string
	run         func(g *Gateway, r *http.Request, c *apiCaller, args json.RawMessage) (any, *mcp.Error)
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

var agentTools = []agentTool{
	{Name: "whoami", Title: "Who am I", Description: "Your Lounge account, and what this token may do.", InputSchema: obj(map[string]any{}), run: toolWhoami},
	{Name: "list_conversations", Title: "List conversations", scope: chat.ScopeRead,
		Description: "Your conversations (rooms and direct chats), most recently active first, with who's in each.",
		InputSchema: obj(map[string]any{"include_archived": map[string]any{"type": "boolean", "description": "Also list conversations you archived."}}), run: toolListConversations},
	{Name: "read_messages", Title: "Read messages", scope: chat.ScopeRead,
		Description: "Messages in a conversation, oldest first. Without before_seq/after_seq: the latest ones. Use after_seq to get only newer messages.",
		InputSchema: obj(map[string]any{"conversation_id": strProp("The conversation's id (from list_conversations)."), "limit": intProp("How many (1-100, default 30)."),
			"before_seq": intProp("Only messages before this seq (paging back)."), "after_seq": intProp("Only messages after this seq (what's new).")}, "conversation_id"), run: toolReadMessages},
	{Name: "search_messages", Title: "Search messages", scope: chat.ScopeRead,
		Description: "Search the messages you can see, by words (and by meaning, when the server has it on).",
		InputSchema: obj(map[string]any{"query": strProp("What to look for."), "conversation_id": strProp("Only in this conversation (optional).")}, "query"), run: toolSearch},
	{Name: "send_message", Title: "Send a message", scope: chat.ScopePost,
		Description: "Post a message as you. In a room, @mention a bot (@name) or a person to address them; bots in the conversation reply on their own (read_messages after_seq to see replies, or use ask_bot to wait for one).",
		InputSchema: obj(map[string]any{"conversation_id": strProp("Where to post."), "text": strProp("The message (Markdown)."),
			"reply_to": strProp("Id of a message this replies to (optional)."), "thread": strProp("Id of the thread's first message, to post in a thread (optional).")}, "conversation_id", "text"), run: toolSend},
	{Name: "ask_bot", Title: "Ask a bot", scope: chat.ScopeBots,
		Description: "Ask one of the Lounge's bots something and get its answer, with its instructions, skills, library and web search. Without conversation_id nothing is posted; with one, the question is posted there and the bot's reply is waited for.",
		InputSchema: obj(map[string]any{"bot": strProp("The bot's name (from list_bots)."), "message": strProp("What to ask."),
			"conversation_id": strProp("Post in this conversation (the bot must be in it) instead of asking privately (optional)."),
			"timeout_seconds": intProp("How long to wait for the reply in a conversation (10-300, default 120).")}, "bot", "message"), run: toolAskBot},
	{Name: "wait_for_mentions", Title: "Wait for mentions", scope: chat.ScopeRead,
		Description: "New @mentions of you, replies to your messages and replies in your threads. Returns at once if there are any newer than `since`, otherwise waits up to timeout_seconds. Pass the returned cursor as `since` next time.",
		InputSchema: obj(map[string]any{"since": strProp("The cursor from the last call (empty: the last 20 entries)."), "timeout_seconds": intProp("How long to wait (0-60, default 30).")}), run: toolWaitMentions},
	{Name: "create_room", Title: "Create a room", scope: chat.ScopePost,
		Description: "Make a room, with bots and people in it.",
		InputSchema: obj(map[string]any{"title": strProp("The room's name."), "description": strProp("What it's for (optional)."),
			"visibility": map[string]any{"type": "string", "enum": []string{"private", "public"}, "description": "private (default): only those invited; public: anyone can find and join it."},
			"bots":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Bot names to add."},
			"users":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Usernames to add."}}, "title"), run: toolCreateRoom},
	{Name: "open_direct", Title: "Open a direct chat", scope: chat.ScopePost,
		Description: "Open (or find) your direct conversation with a person or a bot.",
		InputSchema: obj(map[string]any{"user": strProp("A username (or leave empty)."), "bot": strProp("A bot name (or leave empty).")}), run: toolOpenDirect},
	{Name: "list_bots", Title: "List bots", scope: chat.ScopeRead, Description: "The bots you can talk to, with what each is for.", InputSchema: obj(map[string]any{}), run: toolListBots},
}

// handleAgentMCP serves /lounge/mcp.
func (g *Gateway) handleAgentMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST JSON-RPC requests here (MCP Streamable HTTP, no server-sent stream)."})
		return
	}
	c, ok := g.apiAuth(w, r)
	if !ok {
		return
	}
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		writeJSON(w, http.StatusBadRequest, mcp.Response{JSONRPC: mcp.JSONRPCVersion, Error: mcp.NewError(mcp.CodeParseError, "invalid JSON")})
		return
	}
	if t := strings.TrimSpace(string(raw)); strings.HasPrefix(t, "[") { // a batch
		var reqs []mcp.Request
		if err := json.Unmarshal(raw, &reqs); err != nil {
			writeJSON(w, http.StatusBadRequest, mcp.Response{JSONRPC: mcp.JSONRPCVersion, Error: mcp.NewError(mcp.CodeParseError, "invalid batch")})
			return
		}
		var out []*mcp.Response
		for _, req := range reqs {
			if resp := g.agentDispatch(r, c, req); resp != nil {
				out = append(out, resp)
			}
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	var req mcp.Request
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, mcp.Response{JSONRPC: mcp.JSONRPCVersion, Error: mcp.NewError(mcp.CodeInvalidRequest, "invalid request")})
		return
	}
	resp := g.agentDispatch(r, c, req)
	if resp == nil { // a notification
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (g *Gateway) agentDispatch(r *http.Request, c *apiCaller, req mcp.Request) *mcp.Response {
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return nil // notifications (initialized, cancelled…): nothing to say
	}
	resp := &mcp.Response{JSONRPC: mcp.JSONRPCVersion, ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := mcpProtocol
		if p.ProtocolVersion != "" && p.ProtocolVersion <= mcpProtocol {
			version = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "lounge", "title": "Lounge", "version": g.version},
			"instructions": "You're connected to the Lounge, a chat server with rooms, people and AI bots, as " + c.user.Label() + " (@" + c.user.ID + "). " +
				"Use list_conversations and read_messages to catch up, send_message to post (as that account), wait_for_mentions to hear when someone addresses you, and ask_bot to use the Lounge's bots. Be a good member: post only what's useful.",
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		list := []agentTool{}
		for _, t := range agentTools {
			if t.scope == "" || c.token.Can(t.scope) {
				list = append(list, t)
			}
		}
		resp.Result = map[string]any{"tools": list}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = mcp.NewError(mcp.CodeInvalidParams, "invalid params")
			break
		}
		var tool *agentTool
		for i := range agentTools {
			if agentTools[i].Name == p.Name {
				tool = &agentTools[i]
			}
		}
		if tool == nil {
			resp.Error = mcp.NewError(mcp.CodeInvalidParams, "unknown tool %s", p.Name)
			break
		}
		if tool.scope != "" && !c.token.Can(tool.scope) {
			resp.Result = toolResult(nil, fmt.Sprintf("This token isn't allowed to %s (it needs the %q permission).", tool.Title, tool.scope))
			break
		}
		if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
			p.Arguments = json.RawMessage(`{}`)
		}
		out, e := tool.run(g, r, c, p.Arguments)
		var where struct {
			Conv string `json:"conversation_id"`
		}
		_ = json.Unmarshal(p.Arguments, &where)
		g.agentNote(r, c, p.Name, where.Conv, e) // an agent's log (agents.go)
		if e != nil {
			resp.Result = toolResult(nil, e.Message)
		} else {
			resp.Result = toolResult(out, "")
		}
	default:
		resp.Error = mcp.NewError(mcp.CodeMethodNotFound, "unknown method %s", req.Method)
	}
	return resp
}

func toolResult(out any, errText string) map[string]any {
	if errText != "" {
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": errText}}, "isError": true}
	}
	data, _ := json.MarshalIndent(out, "", " ")
	res := map[string]any{"content": []any{map[string]any{"type": "text", "text": string(data)}}}
	if _, ok := out.(map[string]any); ok {
		res["structuredContent"] = out
	}
	return res
}

func args[T any](raw json.RawMessage) (T, *mcp.Error) {
	var v T
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&v); err != nil {
		return v, mcp.NewError(mcp.CodeInvalidParams, "invalid arguments: %v", err)
	}
	return v, nil
}

// ---------------------------------------------------------------- views

// agentMessage: a message as agents see it.
func agentMessage(m chat.Message) map[string]any {
	out := map[string]any{"id": m.ID, "seq": m.Seq, "conversation_id": m.ConversationID, "at": m.CreatedAt,
		"from": map[string]any{"kind": m.AuthorKind, "id": m.AuthorID, "name": firstOf(m.AuthorName, m.AuthorID)}}
	if m.Kind != chat.MsgMessage {
		out["kind"] = m.Kind // event
	}
	text := m.Content
	if m.Data["e2e"] != nil {
		text = "[encrypted: only readable in the Lounge with the conversation's key]"
	}
	out["text"] = text
	for _, k := range []string{"thread", "reply_to"} {
		if v, ok := m.Data[k].(string); ok && v != "" {
			out[k] = v
		}
	}
	var att []string
	for _, k := range []string{"images", "docs", "files"} {
		if list, ok := m.Data[k].([]any); ok {
			for _, it := range list {
				if mm, ok := it.(map[string]any); ok {
					att = append(att, fmt.Sprint(firstOf(fmt.Sprint(mm["name"]), fmt.Sprint(mm["prompt"]), k)))
				}
			}
		}
	}
	if len(att) > 0 {
		out["attachments"] = att
	}
	return out
}

func firstOf(xs ...string) string {
	for _, x := range xs {
		if x != "" && x != "<nil>" {
			return x
		}
	}
	return ""
}

func decodeMessages(raw json.RawMessage) []chat.Message {
	var res struct {
		Messages []chat.Message `json:"messages"`
	}
	_ = json.Unmarshal(raw, &res)
	return res.Messages
}

// ---------------------------------------------------------------- tools

func toolWhoami(g *Gateway, r *http.Request, c *apiCaller, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"id": c.user.ID, "name": c.user.Label(), "admin": c.user.IsAdmin, "agent": g.chat.IsAgent(c.user.ID),
		"token": c.token.Name, "scopes": c.token.Scopes, "expires_at": c.token.ExpiresAt}, nil
}

func toolListConversations(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		IncludeArchived bool `json:"include_archived"`
	}](raw)
	if e != nil {
		return nil, e
	}
	res, e := g.callAs(r, c, "myConversations", map[string]any{})
	if e != nil {
		return nil, e
	}
	var got struct {
		Conversations []chat.Conversation `json:"conversations"`
		Archived      map[string]any      `json:"archived"`
	}
	_ = json.Unmarshal(res, &got)
	out := []map[string]any{}
	for _, cv := range got.Conversations {
		_, archived := got.Archived[cv.ID]
		if archived && !p.IncludeArchived {
			continue
		}
		var who []map[string]string
		for _, pt := range cv.Participants {
			if pt.Kind == chat.KindUser && pt.ID == c.user.ID {
				continue
			}
			who = append(who, map[string]string{"kind": pt.Kind, "id": pt.ID, "name": firstOf(pt.Name, pt.ID)})
		}
		v := map[string]any{"id": cv.ID, "kind": cv.Kind, "title": cv.Title, "others": who, "updated_at": cv.UpdatedAt}
		if cv.Description != "" {
			v["description"] = cv.Description
		}
		if archived {
			v["archived"] = true
		}
		out = append(out, v)
	}
	return map[string]any{"conversations": out}, nil
}

func toolReadMessages(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		ConversationID string `json:"conversation_id"`
		Limit          int    `json:"limit"`
		BeforeSeq      int64  `json:"before_seq"`
		AfterSeq       int64  `json:"after_seq"`
	}](raw)
	if e != nil {
		return nil, e
	}
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 30
	}
	q := map[string]any{"conversation_id": p.ConversationID, "limit": p.Limit}
	if p.BeforeSeq > 0 {
		q["before_seq"] = p.BeforeSeq
	}
	if p.AfterSeq > 0 {
		q["after_seq"] = p.AfterSeq
	}
	res, e := g.callAs(r, c, "getMessages", q)
	if e != nil {
		return nil, e
	}
	msgs := decodeMessages(res)
	out := []map[string]any{}
	for _, m := range msgs {
		if m.Kind == chat.MsgMessage || m.Kind == chat.MsgEvent {
			out = append(out, agentMessage(m))
		}
	}
	if p.AfterSeq > 0 && len(out) > p.Limit { // after_seq pages forward from the start
		out = out[:p.Limit]
	}
	v := map[string]any{"conversation_id": p.ConversationID, "messages": out}
	if len(msgs) > 0 {
		v["latest_seq"] = msgs[len(msgs)-1].Seq
	}
	return v, nil
}

func toolSearch(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		Query          string `json:"query"`
		ConversationID string `json:"conversation_id"`
	}](raw)
	if e != nil {
		return nil, e
	}
	res, e := g.callAs(r, c, "searchMessages", map[string]any{"query": p.Query, "conversation_id": p.ConversationID})
	if e != nil {
		return nil, e
	}
	out := []map[string]any{}
	for _, m := range decodeMessages(res) {
		out = append(out, agentMessage(m))
	}
	return map[string]any{"query": p.Query, "messages": out}, nil
}

func toolSend(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		ConversationID string `json:"conversation_id"`
		Text           string `json:"text"`
		ReplyTo        string `json:"reply_to"`
		Thread         string `json:"thread"`
	}](raw)
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(p.Text) == "" {
		return nil, badParams("The message is empty.")
	}
	res, e := g.callAs(r, c, "send", map[string]any{"conversation_id": p.ConversationID, "content": p.Text, "reply_to": p.ReplyTo, "thread": p.Thread})
	if e != nil {
		return nil, e
	}
	var got struct {
		Message chat.Message   `json:"message"`
		Held    map[string]any `json:"held"`
	}
	_ = json.Unmarshal(res, &got)
	if got.Held != nil { // waiting for a person's approval (agents.go)
		return map[string]any{"held": got.Held}, nil
	}
	return map[string]any{"sent": agentMessage(got.Message)}, nil
}

func toolAskBot(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		Bot            string `json:"bot"`
		Message        string `json:"message"`
		ConversationID string `json:"conversation_id"`
		Timeout        int    `json:"timeout_seconds"`
	}](raw)
	if e != nil {
		return nil, e
	}
	bot := strings.TrimPrefix(strings.TrimSpace(p.Bot), "@")
	if strings.TrimSpace(p.Message) == "" || bot == "" {
		return nil, badParams("Say which bot, and what to ask it.")
	}
	if err := g.chat.UseAgentAllowance(r.Context(), c.user.ID, "question"); err != nil { // an agent's limits (agents.go)
		return nil, mcp.NewError(codeTooMany, "%s", err.Error())
	}
	if p.ConversationID == "" { // privately: nothing is posted
		if g.limitHit(c.user, "send") {
			return nil, mcp.NewError(codeTooMany, "That's a lot in a short time. Wait a moment and try again.")
		}
		res, err := g.chat.Complete(chat.WithReuse(g.apiContext(r, c), "key:"+c.token.ID), chat.CompleteRequest{User: *c.user, Bot: bot, Key: c.token.ID,
			Messages: []llm.ChatMessage{{Role: llm.RoleUser, Content: p.Message}}})
		g.chat.AddAgentTokens(r.Context(), c.user.ID, res.InputTokens+res.OutputTokens)
		if err != nil {
			return nil, inputOrInternal(err)
		}
		out := map[string]any{"bot": bot, "reply": res.Text}
		if len(res.SearchQueries) > 0 {
			out["searched"] = res.SearchQueries
		}
		if res.SourceCheck != nil && (len(res.SourceCheck.Refs) > 0 || len(res.SourceCheck.Quotes) > 0) {
			out["source_check"] = res.SourceCheck
		}
		return out, nil
	}
	// In a conversation: post it to that bot, and wait for its reply.
	if p.Timeout < 10 || p.Timeout > 300 {
		p.Timeout = 120
	}
	sent, e := g.callAs(r, c, "send", map[string]any{"conversation_id": p.ConversationID, "content": p.Message, "bot": bot})
	if e != nil {
		return nil, e
	}
	var got struct {
		Message chat.Message   `json:"message"`
		Held    map[string]any `json:"held"`
	}
	_ = json.Unmarshal(sent, &got)
	if got.Held != nil { // waiting for approval: no reply to wait for yet
		return map[string]any{"bot": bot, "held": got.Held, "reply": nil}, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(p.Timeout)*time.Second)
	defer cancel()
	after := got.Message.Seq
	for {
		msgs, err := g.chat.Store().ListMessages(ctx, p.ConversationID, chat.MessageQuery{AfterSeq: after, Limit: 50})
		if err == nil {
			for _, m := range msgs {
				if m.Kind == chat.MsgMessage && m.AuthorKind == chat.KindBot && m.AuthorID == bot {
					return map[string]any{"bot": bot, "asked": agentMessage(got.Message), "reply": agentMessage(m)}, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return map[string]any{"bot": bot, "asked": agentMessage(got.Message), "reply": nil,
				"note": "No reply yet: it may still be writing. Use read_messages with after_seq to check later."}, nil
		case <-time.After(700 * time.Millisecond):
		}
	}
}

func toolWaitMentions(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		Since   string `json:"since"`
		Timeout *int   `json:"timeout_seconds"`
	}](raw)
	if e != nil {
		return nil, e
	}
	wait := 30
	if p.Timeout != nil {
		wait = max(0, min(*p.Timeout, 60))
	}
	var since time.Time
	if p.Since != "" {
		t, err := time.Parse(time.RFC3339Nano, p.Since)
		if err != nil {
			return nil, badParams("since must be a cursor from an earlier call.")
		}
		since = t
	}
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	for {
		items := g.agentMentions(r, c, since)
		if len(items) > 0 || !time.Now().Before(deadline) {
			cursor := since
			for _, it := range items {
				if at, _ := it["at"].(time.Time); at.After(cursor) {
					cursor = at
				}
			}
			if cursor.IsZero() {
				cursor = time.Now().UTC()
			}
			return map[string]any{"items": items, "cursor": cursor.Format(time.RFC3339Nano)}, nil
		}
		select {
		case <-r.Context().Done():
			return nil, mcp.NewError(mcp.CodeInternal, "cancelled")
		case <-time.After(time.Second):
		}
	}
}

// agentMentions: activity entries after since, with the messages they're about.
func (g *Gateway) agentMentions(r *http.Request, c *apiCaller, since time.Time) []map[string]any {
	res, e := g.callAs(r, c, "myActivity", map[string]any{})
	if e != nil {
		return nil
	}
	var got struct {
		Items []chat.Activity `json:"items"`
	}
	_ = json.Unmarshal(res, &got)
	out := []map[string]any{}
	for i := len(got.Items) - 1; i >= 0; i-- { // oldest first
		a := got.Items[i]
		if !a.At.After(since) {
			continue
		}
		if since.IsZero() && len(got.Items)-i > 20 {
			continue
		}
		v := map[string]any{"kind": a.Kind, "conversation_id": a.ConversationID, "message_id": a.MessageID, "at": a.At,
			"from": map[string]string{"kind": a.ByKind, "id": a.ByID, "name": a.ByName}}
		if a.Thread != "" {
			v["thread"] = a.Thread
		}
		if a.Emoji != "" {
			v["emoji"] = a.Emoji
		}
		if m, err := g.chat.Store().GetMessage(r.Context(), a.ConversationID, a.MessageID); err == nil {
			v["message"] = agentMessage(m)
		} else if a.Excerpt != "" {
			v["excerpt"] = a.Excerpt
		}
		out = append(out, v)
	}
	return out
}

func toolCreateRoom(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Visibility  string   `json:"visibility"`
		Bots        []string `json:"bots"`
		Users       []string `json:"users"`
	}](raw)
	if e != nil {
		return nil, e
	}
	if p.Visibility == "" {
		p.Visibility = "private"
	}
	res, e := g.callAs(r, c, "createRoom", p)
	if e != nil {
		return nil, e
	}
	var got chat.Conversation
	if json.Unmarshal(res, &got) != nil || got.ID == "" {
		var wrap struct {
			Conversation chat.Conversation `json:"conversation"`
		}
		_ = json.Unmarshal(res, &wrap)
		got = wrap.Conversation
	}
	return map[string]any{"conversation_id": got.ID, "title": got.Title, "visibility": got.Visibility}, nil
}

func toolOpenDirect(g *Gateway, r *http.Request, c *apiCaller, raw json.RawMessage) (any, *mcp.Error) {
	p, e := args[struct {
		User string `json:"user"`
		Bot  string `json:"bot"`
	}](raw)
	if e != nil {
		return nil, e
	}
	q := map[string]any{"kind": chat.KindUser, "id": strings.TrimPrefix(p.User, "@")}
	if p.Bot != "" {
		q = map[string]any{"kind": chat.KindBot, "id": strings.TrimPrefix(p.Bot, "@")}
	}
	res, e := g.callAs(r, c, "openDirect", q)
	if e != nil {
		return nil, e
	}
	var got chat.Conversation
	if json.Unmarshal(res, &got) != nil || got.ID == "" {
		var wrap struct {
			Conversation chat.Conversation `json:"conversation"`
		}
		_ = json.Unmarshal(res, &wrap)
		got = wrap.Conversation
	}
	return map[string]any{"conversation_id": got.ID}, nil
}

func toolListBots(g *Gateway, r *http.Request, c *apiCaller, _ json.RawMessage) (any, *mcp.Error) {
	res, e := g.callAs(r, c, "listBots", map[string]any{})
	if e != nil {
		return nil, e
	}
	var got struct {
		Bots []chat.Bot `json:"bots"`
	}
	_ = json.Unmarshal(res, &got)
	out := []map[string]any{}
	for _, b := range got.Bots {
		v := map[string]any{"name": b.Name, "display_name": b.Label()}
		if b.Bio != "" {
			v["about"] = b.Bio
		}
		if b.WebSearch != "" && b.WebSearch != chat.WebOff {
			v["web_search"] = b.WebSearch
		}
		out = append(out, v)
	}
	return map[string]any{"bots": out}, nil
}
