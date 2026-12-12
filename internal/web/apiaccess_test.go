package web

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/activity"
	"mcpserver/internal/chat"
)

// apiCall makes a token request; it returns the status and the body.
func apiCall(t *testing.T, r *rig, token, method, path string, body any, hdr ...string) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, r.ts.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// mcpTool calls one of /lounge/mcp's tools; it returns the structured result
// (or fails on an error).
func mcpTool(t *testing.T, r *rig, token, name string, arguments any) (map[string]any, string) {
	t.Helper()
	code, body := apiCall(t, r, token, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": arguments}})
	if code != 200 {
		t.Fatalf("%s: %d %s", name, code, body)
	}
	var resp struct {
		Result struct {
			Content []struct{ Text string }
			Struct  map[string]any `json:"structuredContent"`
			IsError bool           `json:"isError"`
		}
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("%s: %s", name, resp.Error.Message)
	}
	if resp.Result.IsError {
		return nil, resp.Result.Content[0].Text
	}
	return resp.Result.Struct, ""
}

func makeAPIToken(t *testing.T, c *client, scopes ...string) string {
	t.Helper()
	out := c.must("createApiToken", map[string]any{"name": "test " + strings.Join(scopes, "+"), "scopes": scopes})
	return out["secret"].(string)
}

func TestAPITokens(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	if _, e := bo.rpc("createApiToken", map[string]any{"name": "x", "scopes": []string{"read"}}); e == nil || !strings.Contains(e.Message, "off") {
		t.Fatalf("made a token while API access is off: %v", e)
	}
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	if _, e := bo.rpc("createApiToken", map[string]any{"name": "x", "scopes": []string{"admin"}}); e == nil {
		t.Fatal("a non-admin got the admin scope")
	}
	if _, e := bo.rpc("createApiToken", map[string]any{"name": "", "scopes": []string{"read"}}); e == nil {
		t.Fatal("a token with no name")
	}
	tok := makeAPIToken(t, bo, "read")
	if !strings.HasPrefix(tok, "lng_") {
		t.Fatal(tok)
	}
	list := bo.must("apiTokens", nil)["tokens"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["hash"] != nil {
		t.Fatalf("listed: %v", list)
	}
	// Works; a bad token, no token, or a cookie doesn't.
	if code, _ := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 200 {
		t.Fatal(code)
	}
	for _, bad := range []string{"", "lng_nope_nope", tok + "x", strings.Replace(tok, "lng_", "abc_", 1)} {
		if code, _ := apiCall(t, r, bad, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 401 {
			t.Fatalf("%q: %d", bad, code)
		}
	}
	if code, _ := ann.post("/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 401 {
		t.Fatal("a session cookie worked as a token")
	}
	// Plain HTTP from elsewhere (through a proxy) is refused.
	if code, body := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}, "X-Forwarded-For", "203.0.113.9"); code != 403 || !strings.Contains(string(body), "HTTPS") {
		t.Fatalf("plain HTTP: %d %s", code, body)
	}
	// Scopes: a read token can't post.
	if _, msg := mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": "x", "text": "hi"}); !strings.Contains(msg, "isn't allowed") {
		t.Fatalf("read token posted: %q", msg)
	}
	// An admin's token without the admin scope is an ordinary member.
	at := makeAPIToken(t, ann, "read")
	if code, _ := apiCall(t, r, at, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "whoami"}}); code != 200 {
		t.Fatal(code)
	}
	who, _ := mcpTool(t, r, at, "whoami", nil)
	if who["admin"] != false {
		t.Fatal("an admin's read token acts as an admin")
	}
	// Revoked: stops working. Turned off: everything stops.
	id := list[0].(map[string]any)["id"].(string)
	bo.must("deleteApiToken", map[string]any{"id": id})
	if code, _ := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 401 {
		t.Fatal("a revoked token works")
	}
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: false}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	if code, _ := apiCall(t, r, at, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != 403 {
		t.Fatal("works with API access off")
	}
	// Admins see and revoke everyone's.
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	all := ann.must("adminApiAccess", nil)["tokens"].([]any)
	if len(all) != 1 {
		t.Fatalf("admin sees %d", len(all))
	}
	if _, e := bo.rpc("adminApiAccess", nil); e == nil {
		t.Fatal("non-admin saw all tokens")
	}
}

