package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	c := Config{Provider: ProviderSearXNG, URL: "http://172.21.5.95:8080/"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.URL != "http://172.21.5.95:8080" || c.Results != 5 || c.SafeSearch != "moderate" || c.TimeoutSec != 15 {
		t.Fatalf("defaults %+v", c)
	}
	for _, bad := range []Config{{Provider: "google"}, {Provider: ProviderBrave}, {Provider: ProviderSearXNG, URL: "ftp://x"},
		{Provider: ProviderTavily, APIKey: "k", Results: 50}, {Provider: ProviderTavily, APIKey: "k", SafeSearch: "maybe"}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestProviders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search": // SearXNG
			if r.URL.Query().Get("format") != "json" || r.URL.Query().Get("safesearch") != "1" {
				w.WriteHeader(403)
				return
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"results": []any{
				map[string]any{"title": "Go <b>1.25</b> released", "url": "https://go.dev/blog/go1.25", "content": "Today the Go team…", "publishedDate": "2025-08-12T00:00:00"},
				map[string]any{"title": "dup", "url": "https://go.dev/blog/go1.25"},
				map[string]any{"title": "bad", "url": "javascript:alert(1)"},
			}}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		case r.URL.Path == "/brave":
			if r.Header.Get("X-Subscription-Token") != "bk" {
				w.WriteHeader(401)
				return
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"web": map[string]any{"results": []any{map[string]any{"title": "B", "url": "https://b.example", "description": "brave hit"}}}}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		case r.URL.Path == "/tavily":
			if r.Header.Get("Authorization") != "Bearer tk" {
				w.WriteHeader(401)
				return
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"title": "T", "url": "https://t.example", "content": "tavily hit"}}}); err != nil {
				t.Errorf("json.NewEncoder(w).Encode: %v", err)
			}
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	c := Config{Provider: ProviderSearXNG, URL: srv.URL}
	if err := c.Validate(); err != nil {
		t.Fatalf("c.Validate: %v", err)
	}
	res, err := New(c).Search(ctx, "go release")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Title != "Go 1.25 released" || res[0].Date != "2025-08-12" {
		t.Fatalf("searxng %+v", res)
	}
	c.SafeSearch = "off"
	if _, err := New(c).Search(ctx, "x"); err == nil || !strings.Contains(err.Error(), "settings.yml") {
		t.Fatalf("json format hint: %v", err)
	}

	b := Config{Provider: ProviderBrave, APIKey: "bk"}
	if err := b.Validate(); err != nil {
		t.Fatalf("b.Validate: %v", err)
	}
	bc := New(b)
	bc.BraveURL = srv.URL + "/brave"
	if res, err := bc.Search(ctx, "x"); err != nil || res[0].Snippet != "brave hit" {
		t.Fatalf("brave %v %v", res, err)
	}
	b.APIKey = "wrong"
	bc = New(b)
	bc.BraveURL = srv.URL + "/brave"
	if _, err := bc.Search(ctx, "x"); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("brave key: %v", err)
	}

	tv := Config{Provider: ProviderTavily, APIKey: "tk"}
	if err := tv.Validate(); err != nil {
		t.Fatalf("tv.Validate: %v", err)
	}
	tc := New(tv)
	tc.TavilyURL = srv.URL + "/tavily"
	if res, err := tc.Search(ctx, "x"); err != nil || res[0].URL != "https://t.example" {
		t.Fatalf("tavily %v %v", res, err)
	}
}

func TestReadPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/article":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if _, err := w.Write([]byte(`<html><head><title>Tide &amp; Time</title><script>var x = "<p>nope</p>";</script></head>
<body><nav>Home | About</nav><main><h1>Tides</h1><p>The tide turns <b>twice</b> a day.</p>` + strings.Repeat("<p>More about tides.</p>", 40) + `</main><footer>(c) 2026</footer></body></html>`)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		case "/hop":
			http.Redirect(w, r, "http://127.0.0.1:1/secret", http.StatusFound)
		case "/pdf":
			w.Header().Set("Content-Type", "application/pdf")
			if _, err := w.Write([]byte("%PDF")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		}
	}))
	defer srv.Close()
	c := New(Config{TimeoutSec: 5})

	// Private addresses are refused, directly and by redirect.
	if _, err := c.ReadPage(context.Background(), srv.URL+"/article"); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("read a loopback page: %v", err)
	}
	for _, u := range []string{"http://localhost/", "http://router/", "http://[::1]/", "http://169.254.169.254/latest/meta-data", "file:///etc/passwd", "http://10.0.0.1/"} {
		if _, err := c.ReadPage(context.Background(), u); err == nil {
			t.Errorf("read %s", u)
		}
	}

	AllowPrivate = true
	defer func() { AllowPrivate = false }()
	p, err := c.ReadPage(context.Background(), srv.URL+"/article")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Tide & Time" || !strings.Contains(p.Text, "The tide turns twice a day.") || strings.Contains(p.Text, "nope") || strings.Contains(p.Text, "Home | About") {
		t.Fatalf("page %+v", p)
	}
	if _, err := c.ReadPage(context.Background(), srv.URL+"/pdf"); err == nil || !strings.Contains(err.Error(), "application/pdf") {
		t.Fatalf("pdf: %v", err)
	}
	if !blockedIP(mustAddr("192.168.1.5")) || !blockedIP(mustAddr("::ffff:10.0.0.1")) || blockedIP(mustAddr("93.184.216.34")) {
		t.Fatal("address checks")
	}
}

func mustAddr(s string) netip.Addr { return netip.MustParseAddr(s) }

func TestCheckLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/here":
			if _, err := w.Write([]byte("hello")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		case "/nohead":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if _, err := w.Write([]byte("hello")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		case "/private":
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if CheckLink(ctx, srv.URL+"/here", 5*time.Second) != LinkUnknown {
		t.Fatal("a private address was checked") // AllowPrivate is off
	}
	AllowPrivate = true
	defer func() { AllowPrivate = false }()
	for path, want := range map[string]string{"/here": LinkOK, "/nohead": LinkOK, "/gone": LinkBroken, "/private": LinkUnknown} {
		if got := CheckLink(ctx, srv.URL+path, 5*time.Second); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	if CheckLink(ctx, "ftp://x.example/y", time.Second) != LinkBroken {
		t.Error("ftp link")
	}
}
