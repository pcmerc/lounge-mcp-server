package chat

// Other MCP servers bots can use. An admin adds a server (its address and
// any key, or a program to start) under Admin → MCP servers; bots that have
// it switched on get its tools, named mcp_<server>_<tool>.
//
// Safety:
//   - Only admins add servers. Their headers and environment (where keys
//     live) are encrypted at rest with the other secrets and never sent back
//     to the browser.
//   - Starting programs ("stdio") is off unless the server was started with
//     -mcp-stdio, since a program runs with this server's rights.
//   - A server's Access is "admins" (default) or "everyone". An admins-only
//     server can only be put on a bot by an admin, and its tools are only
//     offered on turns an admin started, never on someone else's turn or an
//     automatic reply.
//   - An allow-list of tool names can limit what a server offers bots.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/mcpclient"
	"mcpserver/internal/tools"
)

const (
	MCPAccessAdmins   = "admins"
	MCPAccessEveryone = "everyone"
	mcpToolsTTL       = 5 * time.Minute
	mcpIdleClose      = 15 * time.Minute
	mcpMaxResult      = 24000
)

// MCPServer is another MCP server bots can use.
type MCPServer struct {
	Name       string            `json:"name"`
	Label      string            `json:"label,omitempty"`
	Transport  string            `json:"transport"` // http, sse, stdio
	URL        string            `json:"url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Enabled    bool              `json:"enabled"`
	Access     string            `json:"access,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
	Tools      []string          `json:"tools,omitempty"` // allow-list; empty = all
	UpdatedAt  time.Time         `json:"updated_at"`
}

var mcpNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)

func (m MCPServer) DisplayName() string {
	if m.Label != "" {
		return m.Label
	}
	return m.Name
}

func (m MCPServer) timeout() time.Duration {
	if m.TimeoutSec <= 0 {
		return 60 * time.Second
	}
	return time.Duration(min(m.TimeoutSec, 600)) * time.Second
}

// AdminsOnly: only admins may attach it, and only their turns use it.
func (m MCPServer) AdminsOnly() bool { return m.Access != MCPAccessEveryone }

func (m *MCPServer) normalize(stdioOK bool) error {
	m.Name = strings.ToLower(strings.TrimSpace(m.Name))
	if !mcpNameRe.MatchString(m.Name) {
		return inputErr("the name must be 1 to 24 lowercase letters, digits, - or _, starting with a letter or digit")
	}
	m.Label = strings.TrimSpace(m.Label)
	m.URL = strings.TrimSpace(m.URL)
	m.Command = strings.TrimSpace(m.Command)
	switch m.Transport {
	case "", "http":
		m.Transport = "http"
	case "sse", "stdio":
	default:
		return inputErr("unknown transport %q", m.Transport)
	}
	if m.Transport == "stdio" {
		if !stdioOK {
			return inputErr("starting programs as MCP servers is off; start the server with -mcp-stdio to allow it")
		}
		if m.Command == "" {
			return inputErr("enter the program to run")
		}
		m.URL, m.Headers = "", nil
	} else {
		if !strings.HasPrefix(m.URL, "http://") && !strings.HasPrefix(m.URL, "https://") {
			return inputErr("the address must start with http:// or https://")
		}
		m.Command, m.Args, m.Env = "", nil, nil
	}
	if m.Access != MCPAccessEveryone {
		m.Access = MCPAccessAdmins
	}
	for k := range m.Headers {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, " :\r\n") {
			return inputErr("bad header name %q", k)
		}
	}
	for k := range m.Env {
		if k == "" || strings.ContainsAny(k, "= \n") {
			return inputErr("bad environment variable name %q", k)
		}
	}
	var keep []string
	for _, t := range m.Tools {
		if t = strings.TrimSpace(t); t != "" {
			keep = append(keep, t)
		}
	}
	m.Tools = keep
	m.TimeoutSec = max(0, min(m.TimeoutSec, 600))
	return nil
}

