// Package connectors reads from people's (or the organisation's) accounts
// in outside apps: Google Drive, Microsoft 365 (OneDrive and SharePoint),
// Atlassian (Jira and Confluence), GitHub and GitLab.
//
// Read only, by design:
//   - the sign-in asks each app for read-only access where the app has
//     such a scope (Drive, Microsoft Graph, Atlassian, GitLab); GitHub is
//     used through a GitHub App whose permissions the admin sets to read;
//   - the client below only sends GET requests to the apps' APIs (the one
//     exception is Microsoft Graph's search, a POST that reads);
//   - ids from bots are checked against each app's id format and escaped
//     before they become part of an address, so a bot can't steer a
//     request elsewhere.
//
// What comes back is someone else's content: the caller treats it as
// untrusted (chat/connectors.go).
package connectors

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Config is what an admin sets for an app.
type Config struct {
	Enabled      bool   `json:"enabled"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	Tenant       string `json:"tenant,omitempty"`   // Microsoft: tenant id or domain (default "organizations")
	BaseURL      string `json:"base_url,omitempty"` // GitLab: a self-managed server (default https://gitlab.com)
}

// Token is a connection's access.
type Token struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh,omitempty"`
	Expiry  time.Time `json:"expiry,omitempty"`
	Scope   string    `json:"scope,omitempty"`
}

// Site is an Atlassian cloud site a connection can read.
type Site struct {
	ID   string `json:"id"`
	URL  string `json:"url"`
	Name string `json:"name"`
}

// Account is who a connection signed in as.
type Account struct {
	Name  string `json:"name"` // email or login
	Sites []Site `json:"sites,omitempty"`
}

// Item is a search result.
type Item struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Kind     string `json:"kind"` // file, issue, page, pull request…
	URL      string `json:"url,omitempty"`
	Where    string `json:"where,omitempty"` // repository, project, site
	Modified string `json:"modified,omitempty"`
}

// Doc is something read.
type Doc struct {
	Title string
	URL   string
	Text  string
}

// Provider describes an app.
type Provider struct {
	ID, Label string
	// Endpoints (variables so tests can point them at fakes).
	AuthURL, TokenURL, APIBase string
	Scopes                     []string
	PKCE                       bool
	TokenJSON                  bool              // Atlassian: the token request is JSON
	AuthExtra                  map[string]string // added to the sign-in address
	Help                       string            // where to register the app
}

// Providers are the apps, by id.
var Providers = map[string]*Provider{
	"google": {ID: "google", Label: "Google Drive",
		AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token", APIBase: "https://www.googleapis.com",
		Scopes: []string{"openid", "email", "https://www.googleapis.com/auth/drive.readonly"}, PKCE: true,
		AuthExtra: map[string]string{"access_type": "offline", "prompt": "consent", "include_granted_scopes": "true"},
		Help:      "Google Cloud console → APIs & Services: enable the Google Drive API, then Credentials → OAuth client ID (web application)."},
	"microsoft": {ID: "microsoft", Label: "Microsoft 365",
		AuthURL: "https://login.microsoftonline.com/{tenant}/oauth2/v2.0/authorize", TokenURL: "https://login.microsoftonline.com/{tenant}/oauth2/v2.0/token", APIBase: "https://graph.microsoft.com/v1.0",
		Scopes: []string{"offline_access", "User.Read", "Files.Read.All", "Sites.Read.All"}, PKCE: true,
		Help: "Microsoft Entra admin center → App registrations → New registration (Web), with delegated Microsoft Graph permissions Files.Read.All and Sites.Read.All."},
	"atlassian": {ID: "atlassian", Label: "Jira & Confluence",
		AuthURL: "https://auth.atlassian.com/authorize", TokenURL: "https://auth.atlassian.com/oauth/token", APIBase: "https://api.atlassian.com",
		Scopes:    []string{"read:jira-work", "read:jira-user", "read:confluence-content.all", "read:confluence-space.summary", "search:confluence", "read:me", "offline_access"},
		TokenJSON: true, AuthExtra: map[string]string{"audience": "api.atlassian.com", "prompt": "consent"},
		Help: "developer.atlassian.com → Developer console → Create an OAuth 2.0 integration, with the Jira and Confluence read scopes."},
	"github": {ID: "github", Label: "GitHub",
		AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", APIBase: "https://api.github.com",
		PKCE: true,
		Help: "GitHub → Settings → Developer settings → GitHub Apps → New GitHub App, with read-only Contents, Issues, Pull requests and Metadata (a GitHub App, so access stays read-only)."},
	"gitlab": {ID: "gitlab", Label: "GitLab",
		AuthURL: "{base}/oauth/authorize", TokenURL: "{base}/oauth/token", APIBase: "{base}/api/v4",
		Scopes: []string{"read_api", "read_user"}, PKCE: true,
		Help: "GitLab → Edit profile (or Admin area) → Applications → Add new application, confidential, with the read_api and read_user scopes."},
}

