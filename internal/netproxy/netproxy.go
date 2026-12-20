// Package netproxy decides which outbound connections go through a proxy.
//
// The proxy comes from the environment (HTTPS_PROXY, HTTP_PROXY, NO_PROXY,
// read once at start), unless an admin set one in the Lounge (or said to
// connect directly): the admin's choice wins.
//
// Only internet-bound connections use it. These always go direct:
//   - addresses on this machine or the local network (127.0.0.1, 10.x,
//     192.168.x, fd00::/8…), and names that only make sense there (a name
//     without a dot, or ending .local, .lan, .internal, .home.arpa,
//     .localhost);
//   - names that resolve only to such addresses (an Ollama at
//     ollama.example.com → 192.168.1.20), so local backends keep working;
//   - anything matching the NO_PROXY list.
//
// Clients that check where they connect (sign-in providers, plugin
// downloads, web pages for bots: see Guard) check the destination's
// addresses before handing a request to the proxy, since they can no
// longer see the address the connection really goes to. The proxy looks
// the name up again itself, so a name that changes its answer in between
// (DNS rebinding) could still send the proxy to a private address: the
// admin docs (Outbound proxy) tell admins to make the proxy refuse those.
package netproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Settings is a proxy setup.
type Settings struct {
	URL     string // http://, https:// or socks5:// (may hold user:password)
	NoProxy string // comma-separated: hosts, .domains, *.domains, IPs, CIDRs
}

type state struct {
	proxy  *url.URL
	rules  []rule
	source string // "environment", "admin", "off"
}

type rule struct {
	prefix netip.Prefix // an address or range
	host   string       // a name; "*" matches all
	suffix bool         // also matches names under it
}

var (
	cur      atomic.Pointer[state]
	envState *state
	envOnce  sync.Once
)

// FromEnvironment reads HTTPS_PROXY/HTTP_PROXY/NO_PROXY (either case).
func FromEnvironment() Settings {
	get := func(names ...string) string {
		for _, n := range names {
			if v := strings.TrimSpace(os.Getenv(n)); v != "" {
				return v
			}
		}
		return ""
	}
	return Settings{URL: get("HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"), NoProxy: get("NO_PROXY", "no_proxy")}
}

func envDefault() *state {
	envOnce.Do(func() {
		st, err := build(FromEnvironment(), "environment")
		if err != nil {
			st = &state{source: "environment"} // (Init reports it)
		}
		envState = st
	})
	return envState
}

// Init sets up the environment's proxy (and makes http.DefaultTransport,
// which most of the server's clients use, follow these rules). It reports
// a proxy address it can't use.
func Init() error {
	_, err := build(FromEnvironment(), "environment")
	cur.Store(envDefault())
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = Proxy
	}
	return err
}

// Use applies an admin's choice: mode "environment" (the default), "custom"
// (s) or "off" (always connect directly).
func Use(mode string, s Settings) error {
	switch mode {
	case "", "environment":
		cur.Store(envDefault())
		return nil
	case "off":
		cur.Store(&state{source: "off"})
		return nil
	case "custom":
		st, err := build(s, "admin")
		if err != nil {
			return err
		}
		cur.Store(st)
		return nil
	}
	return fmt.Errorf("unknown proxy mode %q", mode)
}

// Check says whether settings can be used (for the admins' form).
func Check(s Settings) error {
	_, err := build(s, "admin")
	return err
}

// ParseURL checks a proxy address.
func ParseURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the proxy should be an address like http://proxy.example.com:3128")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New("the proxy should start with http://, https:// or socks5://")
	}
	u.Path = ""
	return u, nil
}

func build(s Settings, source string) (*state, error) {
	st := &state{source: source}
	u, err := ParseURL(s.URL)
	if err != nil {
		return st, err
	}
	st.proxy = u
	for _, item := range strings.FieldsFunc(s.NoProxy, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == ';' }) {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if p, err := netip.ParsePrefix(item); err == nil {
			st.rules = append(st.rules, rule{prefix: p.Masked()})
			continue
		}
		if h, _, err := net.SplitHostPort(item); err == nil { // ports aren't told apart
			item = h
		}
		if a, err := netip.ParseAddr(strings.Trim(item, "[]")); err == nil {
			st.rules = append(st.rules, rule{prefix: netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())})
			continue
		}
		if item == "*" { // nothing goes through the proxy
			st.rules = append(st.rules, rule{host: "*"})
			continue
		}
		// "example.com", ".example.com" and "*.example.com" all match the
		// name and the names under it (as curl and Go do).
		item = strings.Trim(strings.TrimPrefix(item, "*"), ".")
		if item != "" {
			st.rules = append(st.rules, rule{host: item, suffix: true})
		}
	}
	return st, nil
}

// Current describes what's in use, without any password.
func Current() (proxy, noProxy, source string) {
	st := cur.Load()
	if st == nil {
		st = envDefault()
	}
	var rules []string
	for _, r := range st.rules {
		if r.host != "" {
			rules = append(rules, r.host)
		} else {
			rules = append(rules, r.prefix.String())
		}
	}
	return Redact(st.proxy), strings.Join(rules, ", "), st.source
}

// Redact shows a proxy address without its password.
func Redact(u *url.URL) string {
	if u == nil {
		return ""
	}
	c := *u
	if c.User != nil {
		c.User = url.User(c.User.Username())
	}
	return c.String()
}

