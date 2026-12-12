// Package mcpclient talks to other MCP servers, so bots can use their
// tools. Three transports:
//
//   - "http": Streamable HTTP (MCP 2025-03-26 and later): each request is a
//     POST; the answer is JSON or a short event stream.
//   - "sse": the older HTTP+SSE transport (2024-11-05): one long GET event
//     stream carries the answers to requests POSTed to the address it names.
//   - "stdio": a program this server starts, speaking JSON-RPC on its
//     standard input and output, one message per line.
//
// Only what tools need is implemented: initialize, tools/list and
// tools/call. Requests from the server (sampling, roots, elicitation) are
// answered "not supported"; ping is answered.
package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ProtocolVersion = "2025-06-18"
	maxMessage      = 16 << 20
)

// Config says how to reach one MCP server.
type Config struct {
	Transport string            `json:"transport"` // http, sse or stdio
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"` // e.g. Authorization
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Dir       string            `json:"dir,omitempty"`
}

// Tool is a tool the server offers.
type Tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// Content is one piece of a tool's result.
type Content struct {
	Type     string          `json:"type"` // text, image, audio, resource, resource_link
	Text     string          `json:"text,omitempty"`
	MimeType string          `json:"mimeType,omitempty"`
	Data     string          `json:"data,omitempty"` // base64 (image, audio)
	URI      string          `json:"uri,omitempty"`
	Name     string          `json:"name,omitempty"`
	Resource json.RawMessage `json:"resource,omitempty"`
}