func (m MCPServer) clientConfig() mcpclient.Config {
	return mcpclient.Config{Transport: m.Transport, URL: m.URL, Headers: m.Headers, Command: m.Command, Args: m.Args, Env: m.Env}
}

// Redacted is what admins see: header and environment names, not values.
func (m MCPServer) Redacted() map[string]any {
	keys := func(mp map[string]string) []string {
		out := []string{}
		for k := range mp {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	return map[string]any{
		"name": m.Name, "label": m.Label, "transport": m.Transport, "url": m.URL,
		"headers": keys(m.Headers), "command": m.Command, "args": m.Args, "env": keys(m.Env),
		"enabled": m.Enabled, "access": m.Access, "timeout_sec": m.TimeoutSec, "tools": m.Tools,
		"updated_at": m.UpdatedAt,
	}
}

// SetMCPStdio allows MCP servers that are programs this server starts.
func (s *Service) SetMCPStdio(on bool) { s.mcpState().stdioOK.Store(on) }

// MCPStdioAllowed reports whether -mcp-stdio is on.
func (s *Service) MCPStdioAllowed() bool { return s.mcpState().stdioOK.Load() }

// MCPServers lists the servers that have been added.
func (s *Service) MCPServers() []MCPServer {
	var out []MCPServer
	for k, v := range s.settingValues() {
		if !strings.HasPrefix(k, mcpServerPrefix) || v == "" {
			continue
		}
		var m MCPServer
		if json.Unmarshal([]byte(v), &m) == nil && m.Name != "" {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// MCPServerByName finds one.
func (s *Service) MCPServerByName(name string) (MCPServer, bool) {
	v := s.settingValues()[mcpServerPrefix+name]
	if v == "" {
		return MCPServer{}, false
	}
	var m MCPServer
	return m, json.Unmarshal([]byte(v), &m) == nil && m.Name != ""
}

// keepSecrets fills in header and environment values left empty with the
// saved ones (the browser never sees them, so it sends them back empty).
func (s *Service) keepSecrets(m *MCPServer) {
	old, ok := s.MCPServerByName(strings.ToLower(strings.TrimSpace(m.Name)))
	if !ok {
		return
	}
	transport := m.Transport
	if transport == "" {
		transport = "http"
	}
	sameTarget := old.Transport == transport && (transport == "stdio" && old.Command == strings.TrimSpace(m.Command) ||
		transport != "stdio" && sameServer(old.URL, strings.TrimSpace(m.URL)))
	if !sameTarget {
		return // a key for one server is never sent to another
	}
	for k, v := range m.Headers {
		if v == "" {
			m.Headers[k] = old.Headers[k]
		}
	}
	for k, v := range m.Env {
		if v == "" {
			m.Env[k] = old.Env[k]
		}
	}
}

// SaveMCPServer adds or changes a server. Empty header and environment
// values keep the saved ones.
func (s *Service) SaveMCPServer(ctx context.Context, m MCPServer) (MCPServer, error) {
	s.keepSecrets(&m)
	if err := m.normalize(s.MCPStdioAllowed()); err != nil {
		return MCPServer{}, err
	}
	m.UpdatedAt = time.Now().UTC()
	b, _ := json.Marshal(m)
	if err := s.store.SetSetting(ctx, mcpServerPrefix+m.Name, string(b)); err != nil {
		return MCPServer{}, err
	}
	s.forgetSettings()
	s.mcpState().drop(m.Name) // reconnect with the new settings
	return m, nil
}

// DeleteMCPServer removes a server (bots that had it just lose its tools).
func (s *Service) DeleteMCPServer(ctx context.Context, name string) error {
	if _, ok := s.MCPServerByName(name); !ok {
		return ErrNotFound
	}
	if err := s.store.SetSetting(ctx, mcpServerPrefix+name, ""); err != nil {
		return err
	}
	s.forgetSettings()
	s.mcpState().drop(name)
	return nil
}

// MCPToolInfo describes a tool for the admin page.
type MCPToolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Offered     bool   `json:"offered"` // passes the allow-list
}

// CheckMCPServer connects (with the given settings, saved or not) and lists
// its tools.
func (s *Service) CheckMCPServer(ctx context.Context, m MCPServer) (mcpclient.ServerInfo, []MCPToolInfo, error) {
	s.keepSecrets(&m)
	if err := m.normalize(s.MCPStdioAllowed()); err != nil {
		return mcpclient.ServerInfo{}, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, min(m.timeout(), 30*time.Second))
	defer cancel()
	c, err := mcpclient.Dial(ctx, m.clientConfig(), mcpHTTPClient(m), s.log.Printf)
	if err != nil {
		return mcpclient.ServerInfo{}, nil, err
	}
	defer c.Close()
	list, err := c.Tools(ctx)
	if err != nil {
		return c.Info, nil, err
	}
	out := make([]MCPToolInfo, 0, len(list))
	for _, t := range list {
		out = append(out, MCPToolInfo{Name: t.Name, Description: firstLine(t.Description, 200), Offered: m.offers(t.Name)})
	}
	s.mcpState().drop(m.Name) // next use fetches the list again
	return c.Info, out, nil
}

func (m MCPServer) offers(tool string) bool {
	if len(m.Tools) == 0 {
		return true
	}
	for _, t := range m.Tools {
		if t == tool {
			return true
		}
	}
	return false
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}

func mcpHTTPClient(m MCPServer) *http.Client {
	return &http.Client{Timeout: m.timeout() + 5*time.Second}
}

// BotUsesAdminMCP reports whether a bot has an admins-only MCP server.
func (s *Service) BotUsesAdminMCP(b *Bot) bool {
	for _, name := range b.MCPServers {
		if m, ok := s.MCPServerByName(name); !ok || m.AdminsOnly() {
			return true
		}
	}
	return false
}

// AdminMCPAdded lists admins-only servers b has that old didn't (what a
// non-admin may not add).
func (s *Service) AdminMCPAdded(b *Bot, old *Bot) []string {
	had := map[string]bool{}
	if old != nil {
		for _, n := range old.MCPServers {
			had[n] = true
		}
	}
	var out []string
	for _, name := range b.MCPServers {
		if had[name] {
			continue
		}
		if m, ok := s.MCPServerByName(name); !ok || m.AdminsOnly() {
			out = append(out, name)
		}
	}
	return out
}

// ---------------------------------------------------------------- connections

type mcpConn struct {
	mu      sync.Mutex
	client  *mcpclient.Client
	key     string // the settings it was made with
	tools   []mcpclient.Tool
	toolsAt time.Time
	used    time.Time
}

type mcpConns struct {
	mu      sync.Mutex
	conns   map[string]*mcpConn
	stdioOK atomic.Bool
	reaper  sync.Once
}

func (s *Service) mcpState() *mcpConns {
	s.mcpOnce.Do(func() { s.mcp = &mcpConns{conns: map[string]*mcpConn{}} })
	return s.mcp
}

func (c *mcpConns) get(name string) *mcpConn {
	c.mu.Lock()
	defer c.mu.Unlock()
	cn := c.conns[name]
	if cn == nil {
		cn = &mcpConn{}
		c.conns[name] = cn
	}
	return cn
}

func (c *mcpConns) drop(name string) {
	c.mu.Lock()
	cn := c.conns[name]
	delete(c.conns, name)
	c.mu.Unlock()
	if cn != nil {
		cn.mu.Lock()
		cn.closeLocked()
		cn.mu.Unlock()
	}
}

// CloseMCP ends every connection (stops programs); for shutdown and tests.
func (s *Service) CloseMCP() {
	st := s.mcpState()
	st.mu.Lock()
	names := make([]string, 0, len(st.conns))
	for n := range st.conns {
		names = append(names, n)
	}
	st.mu.Unlock()
	for _, n := range names {
		st.drop(n)
	}
}

func (cn *mcpConn) closeLocked() {
	if cn.client != nil {
		cn.client.Close()
		cn.client, cn.tools = nil, nil
	}
}

func configKey(m MCPServer) string {
	m.UpdatedAt, m.Label, m.Enabled, m.Access = time.Time{}, "", false, ""
	b, _ := json.Marshal(m)
	return string(b)
}

// startReaper closes connections nobody used for a while (stopping idle
// programs).
func (s *Service) startMCPReaper() {
	st := s.mcpState()
	st.reaper.Do(func() {
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for range t.C {
				st.mu.Lock()
				var idle []string
				for n, cn := range st.conns {
					if cn.mu.TryLock() {
						if cn.client != nil && time.Since(cn.used) > mcpIdleClose {
							idle = append(idle, n)
						}
						cn.mu.Unlock()
					}
				}
				st.mu.Unlock()
				for _, n := range idle {
					st.drop(n)
				}
			}
		}()
	})
}

// withClient runs fn with a connection to m, connecting (again) when needed.
// A call that fails because the connection broke is tried once more on a
// new one.
func (s *Service) withClient(ctx context.Context, m MCPServer, fn func(*mcpclient.Client) error) error {
	s.startMCPReaper()
	cn := s.mcpState().get(m.Name)
	cn.mu.Lock()
	defer cn.mu.Unlock()
	key := configKey(m)
	for attempt := 0; ; attempt++ {
		if cn.client == nil || cn.key != key {
			cn.closeLocked()
			dctx, cancel := context.WithTimeout(ctx, min(m.timeout(), 30*time.Second))
			c, err := mcpclient.Dial(dctx, m.clientConfig(), mcpHTTPClient(m), s.log.Printf)
			cancel()
			if err != nil {
				return err
			}
			cn.client, cn.key = c, key
		}
		cn.used = time.Now()
		err := fn(cn.client)
		var rpcErr *mcpclient.RPCError
		if err == nil || errors.As(err, &rpcErr) || ctx.Err() != nil || attempt > 0 {
			return err
		}
		s.log.Printf("mcp %s: %v; connecting again", m.Name, err)
		cn.closeLocked()
	}
}

func (s *Service) mcpTools(ctx context.Context, m MCPServer) ([]mcpclient.Tool, error) {
	cn := s.mcpState().get(m.Name)
	cn.mu.Lock()
	if cn.client != nil && cn.key == configKey(m) && time.Since(cn.toolsAt) < mcpToolsTTL {
		list := cn.tools
		cn.mu.Unlock()
		return list, nil
	}
	cn.mu.Unlock()
	var list []mcpclient.Tool
	err := s.withClient(ctx, m, func(c *mcpclient.Client) error {
		var err error
		list, err = c.Tools(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	cn.mu.Lock()
	cn.tools, cn.toolsAt = list, time.Now()
	cn.mu.Unlock()
	return list, nil
}

// ---------------------------------------------------------------- bot tools

var toolNameClean = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func mcpToolName(server, tool string) string {
	n := "mcp_" + strings.ReplaceAll(server, "-", "_") + "_" + toolNameClean.ReplaceAllString(tool, "_")
	if len(n) > 64 {
		n = n[:64]
	}
	return n
}

// mcpBotTools adds the tools of the bot's MCP servers. Admins-only servers
// are skipped on turns an admin didn't start.
func (s *Service) mcpBotTools(ctx context.Context, b Bot, set map[string]tools.Tool, defs []llm.ToolDef) []llm.ToolDef {
	if len(b.MCPServers) == 0 {
		return defs
	}
	adminTurn := !untrusted(ctx) && !isAutoTurn(ctx)
	for _, name := range b.MCPServers {
		m, ok := s.MCPServerByName(name)
		if !ok || !m.Enabled || (m.AdminsOnly() && !adminTurn) {
			continue
		}
		if m.Transport == "stdio" && !s.MCPStdioAllowed() {
			continue
		}
		lctx, cancel := context.WithTimeout(ctx, min(m.timeout(), 20*time.Second))
		list, err := s.mcpTools(lctx, m)
		cancel()
		if err != nil {
			s.log.Printf("mcp %s: listing tools: %v", m.Name, err)
			continue // the bot answers without them
		}
		for _, t := range list {
			if !m.offers(t.Name) {
				continue
			}
			full := mcpToolName(m.Name, t.Name)
			if _, dup := set[full]; dup {
				continue
			}
			schema := t.InputSchema
			if schema == nil || schema["type"] != "object" {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			desc := strings.TrimSpace(t.Description)
			if len(desc) > 1000 {
				desc = desc[:1000] + "…"
			}
			desc = fmt.Sprintf("[%s] %s", m.DisplayName(), desc)
			rt := &mcpRemoteTool{svc: s, server: m.Name, tool: t.Name, full: full, desc: desc, schema: schema}
			set[full] = rt
			defs = append(defs, llm.ToolDef{Name: full, Description: desc, Parameters: schema})
		}
	}
	return defs
}

// mcpRemoteTool is a tool of another MCP server.
type mcpRemoteTool struct {
	svc    *Service
	server string
	tool   string
	full   string
	desc   string
	schema map[string]any
}

func (t *mcpRemoteTool) Name() string                { return t.full }
func (t *mcpRemoteTool) Description() string         { return t.desc }
func (t *mcpRemoteTool) InputSchema() map[string]any { return t.schema }
func (t *mcpRemoteTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}

func (t *mcpRemoteTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	m, ok := t.svc.MCPServerByName(t.server)
	if !ok || !m.Enabled {
		return tools.Result{}, fmt.Errorf("the %s MCP server isn't available any more", t.server)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if !json.Valid(raw) {
		return tools.Result{}, errors.New("the arguments must be a JSON object")
	}
	ctx, cancel := context.WithTimeout(ctx, m.timeout())
	defer cancel()
	var res mcpclient.CallResult
	err := t.svc.withClient(ctx, m, func(c *mcpclient.Client) error {
		var err error
		res, err = c.Call(ctx, t.tool, raw)
		return err
	})
	if err != nil {
		return tools.Result{}, fmt.Errorf("%s: %v", m.DisplayName(), err)
	}
	out := mcpResultText(res)
	if res.IsError {
		return tools.Result{}, errors.New(out)
	}
	return tools.Result{Output: out}, nil
}

// mcpResultText turns a tool's result into text for the model.
func mcpResultText(res mcpclient.CallResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		switch c.Type {
		case "text":
			sb.WriteString(c.Text)
		case "image":
			sb.WriteString("(the tool returned a picture, which can't be shown here)")
		case "audio":
			sb.WriteString("(the tool returned audio, which can't be played here)")
		case "resource_link":
			fmt.Fprintf(&sb, "(link: %s %s)", c.Name, c.URI)
		case "resource":
			var r struct {
				URI  string `json:"uri"`
				Text string `json:"text"`
			}
			if json.Unmarshal(c.Resource, &r) == nil && r.Text != "" {
				sb.WriteString(r.Text)
			} else {
				fmt.Fprintf(&sb, "(resource %s)", r.URI)
			}
		}
	}
	if sb.Len() == 0 && len(res.StructuredContent) > 0 {
		sb.Write(res.StructuredContent)
	}
	out := sb.String()
	if out == "" {
		out = "(no output)"
	}
	if len(out) > mcpMaxResult {
		out = out[:mcpMaxResult] + "\n…(cut short)"
	}
	return out
}
