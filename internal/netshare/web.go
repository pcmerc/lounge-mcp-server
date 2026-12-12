package netshare

// What S3 and WebDAV share: an HTTP client that only goes where it's told.

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"mcpserver/internal/netproxy"
)

// httpClient: no redirects, refuses special addresses, and a time limit on
// connecting and on the answer's start. Internet-bound requests go through
// the outbound proxy when one is set (Admin → Outbound proxy); servers on
// your own network never do.
func httpClient() *http.Client {
	tr := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: DialLimit, Control: guardDial}).DialContext,
		TLSHandshakeTimeout:   DialLimit,
		ResponseHeaderTimeout: 60 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
		Proxy:                 netproxy.Proxy,
	}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// CheckEndpoint checks an S3 or WebDAV address: https, or http only for a
// server on your own network (a private or loopback address, a name without
// dots, or .local, .lan, .internal, .home.arpa), with no user, query or
// fragment.
func CheckEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("the address starts with https:// (or http:// on your own network)")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the address can't hold a user, a password or a query")
	}
	if err := guardHost(u.Hostname()); err != nil {
		return nil, err
	}
	if u.Scheme == "http" && !onOwnNetwork(u.Hostname()) {
		return nil, errors.New("use https for a server outside your own network: the password would travel unencrypted")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, nil
}

func onOwnNetwork(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.IsPrivate() || ip.IsLoopback()
	}
	if !strings.Contains(h, ".") || h == "localhost" {
		return true
	}
	for _, s := range []string{".local", ".lan", ".internal", ".home.arpa", ".localhost"} {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}