// Local says whether an address is on this machine or the local network.
func Local(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(a) // carrier-grade NAT, Tailscale
}

var localSuffixes = []string{".local", ".lan", ".internal", ".home.arpa", ".localhost", ".localdomain"}

func localName(host string) bool {
	if host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, s := range localSuffixes {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

// lookups: whether a name resolves only to local addresses (a minute).
var (
	lookMu  sync.Mutex
	lookups = map[string]lookup{}
)

type lookup struct {
	local bool
	at    time.Time
}

var resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func resolvesLocal(host string) bool {
	lookMu.Lock()
	if l, ok := lookups[host]; ok && time.Since(l.at) < time.Minute {
		lookMu.Unlock()
		return l.local
	}
	lookMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := resolve(ctx, host)
	local := err == nil && len(addrs) > 0
	for _, a := range addrs {
		local = local && Local(a)
	}
	lookMu.Lock()
	if len(lookups) > 4096 {
		clear(lookups)
	}
	lookups[host] = lookup{local: local, at: time.Now()}
	lookMu.Unlock()
	return local
}

// For returns the proxy for a destination, or nil to connect directly.
func For(target *url.URL) *url.URL {
	st := cur.Load()
	if st == nil {
		st = envDefault()
	}
	return st.forURL(target)
}

func (st *state) forURL(target *url.URL) *url.URL {
	if st.proxy == nil || target == nil {
		return nil
	}
	host := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")
	if a, err := netip.ParseAddr(host); err == nil {
		a = a.Unmap()
		if Local(a) {
			return nil
		}
		for _, r := range st.rules {
			if r.host == "" && r.prefix.Contains(a) {
				return nil
			}
		}
		return st.proxy
	}
	if localName(host) {
		return nil
	}
	for _, r := range st.rules {
		if r.host == "*" || (r.host != "" && (host == r.host || (r.suffix && strings.HasSuffix(host, "."+r.host)))) {
			return nil
		}
	}
	if resolvesLocal(host) {
		return nil
	}
	return st.proxy
}

// Proxy is For for http.Transport.Proxy.
func Proxy(req *http.Request) (*url.URL, error) { return For(req.URL), nil }

// Guard is for clients that only connect to addresses they've checked.
// check refuses an address (it's also given the proxy's own address, so a
// client that refuses the local network still works with a proxy there:
// see Dial). Use Guard.Proxy as the transport's Proxy and Guard.Dial as
// its DialContext.
type Guard struct {
	Check   func(netip.Addr) error
	Timeout time.Duration
}

// Proxy checks every address the destination's name has, then returns the
// proxy (the proxy does its own lookup; see the package comment).
func (g Guard) Proxy(req *http.Request) (*url.URL, error) {
	p := For(req.URL)
	if p == nil {
		return nil, nil // direct: Dial checks the address it connects to
	}
	host := req.URL.Hostname()
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else {
		ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
		defer cancel()
		var err error
		if addrs, err = resolve(ctx, host); err != nil {
			return nil, err
		}
	}
	for _, a := range addrs {
		if err := g.Check(a.Unmap()); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// Dial connects: to the proxy as configured, anywhere else only to an
// address Check allows.
func (g Guard) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	timeout := g.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	if isProxyAddr(addr) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, addr)
	}
	d := &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		a, err := netip.ParseAddr(host)
		if err != nil {
			return errors.New("not an IP address")
		}
		return g.Check(a.Unmap())
	}}
	return d.DialContext(ctx, network, addr)
}

func isProxyAddr(addr string) bool {
	st := cur.Load()
	if st == nil || st.proxy == nil {
		return false
	}
	port := st.proxy.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[st.proxy.Scheme]
	}
	return strings.EqualFold(addr, net.JoinHostPort(st.proxy.Hostname(), port))
}

// TestClient is a client for trying settings before they're saved: through
// that proxy (by the same rules), to public addresses only.
func TestClient(mode string, s Settings) (*http.Client, error) {
	st := &state{source: mode}
	switch mode {
	case "", "environment":
		st = envDefault()
	case "custom":
		var err error
		if st, err = build(s, "admin"); err != nil {
			return nil, err
		}
	case "off":
	default:
		return nil, fmt.Errorf("unknown proxy mode %q", mode)
	}
	public := func(a netip.Addr) error {
		if Local(a) || a.IsMulticast() {
			return errors.New("try it with an address on the internet")
		}
		return nil
	}
	proxyAddr := ""
	if st.proxy != nil {
		port := st.proxy.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[st.proxy.Scheme]
		}
		proxyAddr = net.JoinHostPort(st.proxy.Hostname(), port)
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if proxyAddr != "" && strings.EqualFold(addr, proxyAddr) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
		}
		d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			host, _, _ := net.SplitHostPort(address)
			a, err := netip.ParseAddr(host)
			if err != nil {
				return err
			}
			return public(a.Unmap())
		}}
		return d.DialContext(ctx, network, addr)
	}
	tr := &http.Transport{DialContext: dial, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		Proxy: func(req *http.Request) (*url.URL, error) { return st.forURL(req.URL), nil }}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

// Via says how a request to target would go (for the test's report).
func Via(mode string, s Settings, target *url.URL) string {
	st := &state{}
	switch mode {
	case "", "environment":
		st = envDefault()
	case "custom":
		st, _ = build(s, "admin")
	}
	if p := st.forURL(target); p != nil {
		return "through " + Redact(p)
	}
	return "directly"
}
