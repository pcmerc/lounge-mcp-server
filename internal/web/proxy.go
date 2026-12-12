package web

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Reverse proxies. Behind one, every request comes from the proxy's address,
// so per-address limits would lump everyone together. Proxies listed in
// TrustedProxies are believed about the client's address (X-Forwarded-For)
// and about HTTPS (X-Forwarded-Proto); nobody else is.

func parseProxies(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			a, err := netip.ParseAddr(s)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q: not an address or CIDR range", s)
			}
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %v", s, err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func (g *Gateway) trusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range g.proxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func remoteAddr(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	return a.Unmap(), err == nil
}

// clientIP is the address a request came from: the connection's, or, from a
// trusted proxy, the last address in X-Forwarded-For that isn't a proxy.
func (g *Gateway) clientIP(r *http.Request) string {
	a, ok := remoteAddr(r)
	if !ok {
		return r.RemoteAddr
	}
	if !g.trusted(a) {
		return a.String()
	}
	hops := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		if !g.trusted(h) {
			return h.Unmap().String()
		}
	}
	return a.String()
}

// requestIsHTTPS: TLS here, or at a trusted proxy that says so.
func (g *Gateway) requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	a, ok := remoteAddr(r)
	return ok && g.trusted(a) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// authLimit caps sign-in, sign-up, reset and invitation requests per address.
func (g *Gateway) authLimit(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := g.clientIP(r)
		if g.authIPs.blocked(ip) {
			w.Header().Set("Retry-After", fmt.Sprint(int((5 * time.Minute).Seconds())))
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many attempts from your network. Try again in a few minutes."})
			return
		}
		g.authIPs.fail(ip) // every attempt counts
		h(w, r)
	}
}