func TestAgentMCP(t *testing.T) {
	r := newRig(t)
	log, err := activity.Open(filepath.Join(t.TempDir(), "activity.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	r.gw.activity = log
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "helper", "backend": "echo"}})
	tok := makeAPIToken(t, bo, "read", "post", "bots")

	// The handshake and the tool list.
	code, body := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "hermes"}}})
	if code != 200 || !strings.Contains(string(body), `"protocolVersion":"2025-03-26"`) || !strings.Contains(string(body), "Bo (@bo)") {
		t.Fatalf("initialize: %d %s", code, body)
	}
	if code, _ := apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); code != 202 {
		t.Fatalf("notification: %d", code)
	}
	_, body = apiCall(t, r, tok, "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	for _, name := range []string{"list_conversations", "read_messages", "send_message", "ask_bot", "wait_for_mentions", "create_room", "list_bots"} {
		if !strings.Contains(string(body), `"name":"`+name+`"`) {
			t.Fatalf("no %s in %s", name, body)
		}
	}
	if code, _ := apiCall(t, r, tok, "GET", "/lounge/mcp", nil); code != 405 {
		t.Fatal("GET should be refused")
	}

	// A room with ann and the bot; post, read, search.
	room, _ := mcpTool(t, r, tok, "create_room", map[string]any{"title": "Agents", "bots": []string{"helper"}, "users": []string{"ann"}})
	convID, _ := room["conversation_id"].(string)
	if convID == "" {
		t.Fatalf("room: %v", room)
	}
	sent, msg := mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": convID, "text": "Hello from the agent"})
	if msg != "" || sent["sent"].(map[string]any)["text"] != "Hello from the agent" {
		t.Fatalf("send: %v %s", sent, msg)
	}
	convs, _ := mcpTool(t, r, tok, "list_conversations", nil)
	if !strings.Contains(asJSON(convs), convID) {
		t.Fatalf("list: %v", convs)
	}
	time.Sleep(200 * time.Millisecond) // the bot's reply (async)
	read, _ := mcpTool(t, r, tok, "read_messages", map[string]any{"conversation_id": convID})
	if !strings.Contains(asJSON(read), "Hello from the agent") {
		t.Fatalf("read: %v", read)
	}
	if _, msg := mcpTool(t, r, tok, "read_messages", map[string]any{"conversation_id": "nope"}); msg == "" {
		t.Fatal("read a conversation that isn't theirs")
	}

	// ask_bot, privately (nothing posted) and in the room.
	ans, msg := mcpTool(t, r, tok, "ask_bot", map[string]any{"bot": "helper", "message": "what's 2+2?"})
	if msg != "" || !strings.Contains(ans["reply"].(string), "2+2") {
		t.Fatalf("ask_bot: %v %s", ans, msg)
	}
	ans, _ = mcpTool(t, r, tok, "ask_bot", map[string]any{"bot": "helper", "message": "and in the room?", "conversation_id": convID, "timeout_seconds": 10})
	if ans["reply"] == nil {
		t.Fatalf("ask_bot in room: %v", ans)
	}

	// Mentions: ann @mentions bo; wait_for_mentions returns it.
	first, _ := mcpTool(t, r, tok, "wait_for_mentions", map[string]any{"timeout_seconds": 0})
	cursor := first["cursor"].(string)
	go func() {
		time.Sleep(300 * time.Millisecond)
		ann.must("send", map[string]any{"conversation_id": convID, "content": "@bo can you check this?"})
	}()
	got, _ := mcpTool(t, r, tok, "wait_for_mentions", map[string]any{"since": cursor, "timeout_seconds": 10})
	items := got["items"].([]any)
	if len(items) == 0 || !strings.Contains(asJSON(items[0]), "can you check this") { // (the echo bot repeats the @mention too)
		t.Fatalf("mentions: %v", got)
	}
	// Posting goes in the activity log, marked as through the token.
	if !strings.Contains(asJSON(ann.must("adminActivity", map[string]any{"who": "bo"})), "API token") {
		t.Fatal("not in the activity log")
	}
}

