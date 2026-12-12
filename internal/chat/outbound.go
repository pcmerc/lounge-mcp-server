package chat

// The outbound proxy (internal/netproxy): the environment's, unless an
// admin set one here or said to connect directly.

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"mcpserver/internal/netproxy"
)

const proxyConfigKey = "proxy.config"

// ProxyConfig is the admins' choice.
type ProxyConfig struct {
	// Mode: "environment" (HTTPS_PROXY/NO_PROXY, the default), "custom"
	// (URL and NoProxy) or "off" (always connect directly).
	Mode    string `json:"mode"`
	URL     string `json:"url,omitempty"` // may hold user:password: sealed at rest
	NoProxy string `json:"no_proxy,omitempty"`
}

// Proxy returns the settings (the address opened, password included).
func (s *Service) Proxy() ProxyConfig {
	var c ProxyConfig
	_ = json.Unmarshal([]byte(s.settingValues()[proxyConfigKey]), &c)
	c.URL = s.sealer.openOrEmpty(c.URL)
	if c.Mode == "" {
		c.Mode = "environment"
	}
	return c
}

// ApplyProxy puts the saved settings in use (at start, and after saving).
func (s *Service) ApplyProxy() {
	c := s.Proxy()
	if err := netproxy.Use(c.Mode, netproxy.Settings{URL: c.URL, NoProxy: c.NoProxy}); err != nil {
		s.log.Printf("proxy: the saved proxy can't be used (%v); using the environment's", err)
		_ = netproxy.Use("environment", netproxy.Settings{})
	}
}

// SaveProxy checks, stores and applies the settings. A proxy address
// without a password keeps the saved one, but only for the same proxy (so
// pointing it elsewhere can't send the saved password there).
func (s *Service) SaveProxy(ctx context.Context, c ProxyConfig) (ProxyConfig, error) {
	old := s.Proxy()
	c.URL, c.NoProxy = strings.TrimSpace(c.URL), strings.TrimSpace(c.NoProxy)
	switch c.Mode {
	case "environment", "off":
		c.URL, c.NoProxy = "", ""
	case "custom":
		u, err := netproxy.ParseURL(c.URL)
		if err != nil {
			return ProxyConfig{}, inputErr("%s", err.Error())
		}
		if u == nil {
			return ProxyConfig{}, inputErr("give the proxy's address, like http://proxy.example.com:3128")
		}
		c.URL = KeepProxyPassword(u.String(), old.URL)
		if len(c.NoProxy) > 4000 {
			return ProxyConfig{}, inputErr("the list of addresses to reach directly is too long")
		}
		if err := netproxy.Check(netproxy.Settings{URL: c.URL, NoProxy: c.NoProxy}); err != nil {
			return ProxyConfig{}, inputErr("%s", err.Error())
		}
	default:
		return ProxyConfig{}, inputErr("choose how the server connects out")
	}
	stored := c
	stored.URL = s.sealer.seal(c.URL)
	b, _ := json.Marshal(stored)
	if err := s.store.SetSetting(ctx, proxyConfigKey, string(b)); err != nil {
		return ProxyConfig{}, err
	}
	s.forgetSettings()
	s.ApplyProxy()
	return c, nil
}

// KeepProxyPassword: an address given without a password gets the saved
// one, if it's for the same proxy and user (so pointing it elsewhere can't
// send the saved password there).
func KeepProxyPassword(given, saved string) string {
	nu, err1 := netproxy.ParseURL(given)
	ou, err2 := netproxy.ParseURL(saved)
	if err1 != nil || err2 != nil || nu == nil || ou == nil || ou.User == nil {
		return given
	}
	if _, has := nu.User.Password(); nu.User != nil && has {
		return given
	}
	opw, ok := ou.User.Password()
	if !ok || !strings.EqualFold(nu.Scheme, ou.Scheme) || !strings.EqualFold(nu.Host, ou.Host) {
		return given
	}
	name := ou.User.Username()
	if nu.User != nil && nu.User.Username() != name {
		return given
	}
	nu.User = url.UserPassword(name, opw)
	return nu.String()
}

// ProxyHasPassword: the saved address has a password (never shown).
func (c ProxyConfig) ProxyHasPassword() bool {
	u, err := url.Parse(c.URL)
	if err != nil || u.User == nil {
		return false
	}
	_, ok := u.User.Password()
	return ok
}
