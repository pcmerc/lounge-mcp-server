package web

// Admin → Server → Outbound proxy (chat/outbound.go, internal/netproxy).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/netproxy"
)

func init() {
	methods["adminProxyConfig"] = adminMethod((*Gateway).adminProxyConfig)
	methods["adminSaveProxyConfig"] = adminMethod((*Gateway).adminSaveProxyConfig)
	methods["adminTestProxy"] = adminMethod((*Gateway).adminTestProxy)
	sensitiveMethods["adminSaveProxyConfig"] = true // every outside request goes through it
	setLimit("adminTestProxy", 20, 10*time.Minute)
}

func redactProxy(raw string) string {
	u, err := netproxy.ParseURL(raw)
	if err != nil || u == nil {
		return ""
	}
	return netproxy.Redact(u)
}

func (g *Gateway) adminProxyConfig(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	c := g.chat.Proxy()
	env := netproxy.FromEnvironment()
	inURL, inNo, inSrc := netproxy.Current()
	return map[string]any{
		"mode": c.Mode, "url": redactProxy(c.URL), "has_password": c.ProxyHasPassword(), "no_proxy": c.NoProxy,
		"environment": map[string]string{"url": redactProxy(env.URL), "no_proxy": env.NoProxy},
		"in_use":      map[string]string{"url": inURL, "no_proxy": inNo, "source": inSrc},
	}, nil
}

type proxyParams struct {
	Mode    string `json:"mode"`
	URL     string `json:"url"`
	NoProxy string `json:"no_proxy"`
	Target  string `json:"target"`
}

func (g *Gateway) adminSaveProxyConfig(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p proxyParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, err := g.chat.SaveProxy(ctx, chat.ProxyConfig{Mode: p.Mode, URL: p.URL, NoProxy: p.NoProxy})
	if err != nil {
		return nil, inputOrInternal(err)
	}
	g.log.Printf("web: %s set the outbound proxy: %s %s", me.ID, c.Mode, redactProxy(c.URL))
	return g.adminProxyConfig(ctx, me, nil)
}

// adminTestProxy fetches an internet address with the settings in the
// form (saved or not) and says how it went.
func (g *Gateway) adminTestProxy(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p proxyParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if c := g.chat.Proxy(); p.Mode == "custom" && c.Mode == "custom" { // a blank password: the saved one, for the same proxy
		p.URL = chat.KeepProxyPassword(p.URL, c.URL)
	}
	if p.Target == "" {
		p.Target = "https://www.google.com/generate_204"
	}
	target, err := url.Parse(strings.TrimSpace(p.Target))
	if err != nil || target.Scheme != "https" || target.Host == "" || target.User != nil {
		return nil, badParams("Try it with an https:// address.")
	}
	s := netproxy.Settings{URL: p.URL, NoProxy: p.NoProxy}
	client, err := netproxy.TestClient(p.Mode, s)
	if err != nil {
		return nil, badParams(sentence(err.Error()) + ".")
	}
	via := netproxy.Via(p.Mode, s, target)
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(tctx, "GET", target.String(), nil)
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		msg := err.Error()
		if u, _ := netproxy.ParseURL(p.URL); u != nil && u.User != nil {
			if pw, ok := u.User.Password(); ok && pw != "" {
				msg = strings.ReplaceAll(msg, pw, "…") // (never echo the password)
			}
		}
		return map[string]any{"ok": false, "via": via, "error": clipText(msg, 300)}, nil
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		return map[string]any{"ok": false, "via": via, "error": "the proxy wants a user name and password"}, nil
	}
	return map[string]any{"ok": true, "via": via, "status": resp.StatusCode, "ms": time.Since(started).Milliseconds(),
		"note": fmt.Sprintf("%s answered %d", target.Host, resp.StatusCode)}, nil
}
