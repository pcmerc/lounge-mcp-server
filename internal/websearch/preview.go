package websearch

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Link previews: a page's title, description and picture, from its <title>
// and Open Graph / Twitter meta tags. Same safety as reading pages: public
// addresses only, checked on every connection.

// Preview is what a link card shows.
type Preview struct {
	URL         string `json:"url"` // after redirects
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Site        string `json:"site,omitempty"`
	Image       string `json:"-"` // the picture's address (fetched separately)
}

var (
	metaTagRe   = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	attrRe      = regexp.MustCompile(`(?is)([a-z:-]+)\s*=\s*("([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	titleTagRe  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	headEndRe   = regexp.MustCompile(`(?i)</head>|<body`)
	spaceRe     = regexp.MustCompile(`\s+`)
	errNotHTML  = errors.New("not a web page")
	maxPreviewB = 512 << 10
)

// checkURL refuses addresses that aren't public web pages.
func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("that isn't a web address")
	}
	if ip, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil && !AllowPrivate && blockedIP(ip) {
		return nil, errBlocked
	}
	if h := strings.ToLower(u.Hostname()); !AllowPrivate && (h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || !strings.Contains(h, ".")) {
		return nil, errBlocked
	}
	u.Fragment = ""
	return u, nil
}

func get(ctx context.Context, u *url.URL, accept string, limit int64) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Lounge/1.0; link preview)")
	req.Header.Set("Accept", accept)
	resp, err := pageClient(10 * time.Second).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return resp, b, err
}

// FetchPreview reads a page's preview.
func FetchPreview(ctx context.Context, raw string) (Preview, error) {
	u, err := checkURL(raw)
	if err != nil {
		return Preview{}, err
	}
	resp, body, err := get(ctx, u, "text/html,application/xhtml+xml;q=0.9", int64(maxPreviewB))
	if err != nil {
		return Preview{}, err
	}
	ctype, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if ctype != "text/html" && ctype != "application/xhtml+xml" {
		return Preview{}, errNotHTML
	}
	page := string(body)
	if loc := headEndRe.FindStringIndex(page); loc != nil {
		page = page[:loc[0]]
	}
	if !utf8.ValidString(page) {
		page = strings.ToValidUTF8(page, "")
	}
	meta := map[string]string{}
	for _, tag := range metaTagRe.FindAllString(page, 200) {
		attrs := map[string]string{}
		for _, a := range attrRe.FindAllStringSubmatch(tag, -1) {
			attrs[strings.ToLower(a[1])] = a[3] + a[4] + a[5]
		}
		key := strings.ToLower(attrs["property"])
		if key == "" {
			key = strings.ToLower(attrs["name"])
		}
		if key != "" && attrs["content"] != "" {
			if _, have := meta[key]; !have {
				meta[key] = attrs["content"]
			}
		}
	}
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(meta[k]); v != "" {
				return v
			}
		}
		return ""
	}
	p := Preview{URL: resp.Request.URL.String()}
	p.Title = first("og:title", "twitter:title")
	if p.Title == "" {
		if m := titleTagRe.FindStringSubmatch(page); m != nil {
			p.Title = m[1]
		}
	}
	p.Description = first("og:description", "twitter:description", "description")
	p.Site = first("og:site_name")
	if p.Site == "" {
		p.Site = strings.TrimPrefix(resp.Request.URL.Hostname(), "www.")
	}
	clean := func(s string, n int) string {
		s = strings.TrimSpace(spaceRe.ReplaceAllString(html.UnescapeString(s), " "))
		if r := []rune(s); len(r) > n {
			s = string(r[:n-1]) + "…"
		}
		return s
	}
	p.Title, p.Description, p.Site = clean(p.Title, 200), clean(p.Description, 300), clean(p.Site, 80)
	if img := first("og:image:secure_url", "og:image", "twitter:image", "twitter:image:src"); img != "" {
		if ref, err := url.Parse(html.UnescapeString(img)); err == nil {
			p.Image = resp.Request.URL.ResolveReference(ref).String()
		}
	}
	if p.Title == "" {
		return Preview{}, errors.New("the page has no title")
	}
	return p, nil
}

// FetchImage downloads a preview picture (up to limit bytes).
func FetchImage(ctx context.Context, raw string, limit int64) ([]byte, error) {
	u, err := checkURL(raw)
	if err != nil {
		return nil, err
	}
	resp, body, err := get(ctx, u, "image/png,image/jpeg,image/webp,image/gif;q=0.8", limit+1)
	if err != nil {
		return nil, err
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/") {
		return nil, errors.New("not a picture")
	}
	if int64(len(body)) > limit {
		return nil, errors.New("picture too big")
	}
	return body, nil
}
