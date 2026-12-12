package web

// Monitoring.
//
//	GET /metrics  Prometheus text format, for a token an admin made
//	              (Authorization: Bearer lmt_…). No token, no numbers.
//	GET /healthz  open: 200 "ok" when the database answers, 503 if not.
//	              Nothing else (no version, no names).
//
// The numbers are about the server, never about people: no user names,
// conversation ids or message text, and labels come from fixed lists
// (routes, RPC method names, the admins' provider and model names), each
// capped so a flood of odd values can't grow them without end.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["adminMetricsTokens"] = adminMethod((*Gateway).adminMetricsTokens)
	methods["adminMakeMetricsToken"] = adminMethod((*Gateway).adminMakeMetricsToken)
	methods["adminDeleteMetricsToken"] = adminMethod((*Gateway).adminDeleteMetricsToken)
	sensitiveMethods["adminMakeMetricsToken"] = true // a key to the server's numbers
}

const maxSeries = 500 // per metric: past it, new label values count as "other"

var (
	httpBuckets  = []float64{0.005, 0.025, 0.1, 0.25, 1, 2.5, 10}
	modelBuckets = []float64{0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}
)

type histo struct {
	counts []uint64 // per bucket, not cumulative
	sum    float64
	n      uint64
}

func (h *histo) observe(buckets []float64, v float64) {
	if h.counts == nil {
		h.counts = make([]uint64, len(buckets))
	}
	for i, b := range buckets {
		if v <= b {
			h.counts[i]++
			break
		}
	}
	h.sum += v
	h.n++
}

// family: one metric's series, by their label values.
type family[T any] struct {
	m map[string]*T
}

func (f *family[T]) get(labels ...string) *T {
	if f.m == nil {
		f.m = map[string]*T{}
	}
	key := strings.Join(labels, "\x00")
	if v, ok := f.m[key]; ok {
		return v
	}
	if len(f.m) >= maxSeries {
		for i := range labels {
			labels[i] = "other"
		}
		key = strings.Join(labels, "\x00")
		if v, ok := f.m[key]; ok {
			return v
		}
	}
	v := new(T)
	f.m[key] = v
	return v
}

type counter struct{ n uint64 }

type metrics struct {
	mu          sync.Mutex
	httpReqs    family[counter] // route, code class
	httpDur     family[histo]   // route
	rpcCalls    family[counter] // method, outcome
	modelCalls  family[counter] // provider, model, outcome
	modelDur    family[histo]   // provider, model
	modelTokens family[counter] // provider, model, direction
	signIns     family[counter] // how, result
	scrapeFails uint64
}

func (m *metrics) model(c chat.ModelCall) {
	model := c.Model
	if model == "" {
		model = "default"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.modelCalls.get(c.Provider, model, c.Outcome).n++
	if c.Outcome == "ok" {
		m.modelDur.get(c.Provider, model).observe(modelBuckets, c.Took.Seconds())
	}
	m.modelTokens.get(c.Provider, model, "input").n += uint64(max(c.In, 0))
	m.modelTokens.get(c.Provider, model, "output").n += uint64(max(c.Out, 0))
}

func (m *metrics) rpc(method string, known bool, err *mcp.Error) {
	if !known {
		method = "unknown" // (what people send isn't a label)
	}
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	m.mu.Lock()
	m.rpcCalls.get(method, outcome).n++
	m.mu.Unlock()
}

func (m *metrics) signIn(how string, ok bool) {
	switch how {
	case "password", "passkey", "sso", "invitation", "two-step":
	default:
		how = "other"
	}
	result := "ok"
	if !ok {
		result = "refused"
	}
	m.mu.Lock()
	m.signIns.get(how, result).n++
	m.mu.Unlock()
}

// statusWriter notes the status code; Flush and Unwrap keep streaming
// (events, OpenAI-style replies) working through it.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.code == 0 {
		s.code = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.code == 0 {
		s.code = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// countRequests wraps the lounge's routes: requests by route and status
// class, and how long they took (not for streams, which stay open).
func (g *Gateway) countRequests(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		mux.ServeHTTP(sw, r)
		route := r.Pattern // set by the mux: the route, never the address as sent
		if route == "" {
			route = "unmatched"
		}
		code := sw.code
		if code == 0 {
			code = http.StatusOK
		}
		class := fmt.Sprintf("%dxx", code/100)
		stream := strings.HasPrefix(sw.Header().Get("Content-Type"), "text/event-stream")
		g.metrics.mu.Lock()
		g.metrics.httpReqs.get(route, class).n++
		if !stream {
			g.metrics.httpDur.get(route).observe(httpBuckets, time.Since(started).Seconds())
		}
		g.metrics.mu.Unlock()
	})
}

