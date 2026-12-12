package websearch

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mcpserver/internal/netproxy"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Reading pages for bots. The address comes from a model (which may have
// been talked into anything), so: http(s) only, public addresses only,
// checked on every connection (redirects too, and after DNS, so a name that
// resolves to 192.168.x.x is refused), at most 5 redirects, 2 MB, and the
// time limit.

const (
	maxPage     = 2 << 20
	maxPageText = 6000
)

// AllowPrivate lets tests read pages from 127.0.0.1. Never set it otherwise.
var AllowPrivate = false

var errBlocked = errors.New("that address is on a private network, so bots can't open it")

func blockedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, p := range []string{"100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "64:ff9b::/96"} {
		if netip.MustParsePrefix(p).Contains(ip) {
			return true
		}
	}
	return false
}

func pageClient(timeout time.Duration) *http.Client {
	// Through the outbound proxy when there is one (netproxy), with the
	// destination's addresses checked either way.
	g := netproxy.Guard{Timeout: 10 * time.Second, Check: func(ip netip.Addr) error {
		if !AllowPrivate && blockedIP(ip) {
			return errBlocked
		}
		return nil
	}}
	tr := &http.Transport{
		Proxy:                  g.Proxy,
		DialContext:            g.Dial,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  timeout,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return &http.Client{Transport: tr, Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("redirected to an address that isn't a web page")
		}
		return nil
	}}
}

// Page is a web page as text.
type Page struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// ReadPage fetches a page and returns its readable text.
func (c *Client) ReadPage(ctx context.Context, raw string) (Page, error) {
	return c.ReadPageUpTo(ctx, raw, maxPageText)
}

// MaxPageTextLong is as much of a page as research reads (it then keeps the
// passages that matter; see chat/research.go).
const MaxPageTextLong = 200000

// ReadPageUpTo is ReadPage keeping up to limit characters of text.
func (c *Client) ReadPageUpTo(ctx context.Context, raw string, limit int) (Page, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return Page{}, errors.New("that isn't a web address (http:// or https://)")
	}
	if ip, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil && !AllowPrivate && blockedIP(ip) {
		return Page{}, errBlocked
	}
	if h := strings.ToLower(u.Hostname()); !AllowPrivate && (h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || !strings.Contains(h, ".")) {
		return Page{}, errBlocked
	}
	u.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Lounge/1.0; +reading a page for a chat bot)")
	req.Header.Set("Accept", "text/html,text/plain;q=0.9,*/*;q=0.1")
	resp, err := pageClient(time.Duration(c.cfg.TimeoutSec) * time.Second).Do(req)
	if err != nil {
		if errors.Is(err, errBlocked) {
			return Page{}, errBlocked
		}
		return Page{}, fmt.Errorf("couldn't open the page: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return Page{}, fmt.Errorf("the page answered HTTP %d", resp.StatusCode)
	}
	ctype, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if ctype != "" && ctype != "text/html" && ctype != "text/plain" && ctype != "application/xhtml+xml" {
		return Page{}, fmt.Errorf("that's a %s file, not a page bots can read", ctype)
	}
	if cs := strings.ToLower(params["charset"]); cs != "" && cs != "utf-8" && cs != "utf8" && cs != "us-ascii" && cs != "iso-8859-1" {
		// Other encodings would come out garbled; say so rather than guess.
		return Page{}, fmt.Errorf("the page uses the %s character set, which bots can't read yet", cs)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return Page{}, fmt.Errorf("couldn't read the page: %w", err)
	}
	p := Page{URL: resp.Request.URL.String()}
	if ctype == "text/plain" {
		p.Text = clip(collapseLines(string(data)), limit)
		return p, nil
	}
	p.Title, p.Text = htmlText(string(data))
	p.Text = clip(p.Text, limit)
	if p.Text == "" {
		return p, errors.New("the page has no readable text (it may need JavaScript)")
	}
	return p, nil
}

var (
	dropRe    = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head|nav|footer|form|template|iframe)\b.*?</\s*(script|style|noscript|svg|head|nav|footer|form|template|iframe)\s*>`)
	titleRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	mainRe    = regexp.MustCompile(`(?is)<(main|article)\b[^>]*>(.*)</(main|article)>`)
	blockRe   = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/li|/h[1-6]|/tr|/section|/article|/blockquote|/pre)\b[^>]*>`)
	tagRe     = regexp.MustCompile(`(?s)<[^>]*>`)
	commentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// htmlText pulls a page's title and readable text out of its HTML: scripts,
// styles and navigation removed, the main or article part if there is one.
func htmlText(doc string) (string, string) {
	title := ""
	if m := titleRe.FindStringSubmatch(doc); m != nil {
		title = clip(collapse(html.UnescapeString(tagRe.ReplaceAllString(m[1], ""))), 200)
	}
	doc = commentRe.ReplaceAllString(doc, "")
	doc = dropRe.ReplaceAllString(doc, " ")
	if m := mainRe.FindStringSubmatch(doc); m != nil && len(m[2]) > 500 {
		doc = m[2]
	}
	doc = blockRe.ReplaceAllString(doc, "\n")
	doc = tagRe.ReplaceAllString(doc, " ")
	return title, collapseLines(html.UnescapeString(doc))
}

func stripTags(s string) string { return html.UnescapeString(tagRe.ReplaceAllString(s, "")) }

func collapseLines(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = collapse(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// Link check results.
const (
	LinkOK      = "ok"      // the page is there
	LinkBroken  = "broken"  // not found, or the site doesn't exist
	LinkUnknown = "unknown" // couldn't tell (the site blocks checks, or was slow)
)

// CheckLink reports whether a web address leads to a page, without reading
// it. Same rules as ReadPage: public addresses only.
func CheckLink(ctx context.Context, raw string, timeout time.Duration) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return LinkBroken
	}
	h := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(strings.Trim(h, "[]")); err == nil && !AllowPrivate && blockedIP(ip) {
		return LinkUnknown
	}
	if !AllowPrivate && (h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || !strings.Contains(h, ".")) {
		return LinkUnknown
	}
	u.Fragment = ""
	client := pageClient(timeout)
	try := func(method string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Lounge/1.0; +checking a link in a chat reply)")
		if method == http.MethodGet {
			req.Header.Set("Range", "bytes=0-1023")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // so the connection can be reused
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	code, err := try(http.MethodHead)
	if err == nil && (code == http.StatusMethodNotAllowed || code == http.StatusForbidden || code == http.StatusNotImplemented || code >= 500) {
		code, err = try(http.MethodGet) // some sites refuse HEAD
	}
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return LinkBroken // no such site
	case err != nil:
		return LinkUnknown
	case code == http.StatusNotFound || code == http.StatusGone:
		return LinkBroken
	case code < 400:
		return LinkOK
	}
	return LinkUnknown // 401/403/429/5xx: the site didn't let us look
}
