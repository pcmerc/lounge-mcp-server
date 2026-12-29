// Package web serves the lounge: a browser chat UI for rooms and direct
// conversations between people and bots.
//
// The browser never talks to the raw /mcp endpoint. It calls /ui/rpc, which
// checks the signed-in user's permissions, fills in their identity, and then
// dispatches the matching MCP server method. Live updates stream from
// /ui/events (server-sent events).
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/activity"
	"mcpserver/internal/backup"
	"mcpserver/internal/chat"
	"mcpserver/internal/mail"
	"mcpserver/internal/mcp"
	"mcpserver/internal/media"
	"mcpserver/internal/server"
	"mcpserver/internal/tools"
)

//go:embed static
var staticFS embed.FS

type Config struct {
	Version string // shown on the admin dashboard
	Server  *server.Server
	Chat    *chat.Service
	Tools   *tools.Registry
	// Secret signs session cookies. If empty, a random one is generated and
	// everyone is signed out when the server restarts.
	Secret        []byte
	Admins        []string // user ids with admin rights
	AllowSignup   bool
	SecureCookies bool // set when served over HTTPS
	Logger        *log.Logger
	// Media holds generated pictures; nil when image generation is off.
	Media *media.Store
	// Preview is where previews of bots' websites are served (projects.go).
	Preview PreviewConfig
	// TrustedProxies are reverse proxies (addresses or CIDR ranges) whose
	// X-Forwarded-For and X-Forwarded-Proto headers are believed.
	TrustedProxies []string
	// PasskeyOrigin fixes the address passkeys belong to (from
	// -passkey-origin, checked with PasskeyOrigin); "" = the address in use.
	PasskeyOrigin string
	// Backups is the backup folder (Admin → Backups); nil = no backups.
	Backups *backup.Manager
	// StoreKind is where chats are kept: file, mysql or memory.
	StoreKind string
	// Activity is the admins' activity log (nil = none).
	Activity *activity.Log
	// PushContact is the contact push services get with each notification
	// (mailto: or https:); "" = the email sender address, or the site.
	PushContact string
	// TestCopy: a test copy of a Lounge (-test-copy), e.g. of a restored
	// backup: it never sends emails or push notifications, so it can't reach
	// the real people in its data (testcopy.go).
	TestCopy bool
	// Storage: the folders the Lounge keeps things in (data, media,
	// backups), for Admin → Storage (storage.go).
	Storage []StorageDir
}

type Gateway struct {
	ssoC    ssoCache // the single sign-on provider (sso.go)
	metrics metrics  // what /metrics shows (metrics.go)
	// metricsIPs: wrong tokens at /metrics, by address.
	metricsIPs *limiter
	version    string    // the server's version (dashboard)
	started    time.Time // when it started (dashboard)
	notify     *notifier // email notifications while away (notify.go)
	// setup: while the server has no accounts, creating the first one (the
	// first admin) needs this token, printed in the server's log.
	setup struct {
		mu    sync.Mutex
		token string
	}
	preview PreviewConfig
	proxies []netip.Prefix
	// Sign-in protection (audit M4): every auth request per address, failed
	// passwords per username across all addresses, sign-ups per address.
	authIPs, userGuard, signups *limiter
	apiLimit                    apiLimiter // requests per API token (apiaccess.go)
	// two-step sign-in (mfa.go): tries per ticket, wrong codes and emailed codes per person
	mfaTickets         mfaTickets
	mfaFails, mfaMails *limiter
	// passkeys (passkeys.go): open challenges, and the fixed address if any
	pkChallenges  passkeyChallenges
	passkeyOrigin string
	backups       *backup.Manager
	storeKind     string
	storage       []StorageDir
	offsiteSt     offsiteState // off-site backups (offsite.go)
	activity      *activity.Log
	push          pushState
	pushContact   string
	testCopy      bool
	pushClient    *http.Client // nil = the default (tests replace it)
	adds          *limiter     // people added to rooms, per person per hour (audit L6)
	streams       streamCount
	media         *media.Store
	srv           *server.Server
	chat          *chat.Service
	tools         *tools.Registry
	sess          *sessions
	admins        map[string]bool
	log           *log.Logger
	limiter       *limiter
	uploads       *limiter // profile picture uploads per user per hour
	// pictures shared in conversations, per user per hour
	chatUploads    *limiter
	actions        actionLimiter // ratelimit.go
	dictations     *limiter      // recordings transcribed, per user per hour
	dictationPeeks *limiter      // live-word looks at recordings still going on
	pagePictures   *limiter      // library pages drawn for the page viewer, per user per hour
	videos         *limiter      // video clips started, per user per hour
	drafts         *limiter      // suggested replies, per user per hour
	botDrafts      *limiter      // bots written from a description, per user per hour
	modelLists     *limiter      // fresh model lists asked of backends, per user per hour
	ratings        *limiter      // 👍/👎 on bot replies, per user per hour
	learns         *limiter      // "Learn now", per user per hour
	codeRuns       *limiter      // people's commands in code sessions, per minute
	mails          *limiter      // confirmation emails and email changes, per user per hour
	resets         *limiter      // "forgot password" requests, per address and per account
	avatars        avatarState
	assets         *assets
}