// Order is how the apps are listed.
var Order = []string{"google", "microsoft", "atlassian", "github", "gitlab"}

// ErrNotConnected: the token is no longer accepted (revoked or expired).
var ErrNotConnected = errors.New("the app no longer accepts this connection: connect it again")

func (p *Provider) endpoint(tmpl string, c Config) string {
	tenant := c.Tenant
	if tenant == "" {
		tenant = "organizations"
	}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = "https://gitlab.com"
	}
	return strings.NewReplacer("{tenant}", url.PathEscape(tenant), "{base}", base).Replace(tmpl)
}

// API is the provider's API address for a configuration.
func (p *Provider) API(c Config) string { return p.endpoint(p.APIBase, c) }

// CheckConfig checks an admin's settings.
func CheckConfig(id string, c Config) error {
	if !c.Enabled {
		return nil
	}
	if strings.TrimSpace(c.ClientID) == "" || len(c.ClientID) > 300 {
		return errors.New("the client id is needed")
	}
	if c.ClientSecret == "" {
		return errors.New("the client secret is needed")
	}
	switch id {
	case "microsoft":
		for _, r := range c.Tenant {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
				return errors.New("the tenant is an id or a domain, like contoso.onmicrosoft.com")
			}
		}
	case "gitlab":
		if c.BaseURL != "" {
			u, err := url.Parse(c.BaseURL)
			if err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") || u.User != nil || u.RawQuery != "" {
				return errors.New("the GitLab address is like https://gitlab.example.com")
			}
		}
	}
	return nil
}

// Start is one sign-in's secrets, kept by the caller until it comes back.
type Start struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewStart makes a sign-in's state and PKCE verifier.
func NewStart() Start { return Start{State: random(32), Verifier: random(48)} }

