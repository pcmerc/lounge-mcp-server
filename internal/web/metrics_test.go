package web

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func scrape(t *testing.T, r *rig, token string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", r.ts.URL+"/metrics", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestMetrics(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	if status, _ := scrape(t, r, ""); status != 401 {
		t.Fatalf("no token: %d", status)
	}
	if status, _ := scrape(t, r, "lmt_made-up"); status != 401 {
		t.Fatalf("a made-up token: %d", status)
	}
	if _, e := bo.rpc("adminMakeMetricsToken", map[string]any{"name": "prom"}); e == nil {
		t.Fatal("a person made a monitoring token")
	}
	out := ann.must("adminMakeMetricsToken", map[string]any{"name": "Prometheus"})
	secret := out["secret"].(string)
	if !strings.HasPrefix(secret, "lmt_") || len(secret) < 40 {
		t.Fatalf("%q", secret)
	}
	// Only a hash is kept: the secret isn't in what's listed or stored.
	list := ann.must("adminMetricsTokens", nil)
	recs, _ := r.svc.Store().Records(t.Context(), "metricstoken", "")
	for k, v := range recs {
		if strings.Contains(k+v, secret) {
			t.Fatal("the token itself was stored")
		}
	}
	if strings.Contains(strings.Join([]string{list["tokens"].([]any)[0].(map[string]any)["id"].(string)}, ""), secret) {
		t.Fatal("secret listed")
	}
	ann.must("bootstrap", nil)
	ann.rpc("noSuchMethod<script>", nil)
	status, body := scrape(t, r, secret)
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	for _, want := range []string{`lounge_rpc_calls_total{method="bootstrap",outcome="ok"}`, `lounge_rpc_calls_total{method="unknown",outcome="error"}`,
		`lounge_http_requests_total{route="POST /ui/rpc",code="2xx"}`, `lounge_build_info{`, `lounge_metrics_unauthorized_total 2`, "lounge_live_streams 0"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, "noSuchMethod") || strings.Contains(body, `"ann"`) || strings.Contains(body, "bo\"") {
		t.Fatal("what people sent, or who they are, shows up in the metrics")
	}
	// Deleted: stops working at once.
	id := list["tokens"].([]any)[0].(map[string]any)["id"].(string)
	ann.must("adminDeleteMetricsToken", map[string]any{"id": id})
	if status, _ := scrape(t, r, secret); status != 401 {
		t.Fatalf("a deleted token still works: %d", status)
	}
	// Guessing gets an address shut out for a while.
	for i := 0; i < 25; i++ {
		scrape(t, r, "lmt_guess")
	}
	if status, _ := scrape(t, r, "lmt_guess"); status != 429 {
		t.Fatalf("guessing isn't limited: %d", status)
	}
}

func TestHealth(t *testing.T) {
	r := newRig(t)
	ts := r.gw.HealthHandler()
	rec := &fakeRec{h: http.Header{}}
	req, _ := http.NewRequest("GET", "/healthz", nil)
	ts.ServeHTTP(rec, req)
	if rec.code != 0 && rec.code != 200 || strings.TrimSpace(rec.body.String()) != "ok" {
		t.Fatalf("%d %q", rec.code, rec.body.String())
	}
}

type fakeRec struct {
	h    http.Header
	code int
	body strings.Builder
}

func (f *fakeRec) Header() http.Header         { return f.h }
func (f *fakeRec) WriteHeader(c int)           { f.code = c }
func (f *fakeRec) Write(b []byte) (int, error) { return f.body.Write(b) }
