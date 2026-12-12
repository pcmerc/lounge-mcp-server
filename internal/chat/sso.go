package chat

// Single sign-on with an OpenID Connect provider (web/sso.go runs the
// sign-in; internal/oidc checks the provider's answers). This file holds
// the settings, and what happens once a sign-in checks out: which account
// it is (linked by the provider's subject; the first time, by a confirmed
// email address in an allowed domain, or a new account), and which mapped
// groups the person is in. The provider never makes anyone an admin.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	ssoConfigKey = "sso.config"
	recSSOLink   = "ssolink" // sha256(issuer|subject) → SSOLink
)

// SSOConfig is set by admins.
type SSOConfig struct {
	Enabled      bool     `json:"enabled"`
	Label        string   `json:"label"` // the button: "Sign in with Microsoft"
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret,omitempty"` // sealed at rest; never sent to the page
	RedirectURL  string   `json:"redirect_url"`
	Scopes       []string `json:"scopes,omitempty"`
	// Domains: whose email addresses may sign in (new accounts are made
	// for them, and accounts with that confirmed address are linked).
	Domains []string `json:"domains"`
	// TrustEmail: take the provider's email addresses as confirmed even
	// without an email_verified claim (Microsoft Entra ID doesn't send
	// one; its addresses are set by your organisation). Off: an address
	// counts only when email_verified is true.
	TrustEmail bool `json:"trust_email,omitempty"`
	// Require: people sign in only with SSO (admins can still use their
	// password or passkey, so they can get in when the provider is down).
	Require bool `json:"require,omitempty"`
	// GroupsClaim names the claim listing the person's groups (often
	// "groups"; Entra ID sends group object ids there).
	GroupsClaim string `json:"groups_claim,omitempty"`
	// GroupMap: a claim value → a Lounge group. Mapped groups follow the
	// provider at each sign-in (added and removed); others are left alone.
	GroupMap []SSOGroupMap `json:"group_map,omitempty"`
	// AllowLAN: the provider is on the local network (a Keycloak there).
	AllowLAN bool `json:"allow_lan,omitempty"`
}

type SSOGroupMap struct {
	Value string `json:"value"`
	Group string `json:"group"` // Lounge group id
}

// SSOLink ties a provider's subject to an account.
type SSOLink struct {
	UserID  string    `json:"user_id"`
	Issuer  string    `json:"issuer"`
	Subject string    `json:"subject"`
	Email   string    `json:"email"`
	Linked  time.Time `json:"linked"`
	LastAt  time.Time `json:"last_at"`
}

// SSO returns the settings (the client secret opened).
func (s *Service) SSO() SSOConfig {
	var c SSOConfig
	_ = json.Unmarshal([]byte(s.settingValues()[ssoConfigKey]), &c)
	c.ClientSecret = s.sealer.openOrEmpty(c.ClientSecret)
	if c.GroupsClaim == "" {
		c.GroupsClaim = "groups"
	}
	return c
}

// SSOActive: set up and switched on.
func (s *Service) SSOActive() bool {
	c := s.SSO()
	return c.Enabled && c.Issuer != "" && c.ClientID != "" && c.RedirectURL != "" && len(c.Domains) > 0
}

// SSORequired: people (not admins) may only sign in with SSO.
func (s *Service) SSORequired() bool { return s.SSOActive() && s.SSO().Require }

var domainRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// SaveSSO checks and stores the settings. A blank secret keeps the one
// saved, but only while the issuer stays the same (so changing the issuer
// can't send the saved secret to another server).
func (s *Service) SaveSSO(ctx context.Context, c SSOConfig) (SSOConfig, error) {
	old := s.SSO()
	c.Issuer = strings.TrimRight(strings.TrimSpace(c.Issuer), "/")
	c.ClientID = strings.TrimSpace(c.ClientID)
	c.RedirectURL = strings.TrimSpace(c.RedirectURL)
	c.Label = strings.TrimSpace(c.Label)
	if c.Label == "" {
		c.Label = "Sign in with single sign-on"
	}
	if len(c.Label) > 60 {
		return SSOConfig{}, inputErr("the button's text is up to 60 characters")
	}
	if c.ClientSecret == "" && sameServer(c.Issuer, old.Issuer) {
		c.ClientSecret = old.ClientSecret
	}
	var doms []string
	for _, d := range c.Domains {
		d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
		if d == "" {
			continue
		}
		if !domainRe.MatchString(d) {
			return SSOConfig{}, inputErr("%q isn't an email domain (like example.com)", d)
		}
		if !slices.Contains(doms, d) {
			doms = append(doms, d)
		}
	}
	c.Domains = doms
	var scopes []string
	for _, sc := range c.Scopes {
		for _, f := range strings.Fields(sc) {
			if !regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,100}$`).MatchString(f) {
				return SSOConfig{}, inputErr("%q isn't a scope", f)
			}
			scopes = append(scopes, f)
		}
	}
	c.Scopes = scopes
	if c.GroupsClaim == "" {
		c.GroupsClaim = "groups"
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,100}$`).MatchString(c.GroupsClaim) {
		return SSOConfig{}, inputErr("the groups claim is a name like groups or roles")
	}
	groups, _ := s.Groups(ctx)
	var gm []SSOGroupMap
	for _, m := range c.GroupMap {
		m.Value = strings.TrimSpace(m.Value)
		if m.Value == "" && m.Group == "" {
			continue
		}
		if m.Value == "" || len(m.Value) > 200 || !slices.ContainsFunc(groups, func(g Group) bool { return g.ID == m.Group }) {
			return SSOConfig{}, inputErr("each group mapping needs the provider's value and one of the Lounge's groups")
		}
		gm = append(gm, m)
	}
	if len(gm) > 200 {
		return SSOConfig{}, inputErr("up to 200 group mappings")
	}
	c.GroupMap = gm
	if c.Enabled {
		switch {
		case !strings.HasPrefix(c.Issuer, "https://"):
			return SSOConfig{}, inputErr("the issuer is the provider's https:// address")
		case c.ClientID == "":
			return SSOConfig{}, inputErr("the client (application) id is missing")
		case !strings.HasPrefix(c.RedirectURL, "https://") && !strings.HasPrefix(c.RedirectURL, "http://localhost") && !strings.HasPrefix(c.RedirectURL, "http://127.0.0.1"):
			return SSOConfig{}, inputErr("the redirect address is the Lounge's https:// address followed by /ui/auth/sso/callback")
		case !strings.HasSuffix(c.RedirectURL, "/ui/auth/sso/callback"):
			return SSOConfig{}, inputErr("the redirect address ends with /ui/auth/sso/callback")
		case len(c.Domains) == 0:
			return SSOConfig{}, inputErr("list at least one email domain whose people may sign in")
		}
	}
	stored := c
	stored.ClientSecret = s.sealer.seal(c.ClientSecret)
	b, _ := json.Marshal(stored)
	if err := s.store.SetSetting(ctx, ssoConfigKey, string(b)); err != nil {
		return SSOConfig{}, err
	}
	s.forgetSettings()
	return c, nil
}

func linkKey(issuer, subject string) string {
	sum := sha256.Sum256([]byte(strings.TrimRight(issuer, "/") + "|" + subject))
	return hex.EncodeToString(sum[:])
}

// SSOIdentity is what a checked sign-in says about the person.
type SSOIdentity struct {
	Issuer, Subject string
	Email           string
	EmailVerified   bool
	Name            string
	Groups          []string
}

// SSO sign-in refusals people see (the web page has a fixed message for each).
var (
	ErrSSODomain     = errors.New("sso: email domain not allowed")
	ErrSSONoEmail    = errors.New("sso: no confirmed email address")
	ErrSSOUnverified = errors.New("sso: an account has that address unconfirmed")
	ErrSSOOff        = errors.New("sso: not set up")
	ErrSSOExists     = errors.New("sso: an account has that address and can't be linked automatically")
)

// SSOSignIn finds (or makes) the account for a checked sign-in and brings
// its mapped groups up to date. made says whether the account is new.
func (s *Service) SSOSignIn(ctx context.Context, id SSOIdentity) (u User, made bool, err error) {
	c := s.SSO()
	if !s.SSOActive() {
		return User{}, false, ErrSSOOff
	}
	email := strings.ToLower(strings.TrimSpace(id.Email))
	if email == "" || (!id.EmailVerified && !c.TrustEmail) || !strings.Contains(email, "@") {
		return User{}, false, ErrSSONoEmail
	}
	domain := email[strings.LastIndex(email, "@")+1:]
	if !slices.Contains(c.Domains, domain) {
		return User{}, false, ErrSSODomain
	}
	key := linkKey(id.Issuer, id.Subject)
	var link SSOLink
	if v, ok := s.recGet(recSSOLink, key); ok && json.Unmarshal([]byte(v), &link) == nil {
		if got, err := s.store.GetUser(ctx, link.UserID); err == nil {
			u = got
		}
	}
	if u.ID == "" {
		// First sign-in: an account with this address, if it's confirmed.
		// (An unconfirmed address could have been typed by anyone; linking
		// it would hand that account, and its password, to two people.)
		if other, err := s.store.UserByEmail(ctx, email); err == nil {
			switch {
			case !other.EmailVerified:
				return User{}, false, ErrSSOUnverified
			case !id.EmailVerified:
				// Only trusted (TrustEmail), not confirmed by the provider:
				// good enough for a new account, not to take over one that
				// exists (some providers let people set their own address).
				return User{}, false, ErrSSOExists
			case other.IsAdmin || (s.reservedUser != nil && s.reservedUser(other.ID)):
				// Admins aren't linked automatically: whoever controls the
				// provider would control them. (They sign in with their
				// password or passkey.)
				return User{}, false, ErrSSOExists
			}
			u = other
		} else {
			if u, err = s.newSSOUser(ctx, email, id.Name); err != nil {
				return User{}, false, err
			}
			made = true
		}
		link = SSOLink{UserID: u.ID, Issuer: id.Issuer, Subject: id.Subject, Email: email, Linked: time.Now().UTC()}
	}
	link.LastAt, link.Email = time.Now().UTC(), email
	b, _ := json.Marshal(link)
	if err := s.recPut(ctx, recSSOLink, key, string(b)); err != nil {
		return User{}, false, err
	}
	s.syncSSOGroups(ctx, u.ID, c, id.Groups)
	return u, made, nil
}