const codeForbidden = -32003

// codeTooMany: a person did something too often (ratelimit.go).
const codeTooMany = -32029

var handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{1,31}$`)

func New(cfg Config) (*Gateway, error) {
	if cfg.Server == nil || cfg.Chat == nil || cfg.Tools == nil {
		return nil, errors.New("web: Server, Chat and Tools are required")
	}
	secret := cfg.Secret
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, err
		}
	} else if len(secret) < 32 {
		return nil, errors.New("web: session secret must be at least 32 bytes")
	}
	g := &Gateway{
		version: cfg.Version, started: time.Now(),
		srv: cfg.Server, chat: cfg.Chat, tools: cfg.Tools, media: cfg.Media,
		sess:           &sessions{secret: secret, secure: cfg.SecureCookies},
		preview:        cfg.Preview,
		passkeyOrigin:  cfg.PasskeyOrigin,
		backups:        cfg.Backups,
		activity:       cfg.Activity,
		pushContact:    cfg.PushContact,
		testCopy:       cfg.TestCopy,
		storeKind:      cfg.StoreKind,
		storage:        cfg.Storage,
		admins:         map[string]bool{},
		log:            cfg.Logger,
		limiter:        newLimiter(),
		uploads:        &limiter{failures: map[string][]time.Time{}, max: 30, window: time.Hour},
		chatUploads:    &limiter{failures: map[string][]time.Time{}, max: 300, window: time.Hour},
		dictations:     &limiter{failures: map[string][]time.Time{}, max: 240, window: time.Hour},
		dictationPeeks: &limiter{failures: map[string][]time.Time{}, max: 2400, window: time.Hour}, // live words: a look every couple of seconds
		pagePictures:   &limiter{failures: map[string][]time.Time{}, max: 1200, window: time.Hour},
		videos:         &limiter{failures: map[string][]time.Time{}, max: 40, window: time.Hour},
		drafts:         &limiter{failures: map[string][]time.Time{}, max: 200, window: time.Hour},
		botDrafts:      &limiter{failures: map[string][]time.Time{}, max: 30, window: time.Hour},
		modelLists:     &limiter{failures: map[string][]time.Time{}, max: 120, window: time.Hour},
		ratings:        &limiter{failures: map[string][]time.Time{}, max: 120, window: time.Hour},
		learns:         &limiter{failures: map[string][]time.Time{}, max: 20, window: time.Hour},
		codeRuns:       &limiter{failures: map[string][]time.Time{}, max: 60, window: time.Minute},
		mails:          &limiter{failures: map[string][]time.Time{}, max: 6, window: time.Hour},
		resets:         &limiter{failures: map[string][]time.Time{}, max: 5, window: time.Hour},
		authIPs:        &limiter{failures: map[string][]time.Time{}, max: 60, window: 10 * time.Minute},
		metricsIPs:     &limiter{failures: map[string][]time.Time{}, max: 20, window: 10 * time.Minute},
		userGuard:      &limiter{failures: map[string][]time.Time{}, max: 100, window: 15 * time.Minute},
		signups:        &limiter{failures: map[string][]time.Time{}, max: 10, window: time.Hour},
		mfaFails:       &limiter{failures: map[string][]time.Time{}, max: mfaUserTries, window: 15 * time.Minute},
		mfaMails:       &limiter{failures: map[string][]time.Time{}, max: 5, window: 15 * time.Minute},
		adds:           &limiter{failures: map[string][]time.Time{}, max: 60, window: time.Hour},
		notify:         newNotifier(),
	}
	proxies, err := parseProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}
	g.proxies = proxies
	g.sess.https = g.requestIsHTTPS
	assets, err := newAssets()
	if err != nil {
		return nil, err
	}
	g.assets = assets
	if g.log == nil {
		g.log = log.New(io.Discard, "", 0)
	}
	for _, a := range cfg.Admins {
		if a = strings.TrimSpace(a); a != "" {
			g.admins[a] = true
		}
	}
	g.chat.SetReservedUsers(func(id string) bool { return g.admins[id] }) // new SSO accounts don't take -admins names
	g.chat.SetModelObserver(g.metrics.model)
	g.chat.ApplyProxy() // an admin's outbound proxy, if they set one (outbound.go)
	if g.activity != nil {
		g.chat.SetActivityPruner(func(cutoff time.Time) { // retention (datacontrols.go)
			if n, err := g.activity.Prune(cutoff); err != nil {
				g.log.Printf("activity log: trimming: %v", err)
			} else if n > 0 {
				g.log.Printf("activity log: trimmed %d old entries", n)
			}
		})
	}
	if g.noUsersYet(context.Background()) {
		raw := make([]byte, 24)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		g.setup.token = base64.RawURLEncoding.EncodeToString(raw)
	}
	g.chat.OnMessage(g.onMessage)
	g.chat.OnActivity(g.agentActivity) // agents' webhooks (agents.go)
	g.chat.OnAgentAlert(g.agentAlert)  // owners and admins hear about their agents (agents.go)
	g.chat.SetScheduleGuard(g.scheduleGuard)
	// -signup sets the default; an admin's choice in Settings wins.
	g.chat.SetFeatureDefault(chat.FeatureSignup, cfg.AllowSignup)
	if g.backups != nil {
		g.backups.SetAfter(g.offsiteAfter) // an encrypted copy off-site, when set up (offsite.go)
	}
	return g, nil
}

// Handler serves the UI at / plus its /ui/ endpoints.
func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.HandlerFunc(g.assets.serveStatic)))
	mux.HandleFunc("GET /{$}", g.assets.serveIndex)
	mux.HandleFunc("POST /ui/auth/signup", g.authLimit(g.handleSignup))
	mux.HandleFunc("POST /ui/auth/login", g.authLimit(g.handleLogin))
	mux.HandleFunc("POST /ui/auth/logout", g.handleLogout)
	mux.HandleFunc("GET /ui/auth/me", g.withUser(func(w http.ResponseWriter, r *http.Request, me *chat.User) {
		writeJSON(w, http.StatusOK, map[string]any{"user": me, "signup": g.signupOpen(r.Context())})
	}))
	mux.HandleFunc("GET /ui/auth/session", g.handleSession)
	mux.HandleFunc("POST /ui/auth/password", g.withUser(g.handleChangePassword))
	mux.HandleFunc("POST /ui/auth/confirm", g.withUser(g.handleConfirmPassword))
	mux.HandleFunc("POST /ui/auth/logout-others", g.withUser(g.handleLogoutOthers))
	mux.HandleFunc("POST /ui/auth/mfa/send", g.authLimit(g.handleMFASend))
	mux.HandleFunc("GET /ui/auth/sso/start", g.authLimit(g.handleSSOStart)) // sso.go
	mux.HandleFunc("GET /ui/auth/sso/callback", g.authLimit(g.handleSSOCallback))
	mux.HandleFunc("POST /ui/auth/sso/mfa", g.authLimit(g.handleSSOMFA))
	mux.HandleFunc("POST /ui/auth/mfa/verify", g.authLimit(g.handleMFAVerify))
	mux.HandleFunc("GET /ui/backup/{token}", g.withUser(g.handleBackupDownload))
	mux.HandleFunc("GET /ui/adminhelp/img/{name}", g.withUser(g.handleAdminHelpImage)) // adminhelp.go
	mux.HandleFunc("GET /sw.js", g.handleServiceWorker)
	mux.HandleFunc("GET /manifest.webmanifest", g.handleManifest)
	mux.HandleFunc("POST /ui/auth/passkey/options", g.authLimit(g.handlePasskeyOptions))
	mux.HandleFunc("POST /ui/auth/passkey/login", g.authLimit(g.handlePasskeyLogin))
	mux.HandleFunc("POST /ui/auth/passkey/confirm-options", g.withUser(g.handlePasskeyConfirmOptions))
	mux.HandleFunc("POST /ui/auth/passkey/confirm", g.withUser(g.handlePasskeyConfirm))
	mux.HandleFunc("POST /ui/auth/passkey/register-options", g.withUser(g.handlePasskeyRegisterOptions))
	mux.HandleFunc("POST /ui/auth/passkey/register", g.withUser(g.handlePasskeyRegister))
	mux.HandleFunc("POST /ui/auth/verify", g.authLimit(g.handleVerify))
	mux.HandleFunc("POST /ui/auth/forgot", g.authLimit(g.handleForgot))
	mux.HandleFunc("POST /ui/auth/reset", g.authLimit(g.handleReset))
	mux.HandleFunc("POST /ui/auth/invite", g.authLimit(g.handleInviteInfo))
	mux.HandleFunc("POST /ui/auth/accept", g.authLimit(g.handleAcceptInvite))
	mux.HandleFunc("POST /ui/rpc", g.withUser(g.handleRPC))
	mux.HandleFunc("/lounge/mcp", g.handleAgentMCP)        // agents (agentmcp.go)
	mux.HandleFunc("GET /v1/models", g.handleOpenAIModels) // bots as models (openai.go)
	mux.HandleFunc("POST /v1/chat/completions", g.handleOpenAIChat)
	mux.HandleFunc("GET /ui/events", g.withUser(g.handleEvents))
	mux.HandleFunc("GET /ui/media/{conv}/{image}", g.withUser(g.handleMedia))
	mux.HandleFunc("GET /ui/audio/{conv}/{message}", g.withUser(g.feature(chat.FeatureVoice, "Reading aloud", g.handleAudio)))
	mux.HandleFunc("GET /ui/voice-preview", g.withUser(g.feature(chat.FeatureVoice, "Reading aloud", g.handleVoicePreview)))
	mux.HandleFunc("POST /ui/avatar", g.withUser(g.handleAvatarUpload))
	mux.HandleFunc("POST /ui/upload", g.withUser(g.feature(chat.FeatureUploads, "Sharing photos", g.handleUpload)))
	mux.HandleFunc("GET /ui/export/{token}", g.withUser(g.handleExport))
	mux.HandleFunc("GET /ui/doc/{conv}/{id}", g.withUser(g.handleDoc))
	mux.HandleFunc("GET /ui/file/{conv}/{id}", g.withUser(g.handleSharedFile))
	mux.HandleFunc("POST /ui/e2e-file", g.withUser(g.handleSealedUpload))
	mux.HandleFunc("POST /ui/skill-import", g.withUser(g.handleSkillImport))
	mux.HandleFunc("GET /ui/skill-export/{id}", g.withUser(g.handleSkillExport))
	mux.HandleFunc("GET /ui/e2e-file/{conv}/{id}", g.withUser(g.handleSealedFile))
	mux.HandleFunc("GET /ui/library/{bot}/{id}", g.withUser(g.handleLibraryDoc))
	mux.HandleFunc("GET /ui/library/{bot}/{id}/page/{n}", g.withUser(g.handleLibraryPage))
	mux.HandleFunc("POST /ui/lab/upload", g.withUser(g.handleLabUpload))
	mux.HandleFunc("POST /ui/mydocs/upload", g.withUser(g.handleMyDocsUpload))
	mux.HandleFunc("GET /ui/mydocs/{id}", g.withUser(g.handleMyDoc))
	mux.HandleFunc("POST /ui/collections/{id}/upload", g.withUser(g.handleCollectionUpload))
	mux.HandleFunc("GET /ui/collections/{id}/{doc}", g.withUser(g.handleCollectionDoc))
	mux.HandleFunc("POST /ui/spend/read", g.withUser(g.handleSpendRead))
	mux.HandleFunc("GET /ui/lab/{id}/page/{n}", g.withUser(g.handleLabPage))
	mux.HandleFunc("POST /ui/library/upload", g.withUser(g.handleLibraryUpload))
	mux.HandleFunc("POST /ui/transcribe", g.withUser(g.feature(chat.FeatureDictation, "Dictation", g.handleTranscribe)))
	mux.HandleFunc("GET /ui/avatars/{file}", g.withUser(g.handleAvatar))
	mux.HandleFunc("GET /ui/projects/{conv}/{msg}/{what}", g.withUser(g.feature(chat.FeatureFiles, "Files", g.handleProjectDownload)))
	mux.HandleFunc("GET /ui/code/{conv}/workspace.tar", g.withUser(g.feature(chat.FeatureCode, "Code sessions", g.handleCodeDownload)))
	mux.HandleFunc("POST /ui/code/{conv}/upload", g.withUser(g.feature(chat.FeatureCode, "Code sessions", g.handleCodeUpload)))        // codesync.go
	mux.HandleFunc("POST /ui/code/{conv}/upload-zip", g.withUser(g.feature(chat.FeatureCode, "Code sessions", g.handleCodeUploadZip))) // codesync.go
	mux.HandleFunc("GET /ui/code/{conv}/raw", g.withUser(g.feature(chat.FeatureCode, "Code sessions", g.handleCodeRaw)))
	mux.HandleFunc("POST /ui/projects/upload", g.withUser(g.feature(chat.FeatureFiles, "Files", g.handleProjectUpload)))
	mux.HandleFunc("GET /ui/preview/{token}/{file...}", g.handleSamePreview)
	mux.HandleFunc("GET /share/{id}", g.handleShare)                                       // published artifacts (publishing.go)
	mux.HandleFunc("GET /metrics", g.handleMetrics)                                        // for a monitoring token (metrics.go)
	mux.HandleFunc("GET /ui/holds/export/{token}", g.withUser(g.handleHoldExport))         // datacontrols.go
	mux.HandleFunc("GET /ui/connectors/start", g.authLimit(g.withUser(g.handleConnStart))) // connectors.go
	mux.HandleFunc("GET /ui/connectors/callback", g.authLimit(g.withUser(g.handleConnCallback)))
	lounge := g.securityHeaders(g.countRequests(mux))
	previews := g.PreviewHandler()
	previewHost := ""
	if u, err := url.Parse(g.preview.URL); err == nil && g.preview.URL != "" {
		previewHost = strings.ToLower(u.Hostname())
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A preview subdomain pointing at this same listener gets previews only.
		if previewHost != "" && strings.ToLower(hostOnly(r.Host)) == previewHost {
			previews.ServeHTTP(w, r)
			return
		}
		lounge.ServeHTTP(w, r)
	})
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func (g *Gateway) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		frames := "'self'" // previews: sandboxed frames, from their own address when set up
		if o := g.previewOrigin(r); o != "" {
			frames = o
		}
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; "+
			"frame-src "+frames+"; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		// Only this site may use the microphone (for dictation); nothing else.
		h.Set("Permissions-Policy", "microphone=(self), camera=(), geolocation=(), payment=(), usb=(), serial=(), bluetooth=()")
		h.Set("Referrer-Policy", "same-origin")
		// Mutating requests must come from our own JavaScript: browsers won't
		// let another site set this header without a CORS preflight we never allow.
		// (API requests carry a token, never cookies, so another site can't
		// make them on someone's behalf: apiaccess.go.)
		if r.Method == http.MethodPost && r.Header.Get("X-Lounge") != "1" && !isAPIPath(r.URL.Path) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing X-Lounge header"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- auth endpoints

type credentials struct {
	Setup       string `json:"setup"` // the setup token, for the very first account
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"` // optional (required when the server requires a confirmed email)
}