// AuthCodeURL is where to send the person to allow access.
func (p *Provider) AuthCodeURL(c Config, redirect string, st Start) string {
	q := url.Values{"response_type": {"code"}, "client_id": {c.ClientID}, "redirect_uri": {redirect}, "state": {st.State}}
	if len(p.Scopes) > 0 {
		q.Set("scope", strings.Join(p.Scopes, " "))
	}
	if p.PKCE {
		sum := sha256.Sum256([]byte(st.Verifier))
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	for k, v := range p.AuthExtra {
		q.Set(k, v)
	}
	return p.endpoint(p.AuthURL, c) + "?" + q.Encode()
}

// Exchange trades the code for a token.
func (p *Provider) Exchange(ctx context.Context, hc *http.Client, c Config, redirect, code string, st Start) (Token, error) {
	v := map[string]string{"grant_type": "authorization_code", "code": code, "redirect_uri": redirect, "client_id": c.ClientID, "client_secret": c.ClientSecret}
	if p.PKCE {
		v["code_verifier"] = st.Verifier
	}
	return p.token(ctx, hc, c, v)
}

// Refresh renews an expired token.
func (p *Provider) Refresh(ctx context.Context, hc *http.Client, c Config, t Token) (Token, error) {
	if t.Refresh == "" {
		return Token{}, ErrNotConnected
	}
	nt, err := p.token(ctx, hc, c, map[string]string{"grant_type": "refresh_token", "refresh_token": t.Refresh, "client_id": c.ClientID, "client_secret": c.ClientSecret})
	if err != nil {
		return Token{}, err
	}
	if nt.Refresh == "" {
		nt.Refresh = t.Refresh // (most apps keep the same one)
	}
	return nt, nil
}

func (p *Provider) token(ctx context.Context, hc *http.Client, c Config, v map[string]string) (Token, error) {
	var body io.Reader
	ctype := "application/x-www-form-urlencoded"
	if p.TokenJSON {
		b, _ := json.Marshal(v)
		body, ctype = bytes.NewReader(b), "application/json"
	} else {
		f := url.Values{}
		for k, x := range v {
			f.Set(k, x)
		}
		body = strings.NewReader(f.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.endpoint(p.TokenURL, c), body)
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("%s didn't answer: %w", p.Label, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var t struct {
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		ExpiresIn int64  `json:"expires_in"`
		Scope     string `json:"scope"`
		Error     string `json:"error"`
	}
	_ = json.Unmarshal(raw, &t)
	if resp.StatusCode != 200 || t.Access == "" {
		if t.Error == "invalid_grant" {
			return Token{}, ErrNotConnected
		}
		return Token{}, fmt.Errorf("%s refused the sign-in (%d %s)", p.Label, resp.StatusCode, clip(t.Error, 60))
	}
	out := Token{Access: t.Access, Refresh: t.Refresh, Scope: t.Scope}
	if t.ExpiresIn > 0 {
		out.Expiry = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
	}
	return out, nil
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Client reads from an app with a token.
type Client struct {
	P     *Provider
	C     Config
	T     Token
	HTTP  *http.Client
	Sites []Site // Atlassian
}

const (
	maxJSON = 4 << 20
	maxFile = 20 << 20
)

// get fetches a path under the API (or an absolute address on the API's
// host), only ever with GET.
func (c *Client) get(ctx context.Context, path string, accept string, limit int64) ([]byte, http.Header, error) {
	return c.do(ctx, "GET", path, nil, accept, limit)
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, accept string, limit int64) ([]byte, http.Header, error) {
	base := c.P.API(c.C)
	full := base + path
	if strings.HasPrefix(path, "https://") {
		full = path
	}
	bu, _ := url.Parse(base)
	fu, err := url.Parse(full)
	if err != nil || bu == nil || !strings.EqualFold(fu.Host, bu.Host) || fu.Scheme != bu.Scheme {
		return nil, nil, errors.New("that address isn't the app's")
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, full, rd)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.T.Access)
	if accept == "" {
		accept = "application/json"
	}
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.P.ID == "github" {
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%s didn't answer: %w", c.P.Label, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(b)) > limit {
		return nil, nil, fmt.Errorf("that's too big to read (over %d MB)", limit>>20)
	}
	switch {
	case resp.StatusCode == 401:
		return nil, nil, ErrNotConnected
	case resp.StatusCode == 403 || resp.StatusCode == 404:
		return nil, nil, fmt.Errorf("%s says it isn't there, or this account can't see it (%d)", c.P.Label, resp.StatusCode)
	case resp.StatusCode == 429:
		return nil, nil, fmt.Errorf("%s says to slow down: try again in a minute", c.P.Label)
	case resp.StatusCode >= 300:
		return nil, nil, fmt.Errorf("%s answered %d", c.P.Label, resp.StatusCode)
	}
	return b, resp.Header, nil
}

func (c *Client) getJSON(ctx context.Context, path string, v any) error {
	b, _, err := c.get(ctx, path, "", maxJSON)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// NewHTTPClient: for talking to the apps (the default transport, so the
// outbound proxy applies), https only, and an app's redirect may only go
// to https (file downloads redirect to a storage host; Go drops the
// Authorization header when the host changes).
func NewHTTPClient() *http.Client {
	return &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" {
			return errors.New("redirected away from https")
		}
		return nil
	}}
}

// Me says who the token belongs to (and, for Atlassian, which sites it
// can read).
func (c *Client) Me(ctx context.Context) (Account, error) {
	switch c.P.ID {
	case "google":
		var v struct {
			Email string `json:"email"`
		}
		err := c.getJSON(ctx, "/oauth2/v3/userinfo", &v)
		return Account{Name: v.Email}, err
	case "microsoft":
		var v struct {
			Mail string `json:"mail"`
			UPN  string `json:"userPrincipalName"`
		}
		err := c.getJSON(ctx, "/me?$select=mail,userPrincipalName", &v)
		return Account{Name: firstOf(v.Mail, v.UPN)}, err
	case "atlassian":
		var me struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		}
		if err := c.getJSON(ctx, "/me", &me); err != nil {
			return Account{}, err
		}
		var sites []Site
		if err := c.getJSON(ctx, "/oauth/token/accessible-resources", &sites); err != nil {
			return Account{}, err
		}
		if len(sites) > 5 {
			sites = sites[:5]
		}
		return Account{Name: firstOf(me.Email, me.Name), Sites: sites}, nil
	case "github":
		var v struct {
			Login string `json:"login"`
		}
		err := c.getJSON(ctx, "/user", &v)
		return Account{Name: v.Login}, err
	case "gitlab":
		var v struct {
			Username string `json:"username"`
		}
		err := c.getJSON(ctx, "/user", &v)
		return Account{Name: v.Username}, err
	}
	return Account{}, errors.New("unknown app")
}

func firstOf(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