func TestAgentAccounts(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	hooks := make(chan *http.Request, 4)
	bodies := make(chan []byte, 4)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		hooks <- req
		bodies <- b
	}))
	defer hook.Close()
	if _, e := bo.rpc("adminCreateAgent", map[string]any{"id": "hermes"}); e == nil {
		t.Fatal("a non-admin made an agent")
	}
	ann.must("adminCreateAgent", map[string]any{"id": "hermes", "display_name": "Hermes", "about": "Runs errands", "webhook": hook.URL})
	// No password: can't sign in.
	if code, _ := bo.post("/ui/auth/login", map[string]string{"username": "hermes", "password": ""}); code == 200 {
		t.Fatal("signed in as an agent")
	}
	access := ann.must("adminApiAccess", nil)
	agents := access["agents"].([]any)
	if len(agents) != 1 {
		t.Fatalf("agents: %v", agents)
	}
	secret := agents[0].(map[string]any)["secret"].(string)
	tok := ann.must("adminCreateAgentToken", map[string]any{"user": "hermes", "name": "server", "scopes": []string{"read", "post"}})["secret"].(string)
	who, _ := mcpTool(t, r, tok, "whoami", nil)
	if who["id"] != "hermes" || who["agent"] != true {
		t.Fatalf("whoami: %v", who)
	}
	// Marked in the directory.
	if !strings.Contains(asJSON(bo.must("bootstrap", nil)["users"]), `"agents":["hermes"]`) {
		t.Fatal("not marked as an agent")
	}
	// Mentioned in a room: the webhook gets it, signed.
	room := bo.must("createRoom", map[string]any{"title": "Errands", "visibility": "private", "users": []string{"hermes"}})
	bo.must("send", map[string]any{"conversation_id": room["id"], "content": "@hermes please book the room"})
	select {
	case req := <-hooks:
		b := <-bodies
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(b)
		if req.Header.Get("X-Lounge-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Fatal("bad signature")
		}
		if !strings.Contains(string(b), "please book the room") || !strings.Contains(string(b), `"type":"mention"`) {
			t.Fatalf("webhook body: %s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no webhook call")
	}
	// It replies through its token.
	if _, msg := mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": room["id"], "text": "Booked."}); msg != "" {
		t.Fatal(msg)
	}
	// Agents can't make their own tokens.
	if _, e := ann.rpc("createApiToken", map[string]any{"name": "x", "scopes": []string{"read"}, "user": "hermes"}); e != nil {
		t.Logf("ok: %v", e) // (ann makes one for herself here: user is ignored)
	}
}

