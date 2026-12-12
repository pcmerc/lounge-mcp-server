package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// answer is a tiny MCP server: two tools over two pages, one that echoes
// and one that fails.
func answer(m message) *message {
	if len(m.ID) == 0 {
		return nil
	}
	out := &message{JSONRPC: "2.0", ID: m.ID}
	switch m.Method {
	case "initialize":
		out.Result = json.RawMessage(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1.0"}}`)
	case "tools/list":
		var p struct{ Cursor string }
		if err := json.Unmarshal(m.Params, &p); err != nil {
			out.Error = &RPCError{Code: -32602, Message: err.Error()}
			return out
		}
		if p.Cursor == "" {
			out.Result = json.RawMessage(`{"tools":[{"name":"echo","description":"Echo text","inputSchema":{"type":"object","properties":{"text":{"type":"string"}}}}],"nextCursor":"p2"}`)
		} else {
			out.Result = json.RawMessage(`{"tools":[{"name":"fail","inputSchema":{"type":"object"}}]}`)
		}
	case "tools/call":
		var p struct {
			Name      string
			Arguments map[string]any
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			out.Error = &RPCError{Code: -32602, Message: err.Error()}
			return out
		}
		if p.Name == "fail" {
			out.Result = json.RawMessage(`{"content":[{"type":"text","text":"it broke"}],"isError":true}`)
		} else {
			b, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "echo: " + fmt.Sprint(p.Arguments["text"])}}})
			out.Result = b
		}
	default:
		out.Error = &RPCError{Code: -32601, Message: "no such method"}
	}
	return out
}

func exercise(t *testing.T, cfg Config) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, cfg, nil, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Info.Name != "fake" || c.Info.ProtocolVersion != ProtocolVersion {
		t.Fatalf("info %+v", c.Info)
	}
	list, err := c.Tools(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "echo" || list[1].Name != "fail" {
		t.Fatalf("tools %+v %v", list, err)
	}
	res, err := c.Call(ctx, "echo", json.RawMessage(`{"text":"hi"}`))
	if err != nil || res.IsError || len(res.Content) != 1 || res.Content[0].Text != "echo: hi" {
		t.Fatalf("call %+v %v", res, err)
	}
	res, err = c.Call(ctx, "fail", nil)
	if err != nil || !res.IsError {
		t.Fatalf("fail %+v %v", res, err)
	}
	if err := c.call(ctx, "nope", nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Fatalf("unknown method: %v", err)
	}
}

func TestStreamableHTTP(t *testing.T) {
	var mu sync.Mutex
	sawSession, sawVersion, sawAuth, deleted := false, false, false, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer k" {
			sawAuth = true
		}
		if r.Method == http.MethodDelete {
			deleted = r.Header.Get("Mcp-Session-Id") == "sess-1"
			return
		}
		var m message
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		if m.Method != "initialize" {
			sawSession = sawSession || r.Header.Get("Mcp-Session-Id") == "sess-1"
			sawVersion = sawVersion || r.Header.Get("MCP-Protocol-Version") == ProtocolVersion
		}
		w.Header().Set("Mcp-Session-Id", "sess-1")
		out := answer(m)
		if out == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		b, _ := json.Marshal(out)
		if m.Method == "tools/call" { // answer calls as an event stream, with a ping first
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\n\n")
			fmt.Fprintf(w, "data: %s\n\n", b)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(b); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer srv.Close()
	exercise(t, Config{Transport: "http", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer k"}})
	mu.Lock()
	defer mu.Unlock()
	if !sawSession || !sawVersion || !sawAuth || !deleted {
		t.Fatalf("session %v version %v auth %v deleted %v", sawSession, sawVersion, sawAuth, deleted)
	}
}

func TestLegacySSE(t *testing.T) {
	events := make(chan []byte, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sse", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: endpoint\ndata: /messages?session=1\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case b := <-events:
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("POST /messages", func(w http.ResponseWriter, r *http.Request) {
		var m message
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
		if out := answer(m); out != nil {
			b, _ := json.Marshal(out)
			events <- b
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	exercise(t, Config{Transport: "sse", URL: srv.URL + "/sse"})
}

func TestLegacySSEOtherHostRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: endpoint\ndata: http://evil.example/steal\n\n")
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Dial(ctx, Config{Transport: "sse", URL: srv.URL}, nil, nil); err == nil {
		t.Fatal("an endpoint on another host was accepted")
	}
}

// The test binary doubles as a stdio MCP server.
func TestMain(m *testing.M) {
	if os.Getenv("MCPCLIENT_HELPER") == "1" {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			var in message
			if json.Unmarshal(sc.Bytes(), &in) != nil {
				continue
			}
			if out := answer(in); out != nil {
				b, _ := json.Marshal(out)
				fmt.Println("not json, ignored")
				os.Stdout.Write(append(b, '\n'))
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestStdio(t *testing.T) {
	exercise(t, Config{Transport: "stdio", Command: os.Args[0], Env: map[string]string{"MCPCLIENT_HELPER": "1"}})
}

func TestStdioProgramExits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := Dial(ctx, Config{Transport: "stdio", Command: "true"}, nil, nil)
	if err == nil {
		t.Fatal("a program that exits at once connected")
	}
}