// SetupToken is what the first account needs while there are no accounts
// ("" once someone has signed up).
func (g *Gateway) SetupToken() string {
	g.setup.mu.Lock()
	defer g.setup.mu.Unlock()
	return g.setup.token
}

func (g *Gateway) handleSignup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	// The first account becomes admin, so it needs the setup token from the
	// server's log: otherwise whoever reaches a new server first owns it.
	// The lock makes "no accounts yet" and creating the account one step.
	g.setup.mu.Lock()
	first := g.noUsersYet(r.Context())
	if !first {
		g.setup.mu.Unlock()
	} else {
		defer g.setup.mu.Unlock()
		if g.setup.token == "" || subtle.ConstantTimeCompare([]byte(c.Setup), []byte(g.setup.token)) != 1 {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "This Lounge isn't set up yet. Open the setup link from the server's log to create the first (admin) account.", "needs_setup": true})
			return
		}
	}
	if !first && g.signups.blocked(g.limitKey(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many new accounts from your network. Try again later."})
		return
	}
	if !first && g.chat.SSORequired() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": ssoRequiredMsg})
		return
	}
	if !first && !g.chat.FeatureOn(chat.FeatureSignup) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Sign-ups are closed on this server. Ask an admin for an account."})
		return
	}
	// Names given in -admins are admins whoever holds them, so they can't be
	// claimed by signing up; an admin creates them (or the first account is one).
	if !first && g.admins[strings.ToLower(strings.TrimSpace(c.Username))] {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "That username is reserved. Pick another."})
		return
	}
	isAdmin := first
	required := g.chat.FeatureOn(chat.FeatureVerifyEmail) && !isAdmin
	if required && strings.TrimSpace(c.Email) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "This server needs an email address: you'll get a link to confirm it."})
		return
	}
	u, status, msg := g.createAccount(r.Context(), c, isAdmin)
	if msg != "" {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	if u.Email != "" {
		if err := g.sendVerification(r.Context(), &u); err != nil && required {
			g.log.Printf("web: confirmation email for %s: %v", u.ID, err)
		}
	}
	g.signups.fail(g.limitKey(r))
	if first {
		g.setup.token = "" // used up
		g.log.Printf("web: %s created the first account (admin)", u.ID)
	}
	g.note(r, u.ID, "account-created", "", true, "", "how", "sign-up")
	g.startSession(w, r, u.ID, u.PasswordHash, time.Now(), "new account")
	writeJSON(w, http.StatusOK, map[string]any{"user": g.decorate(&u), "needs_verify": g.needsVerify(&u)})
}

// signupOpen: an admin allows sign-ups, or nobody has an account yet (so the
// first person can always get in and become admin).
func (g *Gateway) signupOpen(ctx context.Context) bool {
	return g.chat.FeatureOn(chat.FeatureSignup) || g.noUsersYet(ctx)
}

func (g *Gateway) noUsersYet(ctx context.Context) bool {
	users, err := g.chat.Store().ListUsers(ctx, 1)
	return err == nil && len(users) == 0
}

// createAccount checks and creates an account. On failure it returns an
// HTTP status and a message for people.
func (g *Gateway) createAccount(ctx context.Context, c credentials, admin bool) (chat.User, int, string) {
	c.Username = strings.ToLower(strings.TrimSpace(c.Username))
	switch {
	case !handleRe.MatchString(c.Username):
		return chat.User{}, http.StatusBadRequest, "Usernames are 2-32 characters: lowercase letters, numbers, dots, dashes and underscores."
	case len(c.Password) < 8 || len(c.Password) > 200:
		return chat.User{}, http.StatusBadRequest, "Passwords need at least 8 characters."
	}
	if strings.TrimSpace(c.DisplayName) == "" {
		c.DisplayName = c.Username
	}
	email := ""
	if strings.TrimSpace(c.Email) != "" {
		var ok bool
		if email, ok = mail.ValidAddress(c.Email); !ok {
			return chat.User{}, http.StatusBadRequest, "That doesn't look like an email address."
		}
		if g.emailTaken(ctx, email) {
			return chat.User{}, http.StatusConflict, "That email address can't be used. If it's yours, sign in or reset your password."
		}
	}
	hash, err := hashPassword(c.Password)
	if err != nil {
		return chat.User{}, http.StatusInternalServerError, "Couldn't create the account."
	}
	u, err := g.chat.CreateUser(ctx, chat.User{
		ID: c.Username, DisplayName: strings.TrimSpace(c.DisplayName), PasswordHash: hash, IsAdmin: admin,
		Profile: chat.Profile{Avatar: strings.ToUpper(c.Username[:1]), Color: pickColor(c.Username)},
	})
	var ie *chat.InputError
	switch {
	case errors.Is(err, chat.ErrExists):
		return chat.User{}, http.StatusConflict, "That username is taken."
	case errors.As(err, &ie):
		return chat.User{}, http.StatusBadRequest, ie.Msg
	case err != nil:
		g.log.Printf("web: creating account %s: %v", c.Username, err)
		return chat.User{}, http.StatusInternalServerError, "Couldn't create the account."
	}
	if email != "" {
		if e := g.setEmail(ctx, u.ID, email, false); e != nil {
			g.log.Printf("web: email for new account %s: %s", u.ID, e.Message) // they can add it in their profile
		} else {
			u.Email = email
		}
	}
	return u, 0, ""
}

func (g *Gateway) handleLogin(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	c.Username = strings.ToLower(strings.TrimSpace(c.Username))
	// Lockouts are per username *and* address, so someone elsewhere can't
	// lock you out; a looser per-username limit slows guessing from many
	// places, except from a browser that has signed in to the account
	// before, which has a limit of its own (knowndevice.go).
	pair := c.Username + "|" + g.limitKey(r)
	guard := g.guardKey(r, c.Username)
	if g.limiter.blocked(pair) || g.userGuard.blocked(guard) {
		g.note(r, "", "sign-in", c.Username, false, "locked out after too many tries", "how", "password")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many failed sign-ins. Try again in 15 minutes."})
		return
	}
	u, err := g.chat.Store().GetUser(r.Context(), c.Username)
	hash := dummyHash()
	if err == nil && u.PasswordHash != "" {
		hash = u.PasswordHash
	}
	if !checkPassword(c.Password, hash) || err != nil || u.PasswordHash == "" {
		g.limiter.fail(pair)
		g.userGuard.fail(guard)
		g.note(r, "", "sign-in", c.Username, false, "wrong username or password", "how", "password")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "That username and password don't match."})
		return
	}
	g.limiter.reset(pair)
	if g.ssoBlocks(&u) { // (checked after the password, so it doesn't tell who's an admin)
		g.note(r, u.ID, "sign-in", "", false, "single sign-on is required", "how", "password")
		writeJSON(w, http.StatusForbidden, map[string]any{"error": ssoRequiredMsg, "sso": true})
		return
	}
	// Two-step sign-in: the password alone doesn't start a session.
	if st, err := g.chat.MFA(r.Context(), u.ID); err != nil {
		g.log.Printf("web: two-step settings for %s: %v", u.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't sign you in right now. Try again."})
		return
	} else if st.On() {
		g.mfaChallenge(w, &u, st)
		return
	}
	g.note(r, u.ID, "sign-in", "", true, "", "how", "password")
	g.startSession(w, r, u.ID, u.PasswordHash, time.Now(), "password")
	writeJSON(w, http.StatusOK, map[string]any{"user": g.decorate(&u)})
}

func (g *Gateway) handleLogout(w http.ResponseWriter, r *http.Request) {
	if u, sess, err := g.sessionOf(r); err == nil {
		if sess.SID != "" {
			_ = g.chat.RemoveDevice(r.Context(), u.ID, sess.SID)
			_ = g.chat.RemovePushSubsOf(r.Context(), u.ID, func(device string) bool { return device != sess.SID })
		}
		g.note(r, u.ID, "sign-out", "", true, "")
		g.chat.LockSpending(u.ID) // signing out locks their spending (chat/spending.go)
	}
	g.sess.clear(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSession reports who is signed in (user is null when nobody is),
// without a 401, so the first page load stays quiet.
func (g *Gateway) handleSession(w http.ResponseWriter, r *http.Request) {
	_, mailReady := g.mailConfig(r.Context())
	out := map[string]any{"user": nil, "signup": g.signupOpen(r.Context()), "needs_setup": g.noUsersYet(r.Context()), "mail": mailReady,
		"email_required": g.chat.FeatureOn(chat.FeatureVerifyEmail)}
	out["passkeys"] = g.chat.FeatureOn(chat.FeaturePasskeys)
	if g.chat.SSOActive() { // the sign-in page's button
		c := g.chat.SSO()
		out["sso"] = map[string]any{"label": c.Label, "required": c.Require}
		out["signup"] = out["signup"].(bool) && !c.Require
	}
	if u, err := g.sessionUser(r); err == nil {
		out["user"] = u
		out["needs_verify"] = g.needsVerify(u)
		if set, err := g.chat.Passkeys(r.Context(), u.ID); err == nil {
			out["my_passkeys"] = len(set.Keys)
		}
		out["my_sso"] = g.chat.SSOActive() && len(g.chat.SSOLinksOf(u.ID)) > 0 // "confirm it's you" can use it
	}
	writeJSON(w, http.StatusOK, out)
}

// feature refuses a request while an admin has switched its feature off.
func (g *Gateway) feature(key, label string, h func(http.ResponseWriter, *http.Request, *chat.User)) func(http.ResponseWriter, *http.Request, *chat.User) {
	return func(w http.ResponseWriter, r *http.Request, me *chat.User) {
		if !g.chat.FeatureOn(key) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": label + " is turned off on this server."})
			return
		}
		h(w, r, me)
	}
}

// sessionUser returns the signed-in person. A session ends when the account
// is deleted or its password changes.
func (g *Gateway) sessionUser(r *http.Request) (*chat.User, error) {
	u, _, err := g.sessionOf(r)
	return u, err
}

// sessionOf returns the signed-in person and their session. A session ends
// when the account is deleted, its password changes, or it's signed out
// everywhere.
func (g *Gateway) sessionOf(r *http.Request) (*chat.User, session, error) {
	sess, err := g.sess.read(r)
	if err != nil {
		return nil, sess, err
	}
	u, err := g.chat.Store().GetUser(r.Context(), sess.UserID)
	if err != nil {
		return nil, sess, err
	}
	if subtle.ConstantTimeCompare([]byte(sess.Pass), []byte(passMark(u.PasswordHash))) != 1 {
		return nil, sess, errors.New("password changed since sign-in")
	}
	// A sign-in must name the account's epoch and a device record, both
	// random and kept only in the database: the signing key alone can't make
	// one that works. (Older cookies without them sign in again.)
	if sess.Epoch == "" || sess.SID == "" {
		return nil, sess, errors.New("sign in again")
	}
	if subtle.ConstantTimeCompare([]byte(sess.Epoch), []byte(g.chat.SessionEpoch(u.ID))) != 1 &&
		subtle.ConstantTimeCompare([]byte(sess.Epoch), []byte(g.chat.SessionEpochFresh(u.ID))) != 1 { // another server may have just set it
		return nil, sess, errors.New("signed out everywhere")
	}
	if !g.chat.HasDevice(u.ID, sess.SID) { // signed out from Your profile → Where you're signed in
		return nil, sess, errors.New("signed out on this device")
	}
	return g.decorate(&u), sess, nil
}

// startSession signs someone in; authAt is when they last typed their
// password, and how how they signed in (for the device list). The same
// browser keeps its device record (renewals, confirming it's you).
func (g *Gateway) startSession(w http.ResponseWriter, r *http.Request, userID, passwordHash string, authAt time.Time, how ...string) {
	ctx := r.Context()
	mark := passMark(passwordHash)
	sid := ""
	if old, err := g.sess.read(r); err == nil && old.UserID == userID && old.SID != "" && g.chat.RenewDevice(ctx, userID, old.SID, mark) {
		sid = old.SID
	}
	if sid == "" {
		d := chat.Device{Agent: agentOf(r.UserAgent()), IP: g.clientIP(r), Pass: mark}
		if len(how) > 0 {
			d.How = how[0]
		}
		var err error
		if sid, err = g.chat.AddDevice(ctx, userID, d); err != nil {
			g.log.Printf("web: recording the sign-in of %s: %v", userID, err) // without a record the sign-in won't work: they'll be asked again
		}
	}
	epoch, err := g.chat.EnsureSessionEpoch(ctx, userID)
	if err != nil {
		g.log.Printf("web: session epoch for %s: %v", userID, err)
	}
	g.sess.issue(w, r, userID, passwordHash, epoch, authAt, sid)
	g.rememberDevice(w, r, userID)
}

type authAtKey struct{}

// recentlyAuthenticated: the password was typed within reauthWindow.
func recentlyAuthenticated(ctx context.Context) bool {
	t, _ := ctx.Value(authAtKey{}).(time.Time)
	return time.Since(t) < reauthWindow
}

func (g *Gateway) withUser(h func(http.ResponseWriter, *http.Request, *chat.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, sess, err := g.sessionOf(r)
		if err != nil {
			if _, cerr := r.Cookie(cookieName); cerr == nil {
				g.sess.clear(w)
			}
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Sign in to continue.", "signup": g.signupOpen(r.Context())})
			return
		}
		// Until they confirm their email (when required), people can only
		// reach their account: sign-in endpoints and the email methods.
		if g.needsVerify(u) && r.URL.Path != "/ui/rpc" && !strings.HasPrefix(r.URL.Path, "/ui/auth/") {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "Confirm your email address first.", "needs_verify": true})
			return
		}
		g.notify.markSeen(u.ID) // they're here: no emails about what they can see
		g.chat.NoteActive(u.ID) // the dashboard's "active today"
		if !u.IsAdmin {         // bots don't run admin-only tools for them
			r = r.WithContext(chat.WithUntrusted(r.Context()))
		}
		authAt := time.Unix(sess.AuthAt, 0)
		r = r.WithContext(context.WithValue(r.Context(), authAtKey{}, authAt))
		if time.Since(time.Unix(sess.Issued, 0)) > sessionRenew { // in use: keep it going
			g.startSession(w, r, u.ID, u.PasswordHash, authAt)
		}
		if sess.SID != "" {
			g.chat.TouchDevice(r.Context(), u.ID, sess.SID, g.clientIP(r))
			r = r.WithContext(context.WithValue(r.Context(), deviceKey{}, sess.SID))
		}
		h(w, r, u)
	}
}

func (g *Gateway) decorate(u *chat.User) *chat.User {
	u.IsAdmin = u.IsAdmin || g.admins[u.ID]
	return u
}

// handleMedia serves a picture to people who can read its conversation.
func (g *Gateway) handleMedia(w http.ResponseWriter, r *http.Request, me *chat.User) {
	if g.media == nil {
		http.NotFound(w, r)
		return
	}
	convID, image := r.PathValue("conv"), r.PathValue("image")
	if i := strings.IndexByte(image, '.'); i >= 0 { // the extension in the URL is cosmetic
		image = image[:i]
	}
	if _, e := g.readable(r.Context(), me, convID); e != nil {
		http.NotFound(w, r)
		return
	}
	path, ext, err := g.media.PicturePath(convID, image)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", media.PictureType(ext))
	h.Set("Cache-Control", "private, max-age=31536000, immutable") // ids never change
	if r.URL.Query().Get("download") == "1" {
		h.Set("Content-Disposition", `attachment; filename="lounge-`+image[:8]+`.`+ext+`"`)
	}
	http.ServeFile(w, r, path)
}

// handleAudio reads a message aloud for people who can read its conversation.
// The first request makes the audio (which can take a few seconds); after
// that it's served from disk.
func (g *Gateway) handleAudio(w http.ResponseWriter, r *http.Request, me *chat.User) {
	convID, msgID := r.PathValue("conv"), strings.TrimSuffix(r.PathValue("message"), ".wav")
	if _, e := g.readable(r.Context(), me, convID); e != nil {
		http.NotFound(w, r)
		return
	}
	path, err := g.chat.Speak(r.Context(), convID, msgID)
	if err != nil {
		g.audioError(w, err)
		return
	}
	// The file name changes with the voice and the text, so it's the ETag:
	// the browser checks back each time, and only downloads audio again when
	// someone's voice (or the message) changed.
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", `"`+strings.TrimSuffix(filepath.Base(path), ".wav")+`"`)
	http.ServeFile(w, r, path)
}

// handleVoicePreview plays a short sample in a voice, for the voice pickers.
func (g *Gateway) handleVoicePreview(w http.ResponseWriter, r *http.Request, _ *chat.User) {
	q := r.URL.Query()
	wav, err := g.chat.SpeakText(r.Context(), q.Get("backend"), q.Get("speaker"), "")
	if err != nil {
		g.audioError(w, err)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	// ServeContent answers Range requests, which Safari needs to play audio.
	http.ServeContent(w, r, "preview.wav", time.Time{}, bytes.NewReader(wav))
}

func (g *Gateway) audioError(w http.ResponseWriter, err error) {
	var ie *chat.InputError
	switch {
	case errors.As(err, &ie):
		http.Error(w, ie.Msg, http.StatusBadRequest)
	case errors.Is(err, chat.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		g.log.Printf("web: reading aloud: %v", err)
		http.Error(w, err.Error(), http.StatusBadGateway)
	}
}

// ---------------------------------------------------------------- rpc

func (g *Gateway) handleRPC(w http.ResponseWriter, r *http.Request, me *chat.User) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	resp := mcp.Response{JSONRPC: mcp.JSONRPCVersion, ID: req.ID}
	fn, ok := methods[req.Method]
	switch {
	case !ok:
		resp.Error = mcp.NewError(mcp.CodeMethodNotFound, "unknown method %s", req.Method)
	case g.needsVerify(me) && !verifyAllowed[req.Method]:
		resp.Error = verifyError()
	case sensitiveMethods[req.Method] && !recentlyAuthenticated(r.Context()):
		resp.Error = reauthError()
	case g.limitHit(me, req.Method):
		resp.Error = mcp.NewError(codeTooMany, "That's a lot in a short time. Wait a moment and try again.")
	default:
		resp.Result, resp.Error = g.safeCall(r.Context(), fn, me, req.Params, req.Method)
	}
	g.metrics.rpc(req.Method, ok, resp.Error)
	if ok && audited(req.Method) {
		target, detail := paramsNote(req.Params)
		errText := ""
		if resp.Error != nil {
			errText = resp.Error.Message
		}
		g.note(r, me.ID, req.Method, target, resp.Error == nil, errText, detail...)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (g *Gateway) safeCall(ctx context.Context, fn method, me *chat.User, params json.RawMessage, name string) (res any, e *mcp.Error) {
	defer func() {
		if p := recover(); p != nil {
			g.log.Printf("web: panic in %s: %v", name, p)
			res, e = nil, mcp.NewError(mcp.CodeInternal, "internal error")
		}
	}()
	if len(params) == 0 || string(params) == "null" {
		params = json.RawMessage(`{}`)
	}
	return fn(g, ctx, me, params)
}

// call dispatches an MCP server method with the given params.
func (g *Gateway) call(ctx context.Context, method string, params any) (any, *mcp.Error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	resp := g.srv.Dispatch(ctx, mcp.Request{JSONRPC: mcp.JSONRPCVersion, ID: json.RawMessage(`"ui"`), Method: method, Params: raw})
	if resp == nil {
		return nil, mcp.NewError(mcp.CodeInternal, "no response from %s", method)
	}
	return resp.Result, resp.Error
}

// ---------------------------------------------------------------- helpers

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "expected application/json"})
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// pickColor gives new accounts a stable starting colour from a palette that
// reads well on both themes.
func pickColor(seed string) string {
	palette := []string{"#3E7CB1", "#B5523B", "#4F8A5B", "#8C5BA8", "#C2862F", "#2F8C8C", "#B04A78", "#6A7A2E"}
	var h uint32
	for _, c := range seed {
		h = h*31 + uint32(c)
	}
	return palette[h%uint32(len(palette))]
}
