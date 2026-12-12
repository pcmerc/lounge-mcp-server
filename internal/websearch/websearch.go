// Package websearch lets bots look things up on the web: a search provider
// (SearXNG, which you can host yourself; Brave Search; or Tavily), and
// reading a result page as plain text.
//
// Pages are fetched for addresses a model chose, so they're treated as
// untrusted: only http(s), never to private, loopback or link-local
// addresses (checked on every connection, redirects included), with size and
// time limits. The search provider itself is set by an admin and may be on
// the local network (a SearXNG box, say).
package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpserver/internal/netguard"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	ProviderSearXNG = "searxng"
	ProviderBrave   = "brave"
	ProviderTavily  = "tavily"

	maxResults  = 10
	maxSnippet  = 400
	maxResponse = 4 << 20
)

// Config is the search service. Admins set it in the Lounge.
type Config struct {
	Provider   string `json:"provider"`
	URL        string `json:"url,omitempty"`     // SearXNG: its address, e.g. http://172.21.5.95:8080
	APIKey     string `json:"api_key,omitempty"` // Brave, Tavily; never sent back to the browser
	Results    int    `json:"results"`           // per search, 1-10 (default 5)
	SafeSearch string `json:"safe_search"`       // off, moderate (default), strict
	Language   string `json:"language,omitempty"`
	Pages      bool   `json:"pages"`           // bots may also open result pages
	TimeoutSec int    `json:"timeout_seconds"` // per request (default 15)
	// NoLinkCheck turns off checking links in bots' replies that didn't
	// come from a search (see chat/links.go).
	NoLinkCheck bool `json:"no_link_check,omitempty"`
}

// Validate checks the config and fills in defaults.
func (c *Config) Validate() error {
	if err := netguard.CheckURL(c.URL); err != nil {
		return err
	}
	switch c.Provider {
	case ProviderSearXNG:
		u, err := url.Parse(strings.TrimSpace(c.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return errors.New("enter SearXNG's address, e.g. http://172.21.5.95:8080")
		}
		c.URL = strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
		c.APIKey = ""
	case ProviderBrave, ProviderTavily:
		c.URL = ""
		if strings.TrimSpace(c.APIKey) == "" {
			return errors.New("enter the API key")
		}
		c.APIKey = strings.TrimSpace(c.APIKey)
	default:
		return errors.New("choose searxng, brave or tavily")
	}
	switch {
	case c.Results == 0:
		c.Results = 5
	case c.Results < 1 || c.Results > maxResults:
		return fmt.Errorf("results must be between 1 and %d", maxResults)
	}
	switch c.SafeSearch {
	case "":
		c.SafeSearch = "moderate"
	case "off", "moderate", "strict":
	default:
		return errors.New("safe search must be off, moderate or strict")
	}
	c.Language = strings.TrimSpace(c.Language)
	if len(c.Language) > 10 || strings.ContainsAny(c.Language, " /?&#") {
		return errors.New("language should be a code like en or en-US")
	}
	switch {
	case c.TimeoutSec == 0:
		c.TimeoutSec = 15
	case c.TimeoutSec < 2 || c.TimeoutSec > 120:
		return errors.New("the time limit must be 2 to 120 seconds")
	}
	return nil
}

// Redacted is what admins see: no API key.
func (c Config) Redacted() map[string]any {
	return map[string]any{"provider": c.Provider, "url": c.URL, "has_api_key": c.APIKey != "", "results": c.Results,
		"safe_search": c.SafeSearch, "language": c.Language, "pages": c.Pages, "timeout_seconds": c.TimeoutSec, "no_link_check": c.NoLinkCheck}
}

// Result is one search hit.
type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
	Date    string `json:"date,omitempty"`
}

// Client searches with one provider.
type Client struct {
	cfg  Config
	http *http.Client
	// BraveURL and TavilyURL are the providers' endpoints (tests change them).
	BraveURL, TavilyURL string
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second},
		BraveURL: "https://api.search.brave.com/res/v1/web/search", TavilyURL: "https://api.tavily.com/search"}
}

