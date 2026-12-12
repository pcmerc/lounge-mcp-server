// Package server implements the MCP server: a map of method names to handlers,
// served over newline-delimited JSON on stdio or JSON POSTs over HTTP.
package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/llm"
	"mcpserver/internal/mcp"
	"mcpserver/internal/memory"
	"mcpserver/internal/prompts"
	"mcpserver/internal/tools"
)

type Config struct {
	Name           string
	Version        string
	Prompts        *prompts.Store
	Tools          *tools.Registry
	Memory         memory.Store
	Chat           *chat.Service // optional; enables the chat methods
	Models         map[string]llm.Model
	DefaultModel   string
	Logger         *log.Logger
	RequestTimeout time.Duration // per request; default 2m
	AsyncTimeout   time.Duration // per async tool job; default 10m
}

type Server struct {
	name, version  string
	prompts        *prompts.Store
	tools          *tools.Registry
	memory         memory.Store
	chat           *chat.Service
	models         map[string]llm.Model
	defaultModel   string
	jobs           *tools.JobStore
	log            *log.Logger
	requestTimeout time.Duration
	asyncTimeout   time.Duration

	mu            sync.Mutex
	sessionModels map[string]string

	outMu sync.Mutex
}

func New(cfg Config) (*Server, error) {
	if cfg.Prompts == nil || cfg.Tools == nil || cfg.Memory == nil {
		return nil, errors.New("server: Prompts, Tools and Memory are required")
	}
	if _, ok := cfg.Models[cfg.DefaultModel]; !ok {
		return nil, fmt.Errorf("server: default model %q is not registered", cfg.DefaultModel)
	}
	for name := range nativeTools {
		if _, clash := cfg.Tools.Get(name); clash {
			return nil, fmt.Errorf("server: tool name %q is reserved", name)
		}
	}
	s := &Server{
		name:           orStr(cfg.Name, "go-mcp-server"),
		version:        orStr(cfg.Version, "0.1.0"),
		prompts:        cfg.Prompts,
		tools:          cfg.Tools,
		memory:         cfg.Memory,
		chat:           cfg.Chat,
		models:         cfg.Models,
		defaultModel:   cfg.DefaultModel,
		jobs:           tools.NewJobStore(time.Hour),
		log:            cfg.Logger,
		requestTimeout: cfg.RequestTimeout,
		asyncTimeout:   cfg.AsyncTimeout,
		sessionModels:  map[string]string{},
	}
	if s.log == nil {
		s.log = log.New(io.Discard, "", 0)
	}
	if s.requestTimeout <= 0 {
		s.requestTimeout = 2 * time.Minute
	}
	if s.asyncTimeout <= 0 {
		s.asyncTimeout = 10 * time.Minute
	}
	return s, nil
}

type methodHandler func(*Server, context.Context, mcp.Request) (any, *mcp.Error)

// handlers is the dispatch table. The first group is the article's protocol;
// the second is standard MCP so clients like Claude Desktop can connect.
var handlers = map[string]methodHandler{
	"runPrompt":     (*Server).handleRunPrompt,
	"callTool":      (*Server).handleCallTool,
	"callToolAsync": (*Server).handleCallToolAsync,
	"getToolResult": (*Server).handleGetToolResult,
	"getMemory":     (*Server).handleGetMemory,
	"searchMemory":  (*Server).handleSearchMemory,
	"addMemory":     (*Server).handleAddMemory,
	"listPrompts":   (*Server).handleListPrompts,
	"listTools":     (*Server).handleListTools,
	"listModels":    (*Server).handleListModels,

	"initialize":   (*Server).handleInitialize,
	"ping":         (*Server).handlePing,
	"tools/list":   (*Server).handleMCPToolsList,
	"tools/call":   (*Server).handleMCPToolsCall,
	"prompts/list": (*Server).handleMCPPromptsList,
	"prompts/get":  (*Server).handleMCPPromptsGet,
}

// Methods returns the supported method names.
func Methods() []string {
	out := make([]string, 0, len(handlers))
	for m := range handlers {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// Dispatch handles one request. It returns nil for notifications.
func (s *Server) Dispatch(ctx context.Context, req mcp.Request) *mcp.Response {
	if req.Method == "" {
		if req.IsNotification() {
			return nil
		}
		return errResp(req.ID, mcp.NewError(mcp.CodeInvalidRequest, "method is required"))
	}
	h, ok := handlers[req.Method]
	if !ok {
		if req.IsNotification() {
			return nil // e.g. notifications/initialized, notifications/cancelled
		}
		return errResp(req.ID, mcp.NewError(mcp.CodeMethodNotFound, "method not found: %s", req.Method))
	}

	ctx, cancel := context.WithTimeout(ctx, s.requestTimeout)
	defer cancel()
	start := time.Now()
	res, rerr := s.invoke(ctx, h, req)
	s.log.Printf("%s id=%s %s err=%v", req.Method, string(req.ID), time.Since(start).Round(time.Millisecond), errMsg(rerr))

	if req.IsNotification() {
		return nil
	}
	if rerr != nil {
		return errResp(req.ID, rerr)
	}
	if res == nil {
		res = struct{}{}
	}
	return &mcp.Response{JSONRPC: mcp.JSONRPCVersion, ID: req.ID, Result: res}
}

func (s *Server) invoke(ctx context.Context, h methodHandler, req mcp.Request) (res any, rerr *mcp.Error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Printf("panic in %s: %v\n%s", req.Method, r, debug.Stack())
			res, rerr = nil, mcp.NewError(mcp.CodeInternal, "internal error")
		}
	}()
	return h(s, ctx, req)
}

// ServeStdio reads one JSON message per line from r and writes responses to w.
// Requests are dispatched concurrently, so responses may arrive out of order
// (match them by id). It returns nil on EOF after in-flight requests finish.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64*1024)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	var wg sync.WaitGroup
	defer wg.Wait()

	for {
		line, readErr := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var req mcp.Request
			if err := json.Unmarshal(trimmed, &req); err != nil {
				s.write(enc, errResp(nil, mcp.NewError(mcp.CodeParseError, "parse error: %v", err)))
			} else {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if resp := s.Dispatch(ctx, req); resp != nil {
						s.write(enc, resp)
					}
				}()
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return fmt.Errorf("read stdin: %w", readErr)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (s *Server) write(enc *json.Encoder, resp *mcp.Response) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if err := enc.Encode(resp); err != nil {
		s.log.Printf("write response: %v", err)
	}
}

// HTTPHandler serves POST /mcp (one JSON-RPC message per request) and GET /healthz.
func (s *Server) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.handleHTTP)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"}) // (open to anyone: no name or version)
	})
	return mux
}

func (s *Server) handleHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, errResp(nil, mcp.NewError(mcp.CodeInvalidRequest, "request too large")))
		return
	}
	var req mcp.Request
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errResp(nil, mcp.NewError(mcp.CodeParseError, "parse error: %v", err)))
		return
	}
	resp := s.Dispatch(r.Context(), req)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func errResp(id json.RawMessage, e *mcp.Error) *mcp.Response {
	return &mcp.Response{JSONRPC: mcp.JSONRPCVersion, ID: id, Error: e}
}

func errMsg(e *mcp.Error) any {
	if e == nil {
		return "nil"
	}
	return e.Message
}

func bind(req mcp.Request, v any) *mcp.Error {
	if err := req.Bind(v); err != nil {
		return mcp.NewError(mcp.CodeInvalidParams, "invalid params: %v", err)
	}
	return nil
}

func orStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