var ssoNameBad = regexp.MustCompile(`[^a-z0-9_.-]+`)

// newSSOUser makes an account for someone signing in for the first time:
// a username from their email address (made unique), no password (they
// sign in with SSO; they may add a passkey), and their address confirmed.
func (s *Service) newSSOUser(ctx context.Context, email, name string) (User, error) {
	local := strings.Trim(ssoNameBad.ReplaceAllString(strings.ToLower(email[:strings.Index(email, "@")]), "-"), "-._")
	if len(local) < 2 {
		local = "user-" + local
	}
	if len(local) > 28 {
		local = strings.Trim(local[:28], "-._")
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len(name) > 80 {
		name = local
	}
	for i := 1; i < 100; i++ {
		id := local
		if i > 1 {
			id = fmt.Sprintf("%s%d", local, i)
		}
		if s.reservedUser != nil && s.reservedUser(id) {
			continue
		}
		u, err := s.CreateUser(ctx, User{ID: id, DisplayName: name,
			Profile: Profile{Avatar: strings.ToUpper(id[:1])}})
		if errors.Is(err, ErrExists) {
			continue
		}
		if err != nil {
			return User{}, err
		}
		if err := s.store.SetUserEmail(ctx, u.ID, email, true); err != nil {
			return User{}, err
		}
		u.Email, u.EmailVerified = email, true
		s.log.Printf("sso: made the account %s for %s", u.ID, email)
		return u, nil
	}
	return User{}, errors.New("couldn't find a free username")
}

// syncSSOGroups: the person is in each mapped group the provider says, and
// not in the mapped ones it doesn't. Unmapped groups aren't touched.
func (s *Service) syncSSOGroups(ctx context.Context, userID string, c SSOConfig, values []string) {
	if len(c.GroupMap) == 0 {
		return
	}
	want := map[string]bool{} // group id → member?
	for _, m := range c.GroupMap {
		if _, seen := want[m.Group]; !seen {
			want[m.Group] = false
		}
		if slices.Contains(values, m.Value) {
			want[m.Group] = true
		}
	}
	groups, err := s.Groups(ctx)
	if err != nil {
		return
	}
	for _, g := range groups {
		in, mapped := want[g.ID]
		if !mapped {
			continue
		}
		has := slices.Contains(g.Members, userID)
		if in == has {
			continue
		}
		if in {
			g.Members = append(g.Members, userID)
		} else {
			g.Members = slices.DeleteFunc(g.Members, func(m string) bool { return m == userID })
		}
		if _, err := s.SaveGroup(ctx, g); err != nil {
			s.log.Printf("sso: groups for %s: %v", userID, err)
		} else {
			s.log.Printf("sso: %s %s the group %s (from the provider)", userID, map[bool]string{true: "joined", false: "left"}[in], g.Name)
		}
	}
}

// SSOLinksOf: the provider identities linked to an account.
func (s *Service) SSOLinksOf(userID string) []SSOLink {
	var out []SSOLink
	for _, v := range s.recEntries(recSSOLink, "") {
		var l SSOLink
		if json.Unmarshal([]byte(v), &l) == nil && l.UserID == userID {
			out = append(out, l)
		}
	}
	return out
}

// forgetSSOLinks: an account goes, its links too.
func (s *Service) forgetSSOLinks(ctx context.Context, userID string) {
	for k, v := range s.recEntries(recSSOLink, "") {
		var l SSOLink
		if json.Unmarshal([]byte(v), &l) == nil && l.UserID == userID {
			_ = s.recDel(ctx, recSSOLink, k)
		}
	}
}

// SetReservedUsers: usernames new SSO accounts mustn't take (the -admins
// names, which are admins whoever holds them).
func (s *Service) SetReservedUsers(f func(string) bool) { s.reservedUser = f }