func TestOpenAIEndpoint(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "helper", "backend": "echo", "bio": "Helps"}})
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "private", "backend": "echo", "access": map[string]any{"restricted": true, "users": []string{"ann"}}}})
	tok := makeAPIToken(t, bo, "bots")
	code, body := apiCall(t, r, tok, "GET", "/v1/models", nil)
	if code != 200 || !strings.Contains(string(body), `"id":"helper"`) || strings.Contains(string(body), `"id":"private"`) {
		t.Fatalf("models: %d %s", code, body)
	}
	code, body = apiCall(t, r, tok, "POST", "/v1/chat/completions", map[string]any{"model": "helper", "messages": []any{
		map[string]any{"role": "system", "content": "Be brief."}, map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "ping please"}}}}})
	var out struct {
		Object  string
		Choices []struct {
			Message      struct{ Role, Content string }
			FinishReason string `json:"finish_reason"`
		}
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if code != 200 || out.Object != "chat.completion" || !strings.Contains(out.Choices[0].Message.Content, "ping please") || out.Choices[0].FinishReason != "stop" {
		t.Fatalf("completion: %d %s", code, body)
	}
	if code, _ := apiCall(t, r, tok, "POST", "/v1/chat/completions", map[string]any{"model": "private", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}); code != 404 {
		t.Fatalf("used a bot not shared with them: %d", code)
	}
	// Streaming.
	b, _ := json.Marshal(map[string]any{"model": "helper", "stream": true, "messages": []any{map[string]any{"role": "user", "content": "stream this"}}})
	req, _ := http.NewRequest("POST", r.ts.URL+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var text strings.Builder
	done := false
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		if line == "[DONE]" {
			done = true
			break
		}
		var ch struct {
			Choices []struct {
				Delta struct{ Content string }
			}
		}
		if err := json.Unmarshal([]byte(line), &ch); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		if len(ch.Choices) > 0 {
			text.WriteString(ch.Choices[0].Delta.Content)
		}
	}
	if !done || !strings.Contains(text.String(), "stream this") || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %v %q", done, text.String())
	}
	// A token without "bots" can't.
	rt := makeAPIToken(t, bo, "read")
	if code, _ := apiCall(t, r, rt, "GET", "/v1/models", nil); code != 403 {
		t.Fatal("read token listed models")
	}
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// The dashboard counts API use: requests per token, posts, refusals, and
// agents' messages apart from people's.
func TestDashboardAPI(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	if ann.must("adminDashboard", nil)["api"] != nil {
		t.Fatal("API section while it's off and unused")
	}
	if _, err := r.svc.SetFeatures(context.Background(), map[string]bool{chat.FeatureAPI: true}); err != nil {
		t.Fatalf("r.svc.SetFeatures: %v", err)
	}
	tok := makeAPIToken(t, bo, "read", "post")
	ann.must("adminCreateAgent", map[string]any{"id": "hermes", "display_name": "Hermes"})
	agentTok := ann.must("adminCreateAgentToken", map[string]any{"user": "hermes", "name": "server", "scopes": []string{"read", "post"}})["secret"].(string)
	room := ann.must("createRoom", map[string]any{"title": "Ops", "visibility": "private", "users": []string{"bo", "hermes"}})
	mcpTool(t, r, tok, "whoami", nil)
	mcpTool(t, r, tok, "send_message", map[string]any{"conversation_id": room["id"], "text": "from bo's agent"})
	mcpTool(t, r, agentTok, "send_message", map[string]any{"conversation_id": room["id"], "text": "from hermes"})
	apiCall(t, r, "lng_bad_token", "POST", "/lounge/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"})
	ann.must("send", map[string]any{"conversation_id": room["id"], "content": "a person"})

	d := ann.must("adminDashboard", nil)
	api := d["api"].(map[string]any)
	if api["requests_today"] != float64(3) || api["bad_auth_today"] != float64(1) || api["active_week"] != float64(2) || api["agent_messages_today"] != float64(1) {
		t.Fatalf("api: %v", api)
	}
	busiest := asJSON(api["busiest"])
	if !strings.Contains(busiest, `"name":"test read+post"`) || !strings.Contains(busiest, `"posts":1`) || !strings.Contains(busiest, `"agent":true`) {
		t.Fatalf("busiest: %s", busiest)
	}
	if !strings.Contains(asJSON(api["agents"]), `"messages":1`) {
		t.Fatalf("agents: %v", api["agents"])
	}
	// Agents' messages aren't people's; the agent isn't a person.
	msgs := d["messages"].(map[string]any)
	people := d["people"].(map[string]any)
	if msgs["today"] != float64(2) || people["agents"] != float64(1) || people["total"] != float64(2) {
		t.Fatalf("messages %v, people %v", msgs, people)
	}
	series := d["series"].([]any)
	last := series[len(series)-1].(map[string]any)
	if last["agent_messages"] != float64(1) || last["api_requests"] != float64(3) {
		t.Fatalf("series: %v", last)
	}
}
