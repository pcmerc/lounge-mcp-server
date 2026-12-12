package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mcpserver/internal/llm"
)

// fakeMCP is a streamable-HTTP MCP server with one tool, "lookup".
func fakeMCP(t *testing.T, wantAuth string) (*httptest.Server, *atomic.Int32) {
	calls := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantAuth != "" && r.Header.Get("Authorization") != wantAuth {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		if len(m.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result string
		switch m.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"inv","version":"1"}}`
		case "tools/list":
			result = `{"tools":[{"name":"lookup","description":"Look up a part","inputSchema":{"type":"object","properties":{"part":{"type":"string"}}}},{"name":"delete.all","inputSchema":{"type":"object"}}]}`
		case "tools/call":
			calls.Add(1)
			var p struct {
				Arguments struct{ Part string } `json:"arguments"`
			}
			if err := json.Unmarshal(m.Params, &p); err != nil {
				t.Errorf("json.Unmarshal: %v", err)
			}
			result = fmt.Sprintf(`{"content":[{"type":"text","text":"%s: 12 in stock"}]}`, p.Arguments.Part)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, result)
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

func TestBotUsesMCPServer(t *testing.T) {
	srv, calls := fakeMCP(t, "Bearer s3cret")
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == llm.RoleTool {
			return llm.ChatResponse{Content: "We have " + last.Content}
		}
		for _, d := range req.Tools {
			if d.Name == "mcp_inv_lookup" {
				return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "mcp_inv_lookup", Arguments: []byte(`{"part":"gear"}`)}}}
			}
		}
		return llm.ChatResponse{Content: "no tools"}
	}}
	svc, ctx := newService(t, model)
	defer svc.CloseMCP()
	if err := svc.SetSecretKey([]byte(strings.Repeat("k", 32))); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveMCPServer(ctx, MCPServer{Name: "inv", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer s3cret"}, Enabled: true, Tools: []string{"lookup"}}); err != nil {
		t.Fatal(err)
	}
	// The key is encrypted at rest.
	raw, _ := svc.rawStore.Settings(ctx)
	if strings.Contains(raw[mcpServerPrefix+"inv"], "s3cret") {
		t.Fatal("header saved in the clear")
	}
	// Saving again with the value left empty keeps it; another address doesn't get it.
	if _, err := svc.SaveMCPServer(ctx, MCPServer{Name: "inv", URL: srv.URL, Headers: map[string]string{"Authorization": ""}, Enabled: true, Tools: []string{"lookup"}}); err != nil {
		t.Fatal(err)
	}
	if m, _ := svc.MCPServerByName("inv"); m.Headers["Authorization"] != "Bearer s3cret" || m.Access != MCPAccessAdmins {
		t.Fatalf("kept: %+v", m)
	}
	if red := fmt.Sprint((MCPServer{Headers: map[string]string{"A": "secret"}}).Redacted()); strings.Contains(red, "secret") {
		t.Fatal("redacted shows the value")
	}
	if _, err := svc.SaveMCPServer(ctx, MCPServer{Name: "x", Transport: "stdio", Command: "sh"}); err == nil {
		t.Fatal("stdio allowed without -mcp-stdio")
	}

	info, list, err := svc.CheckMCPServer(ctx, MCPServer{Name: "inv", URL: srv.URL, Headers: map[string]string{"Authorization": ""}, Tools: []string{"lookup"}})
	if err != nil || info.Name != "inv" || len(list) != 2 || !list[0].Offered || list[1].Offered {
		t.Fatalf("check: %+v %+v %v", info, list, err)
	}

	if _, err := svc.SaveBot(ctx, Bot{Name: "clerk", Backend: "fake", MCPServers: []string{"INV", "inv"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := svc.Store().GetBot(ctx, "clerk")
	if len(b.MCPServers) != 1 || !svc.BotUsesAdminMCP(&b) {
		t.Fatalf("bot servers %v", b.MCPServers)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "clerk"})
	reply, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "gears?"})
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Replies) != 1 || !strings.Contains(reply.Replies[0].Content, "gear: 12 in stock") || calls.Load() != 1 {
		t.Fatalf("reply %+v, calls %d", reply.Replies, calls.Load())
	}
	for _, d := range model.last().Tools {
		if strings.HasPrefix(d.Name, "mcp_inv_delete") {
			t.Fatal("a tool outside the allow-list was offered")
		}
	}

	// Admins-only server: not on someone else's turn.
	if _, err := svc.Send(WithUntrusted(ctx), SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "again"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	for _, d := range model.last().Tools {
		if strings.HasPrefix(d.Name, "mcp_") {
			t.Fatal("admins-only MCP tool offered on an untrusted turn")
		}
	}
	// Open to everyone: it is.
	m, _ := svc.MCPServerByName("inv")
	m.Access = MCPAccessEveryone
	if _, err := svc.SaveMCPServer(ctx, m); err != nil {
		t.Fatalf("svc.SaveMCPServer: %v", err)
	}
	if svc.BotUsesAdminMCP(&b) {
		t.Fatal("still admins-only")
	}
	if _, err := svc.Send(WithUntrusted(ctx), SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "and again"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls %d", calls.Load())
	}
	// Switched off: no tools.
	m.Enabled = false
	if _, err := svc.SaveMCPServer(ctx, m); err != nil {
		t.Fatalf("svc.SaveMCPServer: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "off?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	for _, d := range model.last().Tools {
		if strings.HasPrefix(d.Name, "mcp_") {
			t.Fatal("disabled server's tools offered")
		}
	}
}

func TestMCPToolName(t *testing.T) {
	if got := mcpToolName("my-srv", "get.thing/now"); got != "mcp_my_srv_get_thing_now" {
		t.Fatal(got)
	}
	if got := mcpToolName("s", strings.Repeat("x", 100)); len(got) != 64 {
		t.Fatal(len(got))
	}
}