// ---------------------------------------------------------------- endpoints

// HealthHandler: open to anyone (load balancers, uptime checks), so it
// says only whether the server can reach its database.
func (g *Gateway) HealthHandler() http.Handler {
	var mu sync.Mutex
	var at time.Time
	var last error
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		if time.Since(at) > 2*time.Second { // a busy checker doesn't become a load on the database
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			last = g.chat.Ping(ctx)
			cancel()
			at = time.Now()
			if last != nil {
				g.log.Printf("health: the database didn't answer: %v", last)
			}
		}
		err := last
		mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintln(w, "unavailable")
			return
		}
		fmt.Fprintln(w, "ok")
	})
}

func (g *Gateway) handleMetrics(w http.ResponseWriter, r *http.Request) {
	ip := g.clientIP(r)
	w.Header().Set("Cache-Control", "no-store")
	if g.metricsIPs.blocked(g.limitKey(r)) {
		w.Header().Set("Retry-After", "600")
		http.Error(w, "too many tries", http.StatusTooManyRequests)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !g.chat.CheckMetricsToken(r.Context(), strings.TrimSpace(token), ip) {
		g.metricsIPs.fail(g.limitKey(r))
		g.metrics.mu.Lock()
		g.metrics.scrapeFails++
		g.metrics.mu.Unlock()
		w.Header().Set("WWW-Authenticate", `Bearer realm="lounge metrics"`)
		http.Error(w, "a monitoring token is needed (Admin → Monitoring)", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(g.renderMetrics()))
}

// ---------------------------------------------------------------- the text

func esc(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func labelText(names []string, values []string) string {
	parts := make([]string, len(names))
	for i, n := range names {
		v := ""
		if i < len(values) {
			v = values[i]
		}
		parts[i] = n + `="` + esc(v) + `"`
	}
	return strings.Join(parts, ",")
}

func fmtFloat(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return fmt.Sprintf("%g", v)
}

type textOut struct{ strings.Builder }

func (t *textOut) head(name, kind, help string) {
	fmt.Fprintf(t, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

func sortedKeys[T any](m map[string]*T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (t *textOut) counters(name, help string, labels []string, f *family[counter]) {
	t.head(name, "counter", help)
	for _, k := range sortedKeys(f.m) {
		fmt.Fprintf(t, "%s{%s} %d\n", name, labelText(labels, strings.Split(k, "\x00")), f.m[k].n)
	}
}

func (t *textOut) histos(name, help string, labels []string, buckets []float64, f *family[histo]) {
	t.head(name, "histogram", help)
	for _, k := range sortedKeys(f.m) {
		h := f.m[k]
		lt := labelText(labels, strings.Split(k, "\x00"))
		var cum uint64
		for i, b := range buckets {
			if i < len(h.counts) {
				cum += h.counts[i]
			}
			fmt.Fprintf(t, "%s_bucket{%s,le=\"%s\"} %d\n", name, lt, fmtFloat(b), cum)
		}
		fmt.Fprintf(t, "%s_bucket{%s,le=\"+Inf\"} %d\n", name, lt, h.n)
		fmt.Fprintf(t, "%s_sum{%s} %g\n%s_count{%s} %d\n", name, lt, h.sum, name, lt, h.n)
	}
}

func (t *textOut) gauge(name, help string, v float64) {
	t.head(name, "gauge", help)
	fmt.Fprintf(t, "%s %g\n", name, v)
}

func (g *Gateway) renderMetrics() string {
	var t textOut
	g.metrics.mu.Lock()
	t.counters("lounge_http_requests_total", "HTTP requests by route and status class.", []string{"route", "code"}, &g.metrics.httpReqs)
	t.histos("lounge_http_request_duration_seconds", "How long HTTP requests took (streams left out).", []string{"route"}, httpBuckets, &g.metrics.httpDur)
	t.counters("lounge_rpc_calls_total", "Calls from the web page by method and outcome.", []string{"method", "outcome"}, &g.metrics.rpcCalls)
	t.counters("lounge_model_requests_total", "Requests to models by provider, model and outcome (ok, error, timeout, limit, canceled).", []string{"provider", "model", "outcome"}, &g.metrics.modelCalls)
	t.histos("lounge_model_request_duration_seconds", "How long successful model requests took.", []string{"provider", "model"}, modelBuckets, &g.metrics.modelDur)
	t.counters("lounge_model_tokens_total", "Tokens sent to and received from models.", []string{"provider", "model", "direction"}, &g.metrics.modelTokens)
	t.counters("lounge_signins_total", "Sign-ins by method and result.", []string{"how", "result"}, &g.metrics.signIns)
	t.head("lounge_metrics_unauthorized_total", "counter", "Requests to /metrics without a valid token.")
	fmt.Fprintf(&t, "lounge_metrics_unauthorized_total %d\n", g.metrics.scrapeFails)
	g.metrics.mu.Unlock()

	g.streams.mu.Lock()
	streams := 0
	for _, l := range g.streams.open {
		streams += len(l)
	}
	g.streams.mu.Unlock()
	t.gauge("lounge_live_streams", "Pages connected for live updates.", float64(streams))
	fetches, scripts := chat.BusySlots()
	t.gauge("lounge_plugin_fetches_running", "Plugin downloads running now (at most 3).", float64(fetches))
	t.gauge("lounge_skill_scripts_running", "Skill scripts running in throwaway containers now (at most 3).", float64(scripts))
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	t.gauge("lounge_goroutines", "Goroutines.", float64(runtime.NumGoroutine()))
	t.gauge("lounge_memory_heap_bytes", "Heap memory in use.", float64(ms.HeapAlloc))
	t.gauge("lounge_memory_sys_bytes", "Memory obtained from the system.", float64(ms.Sys))
	t.gauge("lounge_uptime_seconds", "Seconds since the server started.", time.Since(g.started).Seconds())
	t.head("lounge_build_info", "gauge", "The server's version.")
	fmt.Fprintf(&t, "lounge_build_info{%s} 1\n", labelText([]string{"version", "goversion"}, []string{g.version, runtime.Version()}))
	return t.String()
}

// ---------------------------------------------------------------- admin

func (g *Gateway) adminMetricsTokens(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	list := g.chat.MetricsTokens()
	if list == nil {
		list = []chat.MetricsToken{}
	}
	return map[string]any{"tokens": list}, nil
}

func (g *Gateway) adminMakeMetricsToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	t, secret, err := g.chat.MakeMetricsToken(ctx, p.Name, me.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s made the monitoring token %q", me.ID, t.Name)
	return map[string]any{"token": t, "secret": secret}, nil
}

func (g *Gateway) adminDeleteMetricsToken(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	t, err := g.chat.DeleteMetricsToken(ctx, p.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s deleted the monitoring token %q", me.ID, t.Name)
	return map[string]any{"ok": true}, nil
}