// Search runs a query.
func (c *Client) Search(ctx context.Context, query string) ([]Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("empty search")
	}
	if len(query) > 400 {
		query = query[:400]
	}
	var out []Result
	var err error
	switch c.cfg.Provider {
	case ProviderSearXNG:
		out, err = c.searxng(ctx, query)
	case ProviderBrave:
		out, err = c.brave(ctx, query)
	case ProviderTavily:
		out, err = c.tavily(ctx, query)
	default:
		return nil, errors.New("web search isn't set up")
	}
	if err != nil {
		return nil, err
	}
	var clean []Result
	seen := map[string]bool{}
	for _, r := range out {
		u, err := url.Parse(r.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || seen[r.URL] {
			continue
		}
		seen[r.URL] = true
		r.Title = clip(collapse(stripTags(r.Title)), 200)
		r.Snippet = clip(collapse(stripTags(r.Snippet)), maxSnippet)
		if r.Title == "" {
			r.Title = u.Host
		}
		clean = append(clean, r)
		if len(clean) == c.cfg.Results {
			break
		}
	}
	return clean, nil
}

func (c *Client) searxng(ctx context.Context, q string) ([]Result, error) {
	v := url.Values{"q": {q}, "format": {"json"}, "safesearch": {map[string]string{"off": "0", "moderate": "1", "strict": "2"}[c.cfg.SafeSearch]}}
	if c.cfg.Language != "" {
		v.Set("language", c.cfg.Language)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.URL+"/search?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var body struct {
		Results []struct {
			Title         string `json:"title"`
			URL           string `json:"url"`
			Content       string `json:"content"`
			PublishedDate string `json:"publishedDate"`
		} `json:"results"`
	}
	if err := c.do(req, "SearXNG", &body); err != nil {
		if strings.Contains(err.Error(), "HTTP 403") {
			return nil, errors.New("SearXNG refused JSON results: add json under search → formats in its settings.yml")
		}
		return nil, err
	}
	var out []Result
	for _, r := range body.Results {
		out = append(out, Result{Title: r.Title, URL: r.URL, Snippet: r.Content, Date: shortDate(r.PublishedDate)})
	}
	return out, nil
}

func (c *Client) brave(ctx context.Context, q string) ([]Result, error) {
	v := url.Values{"q": {q}, "count": {strconv.Itoa(c.cfg.Results)}, "safesearch": {c.cfg.SafeSearch}}
	if c.cfg.Language != "" {
		v.Set("search_lang", strings.SplitN(c.cfg.Language, "-", 2)[0])
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BraveURL+"?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Subscription-Token", c.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	var body struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Age         string `json:"age"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := c.do(req, "Brave Search", &body); err != nil {
		return nil, err
	}
	var out []Result
	for _, r := range body.Web.Results {
		out = append(out, Result{Title: r.Title, URL: r.URL, Snippet: r.Description, Date: r.Age})
	}
	return out, nil
}

func (c *Client) tavily(ctx context.Context, q string) ([]Result, error) {
	payload, _ := json.Marshal(map[string]any{"query": q, "max_results": c.cfg.Results, "search_depth": "basic"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TavilyURL, strings.NewReader(string(payload)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	var body struct {
		Results []struct {
			Title         string `json:"title"`
			URL           string `json:"url"`
			Content       string `json:"content"`
			PublishedDate string `json:"published_date"`
		} `json:"results"`
	}
	if err := c.do(req, "Tavily", &body); err != nil {
		return nil, err
	}
	var out []Result
	for _, r := range body.Results {
		out = append(out, Result{Title: r.Title, URL: r.URL, Snippet: r.Content, Date: shortDate(r.PublishedDate)})
	}
	return out, nil
}

func (c *Client) do(req *http.Request, name string, out any) error {
	req.Header.Set("User-Agent", "Lounge/1.0 (+web search for chat bots)")
	resp, err := c.http.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		return fmt.Errorf("can't reach %s: %w", name, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || (resp.StatusCode == http.StatusForbidden && name != "SearXNG"):
		return fmt.Errorf("%s rejected the API key", name)
	case resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("%s says there have been too many searches; try again later (or check your plan)", name)
	case resp.StatusCode >= 300:
		return fmt.Errorf("%s returned HTTP %d: %s", name, resp.StatusCode, clip(collapse(string(data)), 200))
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s sent an unexpected answer (is the address right?)", name)
	}
	return nil
}

func shortDate(s string) string {
	if len(s) >= 10 {
		if _, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return s[:10]
		}
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 { // don't split a UTF-8 character
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "…"
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }
