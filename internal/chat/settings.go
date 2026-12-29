package chat

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"sync"
	"time"
)

// Server settings: switches admins flip in the Lounge to turn features on or
// off for everyone. They're stored (so they survive restarts) and cached
// here; other server processes sharing the database pick up a change within
// settingsTTL.

// Feature is one switch.
type Feature struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Help    string `json:"help"`
	Group   string `json:"group"`
	Default bool   `json:"default"`
}

const (
	FeatureSignup           = "signup"
	FeatureVerifyEmail      = "verify_email"
	FeatureUserBots         = "user_bots"
	FeatureUserRooms        = "user_rooms"
	FeaturePictures         = "pictures"
	FeaturePictureMarkers   = "picture_markers"
	FeatureUploads          = "uploads"
	FeatureVideos           = "videos"
	FeatureVoice            = "voice"
	FeatureDictation        = "dictation"
	FeatureAutoReplies      = "auto_replies"
	FeatureStandIns         = "stand_ins"
	FeatureSuggestions      = "suggestions"
	FeatureWebSearch        = "web_search"
	FeatureFiles            = "files"
	FeatureStreaming        = "streaming"
	FeatureLinkPreviews     = "link_previews"
	FeatureCloudFallback    = "cloud_fallback"
	FeatureTranslation      = "translation"
	FeatureFeeds            = "feeds"
	FeatureFeedsLAN         = "feeds_lan"
	FeatureBrowserDictation = "browser_dictation"
	// FeatureUserMemory is in usermemory.go.

	settingsTTL = 15 * time.Second
)

// Features lists every switch, in the order the settings screen shows them.
var Features = []Feature{
	{FeatureSignup, "Anyone can sign up", "The sign-up tab on the sign-in page. Off: only admins add people (under Users).", "Accounts", true},
	{FeatureVerifyEmail, "Require a verified email", "New and existing accounts must confirm an email address (by a link sent to it) before they can use the Lounge. Admins are exempt. Needs email (SMTP) set up.", "Accounts", false},
	{FeatureUserBots, "People can create bots", "Off: only admins create bots. People can still talk to existing ones.", "Accounts", true},
	{FeatureUserRooms, "People can create rooms", "Off: only admins create rooms. Direct conversations still work.", "Accounts", true},
	{FeaturePasskeys, "Passkeys", "People can sign in with a passkey (a phone, security key, Windows Hello, Touch ID or a password manager) instead of a password (Your profile → Passkeys). Needs HTTPS and a host name, not an IP address. Off: nobody can add one or sign in with one; passwords keep working.", "Accounts", true},
	{FeatureAPI, "API access for agents", "People can make personal API tokens (Your profile → API access) so agents like Hermes, and other programs, can read and post as them, ask bots, and use bots as OpenAI-style models. Admins can also make agent accounts that people @mention in rooms. Tokens only work over HTTPS. Off: every token stops working until it's back on.", "Accounts", false},
	{FeatureMFA, "Two-step sign-in", "People can add a code from an authenticator app or email to their sign-in (Your profile → Two-step sign-in). Off: nobody new can set it up; anyone who has it keeps it.", "Accounts", true},
	{FeaturePictures, "Pictures", "People's /image, and bots making pictures (needs an image generator).", "Media", true},
	{FeaturePictureMarkers, "Show picture markers (troubleshooting)", "Keep bots' [image: …] lines in their replies, so you can see what they asked to draw and with which settings. Off: the lines are removed and only the pictures show.", "Media", false},
	{FeatureUploads, "Sharing photos", "People attaching their own pictures, documents (PDF, Word, Excel…) and other files (zip and the like: which kinds is in Document types) to messages.", "Media", true},
	{FeatureLinkPreviews, "Link previews", "A card with the title, description and picture of the first link in a message. The server fetches the page (public addresses only) and keeps the picture, so people's browsers never contact the linked site. Not in encrypted chats.", "Media", true},
	{FeatureVideos, "Videos", "People's /video and Animate, and bots making clips (needs a video generator).", "Media", true},
	{FeatureVoice, "Reading aloud", "Listen buttons and reading replies aloud (needs a voice server).", "Speech", true},
	{FeatureDictation, "Dictation", "The microphone in the message box, and voice mode (needs a speech recognition server, or the next switch).", "Speech", true},
	{FeatureBrowserDictation, "Dictation by the browser", "Where there's no speech recognition server, the microphone uses the browser's own speech recognition. Chrome and Edge send what people say to Google, Safari to Apple (people are told before it starts); Firefox has none. Off: dictation only uses servers on your network.", "Speech", false},
	{FeatureStreaming, "Show replies as they're written", "Bots' replies appear word by word while the model writes them, instead of all at once at the end.", "Replies", true},
	{FeatureAutoReplies, "Auto replies", "Bots joining in on their own. Off: settings are kept but nothing replies automatically.", "Replies", true},
	{FeatureStandIns, "Replying for people", "A model writing as a person (\"Reply for me automatically\").", "Replies", true},
	{FeatureWebSearch, "Web search", "Bots looking things up on the web (set up under Admin → Web search; each bot also needs it turned on).", "Replies", true},
	{FeatureFiles, "Files and projects", "Bots writing files (websites, code) people can view, download and preview, and people adding files for them (each bot also needs it turned on).", "Replies", true},
	{FeaturePlugins, "Plugins from repositories", "Admins can install skills, commands, agents (as bot templates) and MCP servers from Git repositories and .zip links, like Claude Code plugins (Skills → Install from a repository). Admins' installs are shared with everyone.", "Replies", true},
	{FeaturePluginsUsers, "People install plugins", "Everyone, not just admins, may install from repositories, privately: what they install is for their own bots, and sharing it still needs an admin. Needs Plugins from repositories.", "Replies", false},
	{FeatureSkillScripts, "Skill scripts", "Bots may run the Python and shell scripts that come with their skills: in a throwaway container with no network (or in the chat's code session). Needs Docker, set up under Admin → Code sessions.", "Replies", false},
	{FeatureCode, "Code sessions", "Lounge Code: conversations can get a Docker container where people and bots with the Code skill run commands and edit files, with a live session page. Set it up under Admin → Code sessions first.", "Replies", false},
	{FeatureConsole, "Code", "Chats straight with a model, outside rooms and direct chats, with a model menu and an optional code workspace. Choose who and which models under Admin → Code first.", "Replies", false},
	{FeaturePublicLinks, "Public artifact links", "People can publish artifacts (pages, documents, apps) to links anyone can open without an account. Off: published links only open for people signed in here, and public ones stop working until it's back on.", "Replies", true},
	{FeatureSuggestions, "Suggested replies", "The sparkle button that drafts a message in your voice.", "Replies", true},
	{FeatureTranslation, "Translation", "People can translate messages into their language (or have them translated as they arrive), and translate their drafts. Choose the model under Admin → Translation. Never encrypted chats.", "Replies", true},
	{FeatureFeeds, "Feeds and watchers", "Room moderators can have a bot post new items from RSS and Atom feeds, and changes on web pages (the server fetches them: public addresses only, unless the next switch is on).", "Replies", true},
	{FeatureFeedsLAN, "Feeds may read your network", "Feeds and watched pages may be on your own network (an intranet page, a local Jira). Off: only public addresses.", "Replies", false},
	{FeatureUserMemory, "Memory", "Each person keeps notes for bots about themselves and their projects (Your profile → Memory). Bots get them only in that person's private chats (direct chats with bots, Code chats), and only bots on your network unless the person allows cloud ones. Bots can suggest notes; nothing is kept until the person approves. Off: memory isn't given to bots or suggested; people can still see, download and delete theirs.", "Replies", true},
	{FeatureSpending, "Spending", "People can import their own bank and card exports, statements and receipts to see monthly spending by category, recurring bills and a forecast. Each person's is locked with their own passphrase (admins can't open it), and only read by models on your network.", "Accounts", true},
	{FeatureDocLab, "Document lab", "People can compare ways of reading a document (the Lounge's own reader and each document reader) and test which one's text answers questions best, then use the best one in a bot's library.", "Media", true},
	{FeatureDocCloud, "Documents may be marked for cloud models", "Each document is for models on your network only, unless the person who added it marks it \"OK for cloud models\". Off: no document goes to a cloud model, marked or not (a bot's own reference library is its owner's choice).", "Media", true},
	{FeatureDocReaderCloud, "Cloud models may read documents", "A vision model on a cloud service, listed under Document readers, may read scanned pages and pictures: those pages are sent to it. Off: only readers on your network read documents.", "Media", false},
	{FeatureSummaries, "Summaries of long conversations", "When a conversation grows past what a bot sees at once, the bot's own model sums up the earlier messages so it keeps the thread. Each bot keeps its own summary of each conversation, which members can read. It's dropped when a message it covers is deleted or edited, and never made for end-to-end encrypted chats. Off: bots just see their most recent messages.", "Replies", true},
	{FeatureCloudFallback, "Local bots may fall back to cloud models", "A bot running on your network may list a cloud model as a backup, used when its own model fails. Then those conversations can be sent to that cloud service. Off: local bots only fall back to other local models.", "Replies", false},
}

func featureByKey(key string) (Feature, bool) {
	for _, f := range Features {
		if f.Key == key {
			return f, true
		}
	}
	return Feature{}, false
}

type settingsCache struct {
	mu       sync.Mutex
	vals     map[string]string
	loaded   time.Time
	defaults map[string]bool
}

func (s *Service) settings() *settingsCache {
	s.settingsOnce.Do(func() { s.settingsC = &settingsCache{defaults: map[string]bool{}} })
	return s.settingsC
}

// SetFeatureDefault changes a switch's default (for example from a command
// line flag); a value saved by an admin still wins.
func (s *Service) SetFeatureDefault(key string, on bool) {
	c := s.settings()
	c.mu.Lock()
	c.defaults[key] = on
	c.mu.Unlock()
}

// settingValues returns the stored settings, cached for settingsTTL.
func (s *Service) settingValues() map[string]string {
	c := s.settings()
	c.mu.Lock()
	defer c.mu.Unlock()
	s.loadSettingsLocked(c)
	return c.vals
}

func (s *Service) loadSettingsLocked(c *settingsCache) {
	if c.vals == nil || time.Since(c.loaded) > settingsTTL {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		vals, err := s.store.Settings(ctx)
		cancel()
		if err == nil {
			c.vals, c.loaded = vals, time.Now()
		} else if c.vals == nil {
			c.vals = map[string]string{} // store down: use defaults, try again soon
		}
	}
}

// forgetSettings makes the next read go to the store.
func (s *Service) forgetSettings() {
	c := s.settings()
	c.mu.Lock()
	c.vals = nil
	c.mu.Unlock()
}

// FeatureOn reports whether a switch is on.
func (s *Service) FeatureOn(key string) bool {
	c := s.settings()
	c.mu.Lock()
	defer c.mu.Unlock()
	s.loadSettingsLocked(c)
	if v, ok := c.vals["feature."+key]; ok {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	if d, ok := c.defaults[key]; ok {
		return d
	}
	f, _ := featureByKey(key)
	return f.Default
}

// FeatureStates lists every switch with its current value.
func (s *Service) FeatureStates() map[string]bool {
	out := map[string]bool{}
	for _, f := range Features {
		out[f.Key] = s.FeatureOn(f.Key)
	}
	return out
}

// SetFeatures saves switches; unknown names are refused.
func (s *Service) SetFeatures(ctx context.Context, vals map[string]bool) (map[string]bool, error) {
	for k := range vals {
		if _, ok := featureByKey(k); !ok {
			return nil, inputErr("there's no setting called %q", k)
		}
	}
	for k, v := range vals {
		if err := s.store.SetSetting(ctx, "feature."+k, strconv.FormatBool(v)); err != nil {
			return nil, err
		}
	}
	c := s.settings()
	c.mu.Lock()
	c.vals = nil // reload now
	c.mu.Unlock()
	return s.FeatureStates(), nil
}

// featureOff is the error for a switched-off feature.
func featureOff(label string) error {
	return inputErr("%s is turned off on this server", label)
}

// CachedSetting reads a setting from the short-lived cache (no database
// round trip on every call). Use it for hot paths; changes show within the
// cache's lifetime.
func (s *Service) CachedSetting(name string) string { return s.settingValues()[name] }

// Session epochs (audit L1): a session cookie names its account's epoch;
// changing it signs that account out everywhere. Kept as a setting, so no
// schema change; read through the short cache.
const sessionEpochPrefix = "session_epoch."

// SessionEpoch is an account's current session epoch ("" until first changed).
func (s *Service) SessionEpoch(userID string) string {
	return s.CachedSetting(sessionEpochPrefix + userID)
}

// SessionEpochFresh reads the epoch from the store, past the cache (another
// server may have just set it).
func (s *Service) SessionEpochFresh(userID string) string {
	s.forgetSettings()
	return s.SessionEpoch(userID)
}

// EnsureSessionEpoch gives an account a random epoch if it has none yet.
// Every sign-in carries it, and it's only in the database: so the key that
// signs sign-ins isn't enough, on its own, to make one.
func (s *Service) EnsureSessionEpoch(ctx context.Context, userID string) (string, error) {
	if e := s.SessionEpochFresh(userID); e != "" {
		return e, nil
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	e := base64.RawURLEncoding.EncodeToString(raw)
	if err := s.rawStore.SetSetting(ctx, sessionEpochPrefix+userID, e); err != nil {
		return "", err
	}
	s.forgetSettings()
	return e, nil
}

// EndSessions signs an account out everywhere, and revokes its API tokens
// (RevokeAPITokensOf): someone who had the session could have made one.
func (s *Service) EndSessions(ctx context.Context, userID string) error {
	raw := make([]byte, 9)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	// The raw store: not a directory change, and nothing secret.
	if err := s.rawStore.SetSetting(ctx, sessionEpochPrefix+userID, base64.RawURLEncoding.EncodeToString(raw)); err != nil {
		return err
	}
	s.forgetSettings()
	_, err := s.RevokeAPITokensOf(ctx, userID)
	return errors.Join(s.forgetDevices(ctx, userID), err)
}