// CallResult is what tools/call returns.
type CallResult struct {
	Content           []Content       `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
}

// ServerInfo is what the server said about itself.
type ServerInfo struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	ProtocolVersion string `json:"protocolVersion"`
	Instructions    string `json:"instructions,omitempty"`
}

// RPCError is an error the server answered with.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// transport sends a request and waits for its answer, or sends a
// notification.
type transport interface {
	request(ctx context.Context, m message) (message, error)
	notify(ctx context.Context, m message) error
	close() error
}

// Client is a connection to one MCP server.
type Client struct {
	t      transport
	nextID atomic.Int64
	Info   ServerInfo
}

// Dial connects and initializes.
func Dial(ctx context.Context, c Config, client *http.Client, logf func(string, ...any)) (*Client, error) {
	if client == nil {
		client = &http.Client{}
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var t transport
	var err error
	switch c.Transport {
	case "http", "":
		t, err = newStreamable(c, client)
	case "sse":
		t, err = newLegacySSE(ctx, c, client, logf)
	case "stdio":
		t, err = newStdio(c, logf)
	default:
		return nil, fmt.Errorf("unknown transport %q", c.Transport)
	}
	if err != nil {
		return nil, err
	}
	cl := &Client{t: t}
	var res struct {
		ProtocolVersion string     `json:"protocolVersion"`
		ServerInfo      ServerInfo `json:"serverInfo"`
		Instructions    string     `json:"instructions"`
	}
	err = cl.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "lounge", "version": "1"},
	}, &res)
	if err != nil {
		t.close()
		return nil, fmt.Errorf("initialize: %w", err)
	}
	cl.Info = res.ServerInfo
	cl.Info.ProtocolVersion, cl.Info.Instructions = res.ProtocolVersion, res.Instructions
	if s, ok := t.(*streamable); ok {
		s.version = res.ProtocolVersion
	}
	if err := t.notify(ctx, message{JSONRPC: "2.0", Method: "notifications/initialized"}); err != nil {
		t.close()
		return nil, fmt.Errorf("initialized: %w", err)
	}
	return cl, nil
}

func (c *Client) call(ctx context.Context, method string, params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	id, _ := json.Marshal(c.nextID.Add(1))
	resp, err := c.t.request(ctx, message{JSONRPC: "2.0", ID: id, Method: method, Params: raw})
	if err != nil {
		return err
	}
	if resp.Error != nil {
		return resp.Error
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(resp.Result, out)
}

// Tools lists every tool (following pages).
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	var all []Tool
	cursor := ""
	for page := 0; page < 50; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var res struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.call(ctx, "tools/list", params, &res); err != nil {
			return all, err
		}
		all = append(all, res.Tools...)
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return all, nil
}

// Call calls a tool.
func (c *Client) Call(ctx context.Context, name string, args json.RawMessage) (CallResult, error) {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	var res CallResult
	err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args}, &res)
	return res, err
}

// Close ends the connection (and stops a stdio program).
func (c *Client) Close() error { return c.t.close() }

// answerServer replies to a request the server sent us.
func answerServer(m message, send func(message) error) {
	if len(m.ID) == 0 || m.Method == "" {
		return // a notification, or not a request
	}
	reply := message{JSONRPC: "2.0", ID: m.ID}
	if m.Method == "ping" {
		reply.Result = json.RawMessage(`{}`)
	} else {
		reply.Error = &RPCError{Code: -32601, Message: "not supported by this client"}
	}
	_ = send(reply)
}

// ---------------------------------------------------------------- streamable HTTP

type streamable struct {
	c       Config
	client  *http.Client
	mu      sync.Mutex
	session string
	version string
}

func newStreamable(c Config, client *http.Client) (*streamable, error) {
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("the address must be an http(s) URL")
	}
	return &streamable{c: c, client: client}, nil
}

func (s *streamable) post(ctx context.Context, m message) (*http.Response, error) {
	body, _ := json.Marshal(m)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range s.c.Headers {
		req.Header.Set(k, v)
	}
	s.mu.Lock()
	if s.session != "" {
		req.Header.Set("Mcp-Session-Id", s.session)
	}
	if s.version != "" {
		req.Header.Set("MCP-Protocol-Version", s.version)
	}
	s.mu.Unlock()
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if id := resp.Header.Get("Mcp-Session-Id"); id != "" {
		s.mu.Lock()
		s.session = id
		s.mu.Unlock()
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound && s.session != "" {
			return nil, ErrSessionExpired
		}
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return resp, nil
}

// ErrSessionExpired: the server forgot our session; connect again.
var ErrSessionExpired = errors.New("the server ended the session")

func (s *streamable) request(ctx context.Context, m message) (message, error) {
	resp, err := s.post(ctx, m)
	if err != nil {
		return message{}, err
	}
	defer resp.Body.Close()
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		var found *message
		err := readSSE(io.LimitReader(resp.Body, maxMessage), func(event, data string) bool {
			var in message
			if json.Unmarshal([]byte(data), &in) != nil {
				return true
			}
			if in.Method != "" && len(in.ID) > 0 { // the server asks us something meanwhile
				go answerServer(in, func(r message) error { _, err := s.post(context.Background(), r); return err })
				return true
			}
			if string(in.ID) == string(m.ID) {
				found = &in
				return false
			}
			return true
		})
		if err != nil && found == nil {
			return message{}, err
		}
		if found == nil {
			return message{}, errors.New("the server's stream ended without an answer")
		}
		return *found, nil
	}
	var out message
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMessage)).Decode(&out); err != nil {
		return message{}, fmt.Errorf("bad answer: %w", err)
	}
	return out, nil
}

func (s *streamable) notify(ctx context.Context, m message) error {
	resp, err := s.post(ctx, m)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (s *streamable) close() error {
	s.mu.Lock()
	session := s.session
	s.mu.Unlock()
	if session == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.c.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Mcp-Session-Id", session)
	for k, v := range s.c.Headers {
		req.Header.Set(k, v)
	}
	if resp, err := s.client.Do(req); err == nil {
		resp.Body.Close()
	}
	return nil
}

// readSSE calls fn for each event until it returns false or the stream ends.
func readSSE(r io.Reader, fn func(event, data string) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxMessage)
	event, data := "", []string{}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if len(data) > 0 {
				if !fn(orStr(event, "message"), strings.Join(data, "\n")) {
					return nil
				}
			}
			event, data = "", data[:0]
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[5:], " "))
		}
	}
	if len(data) > 0 {
		fn(orStr(event, "message"), strings.Join(data, "\n"))
	}
	return sc.Err()
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---------------------------------------------------------------- pending answers (sse, stdio)

type pending struct {
	mu      sync.Mutex
	waiting map[string]chan message
	err     error // the connection broke
}

func (p *pending) add(id json.RawMessage) chan message {
	ch := make(chan message, 1)
	p.mu.Lock()
	if p.waiting == nil {
		p.waiting = map[string]chan message{}
	}
	p.waiting[string(id)] = ch
	p.mu.Unlock()
	return ch
}

func (p *pending) drop(id json.RawMessage) {
	p.mu.Lock()
	delete(p.waiting, string(id))
	p.mu.Unlock()
}

func (p *pending) deliver(m message) {
	p.mu.Lock()
	ch := p.waiting[string(m.ID)]
	delete(p.waiting, string(m.ID))
	p.mu.Unlock()
	if ch != nil {
		ch <- m
	}
}

func (p *pending) fail(err error) {
	p.mu.Lock()
	p.err = err
	for id, ch := range p.waiting {
		close(ch)
		delete(p.waiting, id)
	}
	p.mu.Unlock()
}

func (p *pending) broken() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func (p *pending) wait(ctx context.Context, ch chan message, id json.RawMessage) (message, error) {
	select {
	case m, ok := <-ch:
		if !ok {
			return message{}, fmt.Errorf("connection lost: %v", p.broken())
		}
		return m, nil
	case <-ctx.Done():
		p.drop(id)
		return message{}, ctx.Err()
	}
}

// ---------------------------------------------------------------- legacy HTTP+SSE

type legacySSE struct {
	c        Config
	client   *http.Client
	endpoint string
	cancel   context.CancelFunc
	p        pending
}

func newLegacySSE(ctx context.Context, c Config, client *http.Client, logf func(string, ...any)) (*legacySSE, error) {
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("the address must be an http(s) URL")
	}
	streamCtx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, c.URL, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	sc := *client
	sc.Timeout = 0 // the stream stays open
	resp, err := sc.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	l := &legacySSE{c: c, client: client, cancel: cancel}
	endpoint := make(chan string, 1)
	go func() {
		defer resp.Body.Close()
		err := readSSE(resp.Body, func(event, data string) bool {
			switch event {
			case "endpoint":
				ref, err := url.Parse(strings.TrimSpace(data))
				if err == nil {
					target := u.ResolveReference(ref)
					if target.Host == u.Host && target.Scheme == u.Scheme { // only where we connected
						select {
						case endpoint <- target.String():
						default:
						}
					}
				}
			case "message":
				var m message
				if json.Unmarshal([]byte(data), &m) == nil {
					if m.Method != "" {
						go answerServer(m, func(r message) error { return l.send(context.Background(), r) })
					} else {
						l.p.deliver(m)
					}
				}
			}
			return true
		})
		if err == nil {
			err = io.EOF
		}
		l.p.fail(err)
		close(endpoint)
	}()
	select {
	case ep, ok := <-endpoint:
		if !ok {
			cancel()
			return nil, errors.New("the server closed the event stream before naming its endpoint")
		}
		l.endpoint = ep
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	}
	return l, nil
}

func (l *legacySSE) send(ctx context.Context, m message) error {
	body, _ := json.Marshal(m)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range l.c.Headers {
		req.Header.Set(k, v)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

func (l *legacySSE) request(ctx context.Context, m message) (message, error) {
	if err := l.p.broken(); err != nil {
		return message{}, fmt.Errorf("connection lost: %v", err)
	}
	ch := l.p.add(m.ID)
	if err := l.send(ctx, m); err != nil {
		l.p.drop(m.ID)
		return message{}, err
	}
	return l.p.wait(ctx, ch, m.ID)
}

func (l *legacySSE) notify(ctx context.Context, m message) error { return l.send(ctx, m) }

func (l *legacySSE) close() error {
	l.cancel()
	return nil
}

// ---------------------------------------------------------------- stdio

type stdio struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	mu    sync.Mutex // one writer at a time
	p     pending
	done  chan struct{}
	stopd atomic.Bool
}

func newStdio(c Config, logf func(string, ...any)) (*stdio, error) {
	if strings.TrimSpace(c.Command) == "" {
		return nil, errors.New("no command to run")
	}
	cmd := exec.Command(c.Command, c.Args...)
	cmd.Dir = c.Dir
	// A small environment: PATH and HOME, plus what's configured. The
	// server's own secrets (MCP_SECRET_KEY…) aren't passed on.
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LANG=" + orStr(os.Getenv("LANG"), "C.UTF-8")}
	for k, v := range c.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errOut, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &stdio{cmd: cmd, in: in, done: make(chan struct{})}
	go func() { // its log goes to ours, a line at a time (bounded)
		sc := bufio.NewScanner(errOut)
		sc.Buffer(make([]byte, 4096), 64<<10)
		for sc.Scan() {
			logf("%s: %s", c.Command, truncate(sc.Text(), 300))
		}
	}()
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), maxMessage)
		for sc.Scan() {
			var m message
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue // not a message (some servers print other things)
			}
			if m.Method != "" {
				go answerServer(m, s.write)
			} else if len(m.ID) > 0 {
				s.p.deliver(m)
			}
		}
		err := cmd.Wait()
		if err == nil {
			err = errors.New("the program exited")
		}
		s.p.fail(err)
		close(s.done)
	}()
	return s, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func (s *stdio) write(m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.in.Write(append(b, '\n'))
	return err
}

func (s *stdio) request(ctx context.Context, m message) (message, error) {
	if err := s.p.broken(); err != nil {
		return message{}, fmt.Errorf("the program stopped: %v", err)
	}
	ch := s.p.add(m.ID)
	if err := s.write(m); err != nil {
		s.p.drop(m.ID)
		return message{}, err
	}
	return s.p.wait(ctx, ch, m.ID)
}

func (s *stdio) notify(_ context.Context, m message) error { return s.write(m) }

// close asks the program to stop (closing its input), then makes it.
func (s *stdio) close() error {
	if !s.stopd.CompareAndSwap(false, true) {
		return nil
	}
	s.in.Close()
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
		killProcessGroup(s.cmd)
		<-s.done
	}
	return nil
}
