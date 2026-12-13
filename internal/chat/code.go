package chat

// Lounge Code: a conversation can have a code session, a Docker container
// with a workspace (/workspace) on a volume of its own. People and bots
// with the Code skill run commands and edit files there, and everything
// they do goes into the session's log, which feeds a live session page
// (see web/codepage.go) that can be published like an artifact.
//
// The container is the boundary: commands run as a non-root user with no
// capabilities, limited memory, CPU and processes, and no network unless an
// admin allows it (sandbox package). Nothing from the Lounge's host is
// mounted. A Git token for cloning goes only to the short-lived clone step
// and is never stored.

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/sandbox"
)

const (
	FeatureCode = "code"

	codeConfigKey     = "code.config"
	codeSessionPrefix = "code.session."

	maxCodeEvents   = 5000      // in a session's log
	maxCodeLogBytes = 32 << 20  // on disk
	maxEventOutput  = 64 << 10  // a command's output kept in the log
	maxReport       = 200 << 10 // the session report
	maxCodeWrite    = 1 << 20   // one file written by a bot
	maxDiff         = 400 << 10
)

// CodeImage is one image people can pick for a session.
type CodeImage struct {
	Name   string   `json:"name"`             // what people see, e.g. Python 3.12
	Image  string   `json:"image"`            // e.g. python:3.12-bookworm
	Groups []string `json:"groups,omitempty"` // only these groups (and admins); none: everyone who may start sessions
}

const (
	maxCodeImages    = 30
	maxCodeImageName = 60
)

// CodeConfig is how sessions run. Admins set it (Admin → Code sessions).
type CodeConfig struct {
	Endpoint     string      `json:"endpoint"`          // Docker: unix:///var/run/docker.sock or tcp://host:2376
	TLSDir       string      `json:"tls_dir,omitempty"` // for tcp: ca.pem, cert.pem, key.pem
	Image        string      `json:"image"`             // the default of Images
	Images       []CodeImage `json:"images,omitempty"`  // what people can pick; each needs sh, coreutils and git
	User         string      `json:"user"`              // uid:gid commands run as
	Network      string      `json:"network"`           // none, bridge or a network's name
	CloneNetwork string      `json:"clone_network"`     // network for cloning (default bridge)
	Runtime      string      `json:"runtime,omitempty"` // e.g. runsc (gVisor)
	MemoryMB     int         `json:"memory_mb"`
	CPUs         float64     `json:"cpus"`
	Pids         int         `json:"pids"`
	CommandSec   int         `json:"command_seconds"` // longest one command may run
	IdleMinutes  int         `json:"idle_minutes"`    // stop the container after this long unused
	MaxRunning   int         `json:"max_running"`     // sessions running at once
	Who          string      `json:"who"`             // admins, groups or everyone
	Groups       []string    `json:"groups,omitempty"`
}

var (
	imageRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:@-]{0,254}$`)
	userRe    = regexp.MustCompile(`^[0-9]{1,6}(:[0-9]{1,6})?$`)
	netNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// Normalize fills in defaults and checks the settings.
func (c *CodeConfig) Normalize() error {
	c.Endpoint = strings.TrimSpace(c.Endpoint)
	if c.Endpoint == "" {
		c.Endpoint = "unix:///var/run/docker.sock"
	}
	if !strings.HasPrefix(c.Endpoint, "unix://") && !strings.HasPrefix(c.Endpoint, "tcp://") {
		return inputErr("the Docker address must start with unix:// or tcp://")
	}
	c.TLSDir = strings.TrimSpace(c.TLSDir)
	if err := c.normalizeImages(); err != nil {
		return err
	}
	if c.User == "" {
		c.User = "1000:1000"
	}
	if !userRe.MatchString(c.User) {
		return inputErr("user must be numeric, like 1000:1000")
	}
	if strings.HasPrefix(c.User, "0:") || c.User == "0" {
		return inputErr("commands can't run as root (user 0)")
	}
	if !strings.Contains(c.User, ":") {
		c.User += ":" + c.User
	}
	for _, n := range []*string{&c.Network, &c.CloneNetwork} {
		*n = strings.TrimSpace(*n)
	}
	if c.Network == "" {
		c.Network = "none"
	}
	if c.CloneNetwork == "" {
		c.CloneNetwork = "bridge"
	}
	for _, n := range []string{c.Network, c.CloneNetwork} {
		if !netNameRe.MatchString(n) || n == "host" {
			return inputErr("networks are none, bridge or a network's name (not host)")
		}
	}
	if c.Runtime != "" && !netNameRe.MatchString(c.Runtime) {
		return inputErr("runtime must be a name like runsc")
	}
	clampInt := func(v *int, def, lo, hi int) {
		if *v == 0 {
			*v = def
		}
		*v = max(lo, min(*v, hi))
	}
	clampInt(&c.MemoryMB, 2048, 128, 65536)
	clampInt(&c.Pids, 512, 32, 8192)
	clampInt(&c.CommandSec, 300, 5, 3600)
	clampInt(&c.IdleMinutes, 30, 1, 1440)
	clampInt(&c.MaxRunning, 4, 1, 100)
	if c.CPUs == 0 {
		c.CPUs = 2
	}
	c.CPUs = max(0.25, min(c.CPUs, 64))
	switch c.Who {
	case "", "admins":
		c.Who = "admins"
	case "groups", "everyone":
	default:
		return inputErr("who must be admins, groups or everyone")
	}
	if c.Who != "groups" {
		c.Groups = nil
	}
	return nil
}

// normalizeImages checks the list of images. Settings saved before there
// was a list have only Image: it becomes the one image, for everyone.
func (c *CodeConfig) normalizeImages() error {
	c.Image = strings.TrimSpace(c.Image)
	var list []CodeImage
	for _, im := range c.Images {
		im.Image = strings.TrimSpace(im.Image)
		if im.Image == "" {
			continue
		}
		if !imageRe.MatchString(im.Image) {
			return inputErr("%q doesn't look like an image name (like node:22-bookworm or ghcr.io/org/dev:latest)", truncate(im.Image, 80))
		}
		if slices.ContainsFunc(list, func(x CodeImage) bool { return x.Image == im.Image }) {
			return inputErr("%s is listed twice", im.Image)
		}
		im.Name = strings.Join(strings.Fields(im.Name), " ") // one line
		if im.Name == "" {
			im.Name = im.Image
		}
		if r := []rune(im.Name); len(r) > maxCodeImageName {
			im.Name = string(r[:maxCodeImageName])
		}
		var groups []string
		for _, g := range im.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(groups, g) && len(groups) < 100 {
				groups = append(groups, g)
			}
		}
		im.Groups = groups
		list = append(list, im)
	}
	if len(list) > maxCodeImages {
		return inputErr("at most %d images", maxCodeImages)
	}
	if len(list) == 0 {
		if c.Image == "" {
			c.Image = "node:22-bookworm"
		}
		if !imageRe.MatchString(c.Image) {
			return inputErr("that doesn't look like an image name (like node:22-bookworm or ghcr.io/org/dev:latest)")
		}
		list = []CodeImage{{Name: c.Image, Image: c.Image}}
	}
	if !slices.ContainsFunc(list, func(x CodeImage) bool { return x.Image == c.Image }) {
		c.Image = list[0].Image
	}
	c.Images = list
	return nil
}

// imageNamed finds a listed image.
func (c CodeConfig) imageNamed(image string) (CodeImage, bool) {
	i := slices.IndexFunc(c.Images, func(x CodeImage) bool { return x.Image == image })
	if i < 0 {
		return CodeImage{}, false
	}
	return c.Images[i], true
}

func (c CodeConfig) limits() sandbox.Limits {
	return sandbox.Limits{MemoryMB: c.MemoryMB, CPUs: c.CPUs, Pids: c.Pids}
}

func (c CodeConfig) uidGid() (int, int) {
	u, g, _ := strings.Cut(c.User, ":")
	uid, _ := strconv.Atoi(u)
	gid, err := strconv.Atoi(g)
	if err != nil {
		gid = uid
	}
	return uid, gid
}

// CodeSource is what a session's workspace starts with.
type CodeSource struct {
	Kind      string `json:"kind"`                 // empty, git, project or local (a folder on someone's computer)
	URL       string `json:"url,omitempty"`        // git
	Branch    string `json:"branch,omitempty"`     // git
	MessageID string `json:"message_id,omitempty"` // project: the version copied in
	Project   string `json:"project,omitempty"`
}

// CodeReport is what the bot (or a person) writes for people following
// along: shown at the top of the session page.
type CodeReport struct {
	Title     string    `json:"title"`
	Markdown  string    `json:"markdown"`
	By        string    `json:"by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CodeSession is a conversation's code session.
type CodeSession struct {
	ID             string     `json:"id"`
	ConversationID string     `json:"conversation_id"`
	StartedBy      string     `json:"started_by"`
	Status         string     `json:"status"` // starting, running, stopped, failed
	Error          string     `json:"error,omitempty"`
	ContainerID    string     `json:"container_id,omitempty"`
	Volume         string     `json:"volume"`
	Image          string     `json:"image"`
	Network        string     `json:"network"`
	Source         CodeSource `json:"source"`
	Report         CodeReport `json:"report"`
	Mode           string     `json:"mode,omitempty"`    // permission mode (code_modes.go); "" = auto
	Allowed        []string   `json:"allowed,omitempty"` // programs allowed for the session ("Allow for this session")
	CreatedAt      time.Time  `json:"created_at"`
	LastUsed       time.Time  `json:"last_used"`
}

// CodeEvent is one entry in a session's log.
type CodeEvent struct {
	N          int       `json:"n"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"` // status, command, write, report, note
	By         string    `json:"by,omitempty"`
	ByBot      bool      `json:"by_bot,omitempty"`
	Command    string    `json:"command,omitempty"`
	Exit       *int      `json:"exit,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	Output     string    `json:"output,omitempty"`
	Truncated  bool      `json:"truncated,omitempty"`
	TimedOut   bool      `json:"timed_out,omitempty"`
	Path       string    `json:"path,omitempty"`
	Bytes      int       `json:"bytes,omitempty"`
	Text       string    `json:"text,omitempty"`
	To         string    `json:"to,omitempty"`   // rename: the new path
	CP         string    `json:"cp,omitempty"`   // the checkpoint a change belongs to (code_changes.go)
	Diff       string    `json:"diff,omitempty"` // "+3 −1"
}

// CodeEventType is the hub event for code session changes.
const CodeEventType = "code"

// codeLive is a session's log and latest changes, in memory.
type codeLive struct {
	mu     sync.Mutex
	loaded bool
	events []CodeEvent
	diff   string
}

type codeState struct {
	mu     sync.Mutex
	live   map[string]*codeLive // by session id
	client *sandbox.Client
	key    string // endpoint+tls the client is for
	locks  keyedLocks
	reaper sync.Once

	approvals approvalSet // what bots are waiting to be allowed (code_modes.go)

	changing map[string]bool // sessions whose image is being changed, by id
}

// ---------------------------------------------------------------- config and access

// CodeConfig returns the admins' settings (normalized).
func (s *Service) CodeConfig() CodeConfig {
	var c CodeConfig
	_ = json.Unmarshal([]byte(s.settingValues()[codeConfigKey]), &c)
	_ = c.Normalize() // checked when it was saved; this fills in defaults
	return c
}

// SaveCodeConfig validates and stores the settings.
func (s *Service) SaveCodeConfig(ctx context.Context, c CodeConfig) (CodeConfig, error) {
	if err := c.Normalize(); err != nil {
		return c, err
	}
	b, _ := json.Marshal(c)
	if err := s.store.SetSetting(ctx, codeConfigKey, string(b)); err != nil {
		return c, err
	}
	s.forgetSettings()
	return c, nil
}

// CodeOn: sessions are switched on and have somewhere to keep logs.
func (s *Service) CodeOn() bool { return s.media != nil && s.FeatureOn(FeatureCode) }

// CanStartCode: who may start sessions (admins always).
func (s *Service) CanStartCode(userID string, admin bool) bool {
	if !s.CodeOn() {
		return false
	}
	if admin {
		return true
	}
	c := s.CodeConfig()
	switch c.Who {
	case "everyone":
		return true
	case "groups":
		for _, g := range s.cachedGroups() {
			if slices.Contains(c.Groups, g.ID) && slices.Contains(g.Members, userID) {
				return true
			}
		}
	}
	return false
}

// CodeImagesFor lists the images someone may pick, in the admins' order.
// Admins may pick any; others those open to everyone and those of their groups.
func (s *Service) CodeImagesFor(userID string, admin bool) []CodeImage {
	return s.codeImagesFor(s.CodeConfig(), userID, admin)
}

func (s *Service) codeImagesFor(c CodeConfig, userID string, admin bool) []CodeImage {
	if admin {
		return c.Images
	}
	var mine map[string]bool
	var out []CodeImage
	for _, im := range c.Images {
		if len(im.Groups) == 0 {
			out = append(out, im)
			continue
		}
		if mine == nil {
			mine = map[string]bool{}
			for _, g := range s.cachedGroups() {
				if slices.Contains(g.Members, userID) {
					mine[g.ID] = true
				}
			}
		}
		if slices.ContainsFunc(im.Groups, func(g string) bool { return mine[g] }) {
			out = append(out, im)
		}
	}
	return out
}

// DefaultCodeImage is what someone's sessions start in unless they pick
// another: the admins' default when they may use it, else their first.
func DefaultCodeImage(c CodeConfig, mine []CodeImage) string {
	if slices.ContainsFunc(mine, func(x CodeImage) bool { return x.Image == c.Image }) {
		return c.Image
	}
	if len(mine) > 0 {
		return mine[0].Image
	}
	return ""
}

// pickCodeImage checks that someone may use an image ("" = their default).
func (s *Service) pickCodeImage(c CodeConfig, userID string, admin bool, want string) (string, error) {
	mine := s.codeImagesFor(c, userID, admin)
	if len(mine) == 0 {
		return "", inputErr("no image is offered to you yet; ask an admin")
	}
	want = strings.TrimSpace(want)
	if want == "" {
		return DefaultCodeImage(c, mine), nil
	}
	if !slices.ContainsFunc(mine, func(x CodeImage) bool { return x.Image == want }) {
		return "", inputErr("that image isn't one offered to you")
	}
	return want, nil
}

// docker returns a client for the configured Docker Engine.
func (s *Service) docker() (*sandbox.Client, CodeConfig, error) {
	c := s.CodeConfig()
	key := c.Endpoint + "|" + c.TLSDir
	s.code.mu.Lock()
	defer s.code.mu.Unlock()
	if s.code.client != nil && s.code.key == key {
		return s.code.client, c, nil
	}
	cl, err := sandbox.Dial(c.Endpoint, c.TLSDir)
	if err != nil {
		return nil, c, err
	}
	s.code.client, s.code.key = cl, key
	return cl, c, nil
}

// CheckDocker is what Admin → Code sessions → Check Docker shows.
func (s *Service) CheckDocker(ctx context.Context, c CodeConfig) (map[string]any, error) {
	if err := c.Normalize(); err != nil {
		return nil, err
	}
	cl, err := sandbox.Dial(c.Endpoint, c.TLSDir)
	if err != nil {
		return nil, inputErr("%v", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := cl.Ping(ctx)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	has, _ := cl.HasImage(ctx, c.Image)
	images := make([]map[string]any, 0, len(c.Images))
	for _, im := range c.Images {
		present := has
		if im.Image != c.Image {
			present, _ = cl.HasImage(ctx, im.Image)
		}
		images = append(images, map[string]any{"name": im.Name, "image": im.Image, "present": present})
	}
	out := map[string]any{"ok": true, "version": info.Version, "api_version": info.APIVersion, "os": info.OS, "arch": info.Arch,
		"runtimes": info.Runtimes, "image": c.Image, "image_present": has, "images": images}
	if c.Runtime != "" && !slices.Contains(info.Runtimes, c.Runtime) {
		out["warning"] = fmt.Sprintf("Docker doesn't have the %s runtime; sessions won't start until it's installed or the runtime is cleared.", c.Runtime)
	}
	return out, nil
}

// PullCodeImage downloads one of the listed images ("" = the default).
func (s *Service) PullCodeImage(ctx context.Context, image string) error {
	cl, c, err := s.docker()
	if err != nil {
		return err
	}
	if image = strings.TrimSpace(image); image == "" {
		image = c.Image
	}
	if _, ok := c.imageNamed(image); !ok {
		return inputErr("only listed images can be downloaded here; save the settings first")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	return cl.PullImage(ctx, image)
}

// ---------------------------------------------------------------- sessions

func (s *Service) saveCodeSession(ctx context.Context, cs CodeSession) error {
	b, _ := json.Marshal(cs)
	if err := s.store.SetSetting(ctx, codeSessionPrefix+cs.ConversationID, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// CodeSessionOf returns a conversation's session, if it has one.
func (s *Service) CodeSessionOf(convID string) (CodeSession, bool) {
	raw := s.settingValues()[codeSessionPrefix+convID]
	if raw == "" {
		return CodeSession{}, false
	}
	var cs CodeSession
	return cs, json.Unmarshal([]byte(raw), &cs) == nil && cs.ID != ""
}

// CodeSessions lists every session.
func (s *Service) CodeSessions() []CodeSession {
	var out []CodeSession
	for k, v := range s.settingValues() {
		if strings.HasPrefix(k, codeSessionPrefix) && v != "" {
			var cs CodeSession
			if json.Unmarshal([]byte(v), &cs) == nil && cs.ID != "" {
				out = append(out, cs)
			}
		}
	}
	slices.SortFunc(out, func(a, b CodeSession) int { return b.LastUsed.Compare(a.LastUsed) })
	return out
}

func (s *Service) updateCodeSession(ctx context.Context, convID string, f func(*CodeSession)) (CodeSession, error) {
	unlock := s.code.locks.lock("meta:" + convID)
	defer unlock()
	cs, ok := s.CodeSessionOf(convID)
	if !ok {
		return cs, ErrNotFound
	}
	f(&cs)
	return cs, s.saveCodeSession(ctx, cs)
}

func newCodeID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var gitURLRe = regexp.MustCompile(`^(https://|http://|ssh://|git@)[^\s'"]+$`)
var branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

// StartCodeParams starts a session.
type StartCodeParams struct {
	UserID, UserName string
	Admin            bool // admins may pick any listed image
	ConversationID   string
	Source           CodeSource
	Image            string // one of the images offered to the user; "" = their default
	Token            string // Git access token, for this clone only
}

// StartCode creates a conversation's session. The container is prepared in
// the background; the log and status show how it goes.
func (s *Service) StartCode(ctx context.Context, p StartCodeParams) (CodeSession, error) {
	if !s.CodeOn() {
		return CodeSession{}, inputErr("code sessions are turned off")
	}
	if old, ok := s.CodeSessionOf(p.ConversationID); ok {
		return old, inputErr("this conversation already has a code session; delete it to start another")
	}
	cfg := s.CodeConfig()
	image, err := s.pickCodeImage(cfg, p.UserID, p.Admin, p.Image)
	if err != nil {
		return CodeSession{}, err
	}
	src := p.Source
	switch src.Kind {
	case "", "empty":
		src = CodeSource{Kind: "empty"}
	case "git":
		src.URL = strings.TrimSpace(src.URL)
		if !gitURLRe.MatchString(src.URL) || strings.Contains(src.URL, "--") {
			return CodeSession{}, inputErr("that doesn't look like a Git address (https://…)")
		}
		if u, err := url.Parse(src.URL); err == nil && u.User != nil {
			return CodeSession{}, inputErr("put the access token in its own box, not in the address")
		}
		if src.Branch = strings.TrimSpace(src.Branch); src.Branch != "" && (!branchRe.MatchString(src.Branch) || strings.HasPrefix(src.Branch, "-")) {
			return CodeSession{}, inputErr("that isn't a branch name")
		}
	case "project":
		proj, _, err := s.ProjectAt(ctx, p.ConversationID, src.MessageID)
		if err != nil {
			return CodeSession{}, inputErr("those files aren't there")
		}
		src.Project = proj.Name
	case "local": // a folder on someone's computer, sent in once it's running (code_sync.go)
		src = CodeSource{Kind: "local", Project: strings.TrimSpace(src.Project)}
		if len(src.Project) > 120 {
			src.Project = src.Project[:120]
		}
	case "zip": // a .zip someone picked, sent in once it's running (code_zip.go)
		src = CodeSource{Kind: "zip", Project: strings.TrimSpace(src.Project)}
		if len(src.Project) > 120 {
			src.Project = src.Project[:120]
		}
	default:
		return CodeSession{}, inputErr("start from empty, git, project, local or zip")
	}
	running := 0
	for _, cs := range s.CodeSessions() {
		if cs.Status == "running" || cs.Status == "starting" {
			running++
		}
	}
	if running >= cfg.MaxRunning {
		return CodeSession{}, inputErr("%d code sessions are running, the most this server allows; stop one first", running)
	}
	id := newCodeID()
	now := time.Now().UTC()
	cs := CodeSession{ID: id, ConversationID: p.ConversationID, StartedBy: p.UserID, Status: "starting",
		Volume: "lounge-code-" + id, Image: image, Network: cfg.Network, Source: src, CreatedAt: now, LastUsed: now,
		Mode: CodeEdits} // new sessions accept edits and ask before commands (code_modes.go)
	if err := s.saveCodeSession(ctx, cs); err != nil {
		return cs, err
	}
	s.codeEvent(cs, CodeEvent{Kind: "status", By: p.UserName, Text: "Starting a code session (" + describeSource(src) + ") in " + image})
	s.startReaper()
	go s.provision(cs, cfg, p.Token, p.UserName)
	return cs, nil
}

func describeSource(src CodeSource) string {
	switch src.Kind {
	case "git":
		if src.Branch != "" {
			return src.URL + ", branch " + src.Branch
		}
		return src.URL
	case "project":
		return "the files of " + src.Project
	case "local":
		if src.Project != "" {
			return "the folder " + src.Project + " from someone's computer"
		}
		return "a folder from someone's computer"
	case "zip":
		if src.Project != "" {
			return "the .zip " + src.Project
		}
		return "a .zip"
	}
	return "an empty workspace"
}

func codeLabels(cs CodeSession) map[string]string {
	return map[string]string{sandbox.LabelManaged: "1", sandbox.LabelSession: cs.ID, "lounge.conversation": cs.ConversationID}
}

func (s *Service) provision(cs CodeSession, cfg CodeConfig, token, by string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	fail := func(err error) {
		s.log.Printf("code: session %s failed to start: %v", cs.ID, err)
		if _, uerr := s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) { c.Status, c.Error = "failed", err.Error() }); uerr != nil {
			s.log.Printf("code: session %s: saving its state: %v", cs.ID, uerr)
		}
		s.codeEvent(cs, CodeEvent{Kind: "status", Text: "Couldn't start: " + err.Error()})
	}
	cl, _, err := s.docker()
	if err != nil {
		fail(err)
		return
	}
	if err := s.ensureImage(ctx, cl, cs, cs.Image); err != nil {
		fail(err)
		return
	}
	labels := codeLabels(cs)
	if err := cl.CreateVolume(ctx, cs.Volume, cs.Image, cfg.User, labels); err != nil {
		fail(err)
		return
	}
	if cs.Source.Kind == "git" {
		if err := s.cloneInto(ctx, cl, cfg, cs, token, by); err != nil {
			fail(err)
			return
		}
	}
	id, err := cl.Create(ctx, s.codeSpec(cs, cfg))
	if err != nil {
		fail(err)
		return
	}
	cs.ContainerID = id
	if _, err := s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) { c.ContainerID = id }); err != nil {
		s.log.Printf("code: session %s: saving its state: %v", cs.ID, err)
	}
	if err := cl.Start(ctx, id); err != nil {
		fail(err)
		return
	}
	if cs.Source.Kind == "project" {
		if err := s.copyProjectIn(ctx, cl, cfg, cs); err != nil {
			fail(err)
			return
		}
	}
	if _, err := s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) { c.Status, c.Error, c.LastUsed = "running", "", time.Now().UTC() }); err != nil {
		s.log.Printf("code: session %s: saving its state: %v", cs.ID, err)
	}
	s.codeEvent(cs, CodeEvent{Kind: "status", Text: "Ready. The workspace is " + sandbox.Workspace + "."})
	s.refreshDiff(cs)
}

// ensureImage downloads an image the Docker host doesn't have yet.
func (s *Service) ensureImage(ctx context.Context, cl *sandbox.Client, cs CodeSession, image string) error {
	has, err := cl.HasImage(ctx, image)
	if err != nil || has {
		return err
	}
	s.codeEvent(cs, CodeEvent{Kind: "status", Text: "Downloading " + image + " (first time only)…"})
	if err := cl.PullImage(ctx, image); err != nil {
		return fmt.Errorf("couldn't download %s: %w", image, err)
	}
	return nil
}

// codeSpec: the session's container, in the session's own image (chosen
// when it started, or changed since), whatever the default is now.
func (s *Service) codeSpec(cs CodeSession, cfg CodeConfig) sandbox.Spec {
	image := cs.Image
	if image == "" {
		image = cfg.Image
	}
	return sandbox.Spec{Name: "lounge-code-" + cs.ID, Image: image, User: cfg.User, Volume: cs.Volume, Network: cfg.Network,
		Runtime: cfg.Runtime, Limits: cfg.limits(), Labels: codeLabels(cs),
		Env: []string{"HOME=/tmp", "LOUNGE_SESSION=" + cs.ID, "GIT_TERMINAL_PROMPT=0", "PAGER=cat", "TERM=dumb"}}
}

// cloneInto clones in a short-lived container on the clone network; the
// session's own container may have no network at all. The token is only
// in this container's environment, as an HTTP header for this clone.
func (s *Service) cloneInto(ctx context.Context, cl *sandbox.Client, cfg CodeConfig, cs CodeSession, token, by string) error {
	spec := s.codeSpec(cs, cfg)
	spec.Name += "-clone"
	spec.Network = cfg.CloneNetwork
	if token != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
		spec.Env = append(spec.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	id, err := cl.Create(ctx, spec)
	if err != nil {
		return err
	}
	defer func() {
		if err := cl.Remove(context.WithoutCancel(ctx), id); err != nil {
			s.log.Printf("code: removing container %s: %v", id, err)
		}
	}()
	if err := cl.Start(ctx, id); err != nil {
		return err
	}
	args := []string{"git", "clone", "--no-recurse-submodules"}
	if cs.Source.Branch != "" {
		args = append(args, "--branch", cs.Source.Branch)
	}
	args = append(args, "--", cs.Source.URL, ".")
	res, err := cl.Exec(ctx, id, sandbox.ExecSpec{Cmd: args, Timeout: 15 * time.Minute, Limit: 16 << 10})
	if err != nil {
		return err
	}
	exit := res.ExitCode
	out := redactToken(res.Output, token)
	s.codeEvent(cs, CodeEvent{Kind: "command", By: by, Command: strings.Join(args, " "), Exit: &exit, DurationMS: res.Duration.Milliseconds(), Output: out, TimedOut: res.TimedOut})
	if exit != 0 {
		return fmt.Errorf("git clone failed (exit %d)%s", exit, lastLine(out))
	}
	return nil
}

func redactToken(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "[token]")
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	if s == "" {
		return ""
	}
	return ": " + truncate(s, 200)
}

func (s *Service) copyProjectIn(ctx context.Context, cl *sandbox.Client, cfg CodeConfig, cs CodeSession) error {
	proj, _, err := s.ProjectAt(ctx, cs.ConversationID, cs.Source.MessageID)
	if err != nil {
		return err
	}
	var files []sandbox.File
	for _, f := range proj.Files {
		data, _, err := s.ProjectFileData(proj, cs.ConversationID, f.Path)
		if err != nil {
			return err
		}
		files = append(files, sandbox.File{Path: f.Path, Data: data})
	}
	uid, gid := cfg.uidGid()
	if err := cl.WriteFiles(ctx, cs.ContainerID, sandbox.Workspace, files, uid, gid); err != nil {
		return err
	}
	s.codeEvent(cs, CodeEvent{Kind: "status", Text: fmt.Sprintf("Copied in %d files from %s (version %d).", len(files), proj.Name, proj.Version)})
	return nil
}

// codeUp makes sure the session's container is up (starting it again
// after an idle stop) and returns the client.
func (s *Service) codeUp(ctx context.Context, convID string) (*sandbox.Client, CodeConfig, CodeSession, error) {
	cs, ok := s.CodeSessionOf(convID)
	if !ok {
		return nil, CodeConfig{}, cs, inputErr("this conversation has no code session")
	}
	switch cs.Status {
	case "starting":
		return nil, CodeConfig{}, cs, inputErr("the code session is still starting; try again in a moment")
	case "failed":
		return nil, CodeConfig{}, cs, inputErr("the code session couldn't start (%s); delete it and start again", cs.Error)
	}
	cl, cfg, err := s.docker()
	if err != nil {
		return nil, cfg, cs, err
	}
	exists, up, err := cl.Running(ctx, cs.ContainerID)
	if err != nil {
		return nil, cfg, cs, err
	}
	if !exists {
		if _, err := s.updateCodeSession(ctx, convID, func(c *CodeSession) { c.Status, c.Error = "failed", "its container was removed outside the Lounge" }); err != nil {
			s.log.Printf("code: session %s: saving its state: %v", cs.ID, err)
		}
		return nil, cfg, cs, inputErr("the code session's container is gone; delete the session and start again")
	}
	if !up {
		if err := cl.Start(ctx, cs.ContainerID); err != nil {
			return nil, cfg, cs, err
		}
		cs, _ = s.updateCodeSession(ctx, convID, func(c *CodeSession) { c.Status = "running" })
		s.codeEvent(cs, CodeEvent{Kind: "status", Text: "Resumed."})
	}
	if time.Since(cs.LastUsed) > time.Minute {
		cs, _ = s.updateCodeSession(ctx, convID, func(c *CodeSession) { c.LastUsed = time.Now().UTC() })
	}
	return cl, cfg, cs, nil
}

// CodeRun runs a shell command in the workspace. timeout 0 = the server's
// longest.
func (s *Service) CodeRun(ctx context.Context, convID, by string, byBot bool, command string, timeout time.Duration) (CodeEvent, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return CodeEvent{}, inputErr("no command")
	}
	if len(command) > 16<<10 {
		return CodeEvent{}, inputErr("that command is too long")
	}
	cl, cfg, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return CodeEvent{}, err
	}
	limit := time.Duration(cfg.CommandSec) * time.Second
	if timeout <= 0 || timeout > limit {
		timeout = limit
	}
	unlock := s.code.locks.lock("run:" + cs.ID) // one command at a time per session
	defer unlock()
	s.codeBusy(cs, by, byBot, command, true)
	defer s.codeBusy(cs, by, byBot, command, false)
	res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", command}, Timeout: timeout, Limit: maxEventOutput})
	if err != nil {
		return CodeEvent{}, err
	}
	exit := res.ExitCode
	ev := s.codeEvent(cs, CodeEvent{Kind: "command", By: by, ByBot: byBot, Command: command, Exit: &exit,
		DurationMS: res.Duration.Milliseconds(), Output: res.Output, Truncated: res.Truncated, TimedOut: res.TimedOut})
	go s.refreshDiff(cs)
	return ev, nil
}

// workspacePath resolves p (relative to the workspace, or absolute) and
// requires it to be inside the workspace.
func workspacePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", inputErr("no path")
	}
	if !strings.HasPrefix(p, "/") {
		p = sandbox.Workspace + "/" + p
	}
	p = path.Clean(p)
	if p != sandbox.Workspace && !strings.HasPrefix(p, sandbox.Workspace+"/") {
		return "", inputErr("files can only be written inside %s", sandbox.Workspace)
	}
	return p, nil
}

// CodeReadFile reads a file (anywhere in the container; relative paths are
// in the workspace).
func (s *Service) CodeReadFile(ctx context.Context, convID, p string) ([]byte, string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return nil, "", inputErr("no path")
	}
	if !strings.HasPrefix(p, "/") {
		p = sandbox.Workspace + "/" + p
	}
	p = path.Clean(p)
	cl, _, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return nil, p, err
	}
	data, err := cl.ReadFile(ctx, cs.ContainerID, p)
	if err != nil {
		return nil, p, inputErr("%v", err)
	}
	return data, p, nil
}

// CodeWriteFile writes a whole file inside the workspace (a change of its
// own, kept for undo: code_changes.go).
func (s *Service) CodeWriteFile(ctx context.Context, convID, by string, byBot bool, p string, data []byte) (CodeEvent, error) {
	text := string(data)
	res, err := s.applyCodeChanges(ctx, convID, codeActor{by: by, byBot: byBot, cp: newCheckpointID()}, []codeOp{{Kind: "write", Path: p, Content: &text}})
	if err != nil {
		return CodeEvent{}, err
	}
	rel := strings.TrimPrefix(path.Clean("/workspace/"+strings.TrimPrefix(p, "/workspace/")), "/workspace/")
	if len(res.Files) > 0 {
		rel = res.Files[0]
	}
	return CodeEvent{Kind: "write", By: by, ByBot: byBot, Path: rel, Bytes: len(data), CP: res.Checkpoint}, nil
}

// codeLook runs a read-only search: grep (args, then the folder) or, when
// args is nil, find (the folder, then findArgs). Not logged.
func (s *Service) codeLook(ctx context.Context, convID, dir string, args []string, findArgs ...string) (string, error) {
	if dir == "" {
		dir = "."
	}
	full, err := workspacePath(dir)
	if err != nil {
		return "", err
	}
	cl, _, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return "", err
	}
	cmd := append(append([]string(nil), args...), full)
	if args == nil {
		cmd = append([]string{"find", full}, findArgs...)
	}
	res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: cmd, Timeout: 60 * time.Second, Limit: 256 << 10})
	if err != nil {
		return "", err
	}
	out := strings.ReplaceAll(res.Output, sandbox.Workspace+"/", "")
	if res.Truncated {
		out += "\n… (more; narrow it down)"
	}
	return out, nil
}

// CodeEntry is one file or folder in a listing.
type CodeEntry struct {
	Path string `json:"path"`
	Dir  bool   `json:"dir,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// CodeList lists files under a workspace folder, depth levels down
// (skipping .git and node_modules contents).
func (s *Service) CodeList(ctx context.Context, convID, dir string, depth int) ([]CodeEntry, bool, error) {
	if dir == "" {
		dir = "."
	}
	full, err := workspacePath(dir)
	if err != nil {
		return nil, false, err
	}
	depth = max(1, min(depth, 8))
	cl, _, cs, err := s.codeUp(ctx, convID)
	if err != nil {
		return nil, false, err
	}
	const most = 2000
	script := `find "$1" -mindepth 1 -maxdepth "$2" \( -name .git -o -name node_modules -o -name __pycache__ -o -name .venv \) -prune -o -printf '%y\t%s\t%P\n' 2>/dev/null | head -n ` + strconv.Itoa(most+1)
	res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", script, "sh", full, strconv.Itoa(depth)}, Timeout: 30 * time.Second, Limit: 1 << 20})
	if err != nil {
		return nil, false, err
	}
	if res.ExitCode != 0 && res.Output == "" {
		return nil, false, inputErr("%s isn't a folder in the workspace", dir)
	}
	var out []CodeEntry
	sc := bufio.NewScanner(strings.NewReader(res.Output))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), "\t", 3)
		if len(parts) != 3 || parts[2] == "" {
			continue
		}
		size, _ := strconv.ParseInt(parts[1], 10, 64)
		rel := parts[2]
		if full != sandbox.Workspace {
			rel = strings.TrimPrefix(full, sandbox.Workspace+"/") + "/" + rel
		}
		e := CodeEntry{Path: rel, Dir: parts[0] == "d"}
		if !e.Dir {
			e.Size = size
		}
		out = append(out, e)
	}
	more := len(out) > most
	if more {
		out = out[:most]
	}
	slices.SortFunc(out, func(a, b CodeEntry) int { return strings.Compare(a.Path, b.Path) })
	return out, more, nil
}

// SetCodeReport replaces the session report.
func (s *Service) SetCodeReport(ctx context.Context, convID, by, title, markdown string) (CodeSession, error) {
	title = strings.TrimSpace(title)
	if len(title) > 160 {
		title = title[:160]
	}
	if len(markdown) > maxReport {
		return CodeSession{}, inputErr("the report is too long (the limit is 200 KB)")
	}
	cs, err := s.updateCodeSession(ctx, convID, func(c *CodeSession) {
		c.Report = CodeReport{Title: title, Markdown: markdown, By: by, UpdatedAt: time.Now().UTC()}
	})
	if err != nil {
		return cs, err
	}
	s.codeEvent(cs, CodeEvent{Kind: "report", By: by, Text: orStr(title, "Report updated")})
	return cs, nil
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// StopCode stops the container (keeping the workspace).
func (s *Service) StopCode(ctx context.Context, convID, by string) error {
	cs, ok := s.CodeSessionOf(convID)
	if !ok {
		return ErrNotFound
	}
	if cs.ContainerID != "" {
		cl, _, err := s.docker()
		if err != nil {
			return err
		}
		if err := cl.Stop(ctx, cs.ContainerID); err != nil && !sandbox.NotFound(err) {
			return err
		}
	}
	if cs.Status == "running" {
		cs, _ = s.updateCodeSession(ctx, convID, func(c *CodeSession) { c.Status = "stopped" })
		s.codeEvent(cs, CodeEvent{Kind: "status", By: by, Text: "Stopped. The workspace is kept; it starts again when used."})
	}
	return nil
}

// ChangeCodeImage moves a session to another image: its container is made
// again on that image, on the same /workspace volume. Files in the
// workspace, the log and the changes stay; anything installed elsewhere
// in the old container is gone. It goes on in the background; the log and
// status show how it goes. Whoever may manage the session checks first.
func (s *Service) ChangeCodeImage(ctx context.Context, convID, userID, userName string, admin bool, image string) (CodeSession, error) {
	cs, ok := s.CodeSessionOf(convID)
	if !ok {
		return cs, ErrNotFound
	}
	if cs.Status != "running" && cs.Status != "stopped" {
		return cs, inputErr("the image can be changed once the session is running or paused")
	}
	if strings.TrimSpace(image) == "" {
		return cs, inputErr("pick an image")
	}
	cfg := s.CodeConfig()
	image, err := s.pickCodeImage(cfg, userID, admin, image)
	if err != nil {
		return cs, err
	}
	if image == cs.Image {
		return cs, inputErr("the session already runs in %s", image)
	}
	s.code.mu.Lock()
	if s.code.changing[cs.ID] {
		s.code.mu.Unlock()
		return cs, inputErr("the image is already being changed; wait for that to finish")
	}
	if s.code.changing == nil {
		s.code.changing = map[string]bool{}
	}
	s.code.changing[cs.ID] = true
	s.code.mu.Unlock()
	s.codeEvent(cs, CodeEvent{Kind: "status", By: userName, Text: "Changing the image from " + cs.Image + " to " + image + "…"})
	s.log.Printf("code: session %s: %s is changing the image from %s to %s", cs.ID, userID, cs.Image, image)
	go s.rebuildCode(cs, image)
	return cs, nil
}

func (s *Service) rebuildCode(cs CodeSession, image string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	defer func() {
		s.code.mu.Lock()
		delete(s.code.changing, cs.ID)
		s.code.mu.Unlock()
	}()
	stillThere := func() bool { // not deleted (or started again) meanwhile
		now, ok := s.CodeSessionOf(cs.ConversationID)
		return ok && now.ID == cs.ID
	}
	note := func(text string) { s.codeEvent(cs, CodeEvent{Kind: "status", Text: text}) }
	cl, cfg, err := s.docker()
	if err != nil {
		note("Couldn't change the image: " + err.Error())
		return
	}
	// Download first: the session keeps working meanwhile.
	if err := s.ensureImage(ctx, cl, cs, image); err != nil {
		note("Couldn't change the image: " + err.Error() + ". The session still runs in " + cs.Image + ".")
		return
	}
	unlock := s.code.locks.lock("run:" + cs.ID) // after the command running now, if any
	defer unlock()
	if !stillThere() {
		return
	}
	cs, err = s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) { c.Status = "starting" })
	if err != nil {
		return
	}
	old := cs.Image
	if err := cl.Remove(ctx, cs.ContainerID); err != nil {
		s.log.Printf("code: session %s: removing its container: %v", cs.ID, err)
		if _, uerr := s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) { c.Status = "stopped" }); uerr != nil {
			s.log.Printf("code: session %s: saving its state: %v", cs.ID, uerr)
		}
		note("Couldn't change the image: " + err.Error() + ". The session still runs in " + old + "; resume it to go on.")
		return
	}
	// up makes and starts the container on an image.
	up := func(img string) (string, error) {
		next := cs
		next.Image = img
		id, err := cl.Create(ctx, s.codeSpec(next, cfg))
		if err != nil {
			return "", err
		}
		if !stillThere() { // deleted while it was being made: so is its workspace
			_ = cl.Remove(context.WithoutCancel(ctx), id)
			_ = cl.RemoveVolume(context.WithoutCancel(ctx), cs.Volume)
			return "", errors.New("the session was deleted")
		}
		if err := cl.Start(ctx, id); err != nil {
			_ = cl.Remove(context.WithoutCancel(ctx), id)
			return "", err
		}
		return id, nil
	}
	id, err := up(image)
	if err != nil {
		if !stillThere() {
			return
		}
		s.log.Printf("code: session %s: starting it in %s: %v", cs.ID, image, err)
		// Back to the image it had, on the same workspace.
		back, berr := up(old)
		if berr != nil {
			s.log.Printf("code: session %s: going back to %s: %v", cs.ID, old, berr)
			if _, uerr := s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) {
				c.Status, c.ContainerID, c.Error = "failed", "", "couldn't start it in "+image+" or "+old+" again: "+berr.Error()
			}); uerr != nil {
				s.log.Printf("code: session %s: saving its state: %v", cs.ID, uerr)
			}
			note("Couldn't start it in " + image + " (" + err.Error() + "), nor in " + old + " again. The workspace is kept: download it, then delete the session.")
			return
		}
		if _, uerr := s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) {
			c.Status, c.ContainerID, c.Error, c.LastUsed = "running", back, "", time.Now().UTC()
		}); uerr != nil {
			s.log.Printf("code: session %s: saving its state: %v", cs.ID, uerr)
		}
		note("Couldn't start it in " + image + " (" + err.Error() + "). It runs in " + old + " again, with the same workspace.")
		return
	}
	cs, err = s.updateCodeSession(ctx, cs.ConversationID, func(c *CodeSession) {
		c.Status, c.ContainerID, c.Image, c.Error, c.LastUsed = "running", id, image, "", time.Now().UTC()
	})
	if err != nil {
		s.log.Printf("code: session %s: saving its state: %v", cs.ID, err)
		return
	}
	s.log.Printf("code: session %s now runs in %s (was %s)", cs.ID, image, old)
	note("Now running in " + image + ". The files in " + sandbox.Workspace + " are as they were; anything installed outside it in " + old + " is gone.")
	s.refreshDiff(cs)
}

// ResumeCode starts a stopped session again.
func (s *Service) ResumeCode(ctx context.Context, convID string) error {
	_, _, _, err := s.codeUp(ctx, convID)
	return err
}

// DeleteCode removes the container, the workspace and the log for good.
func (s *Service) DeleteCode(ctx context.Context, convID string) error {
	cs, ok := s.CodeSessionOf(convID)
	if !ok {
		return ErrNotFound
	}
	if cl, _, err := s.docker(); err == nil {
		if cs.ContainerID != "" {
			if err := cl.Remove(ctx, cs.ContainerID); err != nil {
				return err
			}
		}
		// Left over only if starting the session failed half way.
		_ = cl.Remove(ctx, "lounge-code-"+cs.ID+"-clone")
		_ = cl.Remove(ctx, cs.Volume+"-init")
		if err := cl.RemoveVolume(ctx, cs.Volume); err != nil {
			return err
		}
	}
	if err := s.store.SetSetting(ctx, codeSessionPrefix+convID, ""); err != nil {
		return err
	}
	s.forgetSettings()
	s.deleteChanges(cs.ID) // undo snapshots (code_changes.go)
	if p := s.codeLogPath(cs.ID); p != "" {
		os.Remove(p)
	}
	s.code.mu.Lock()
	delete(s.code.live, cs.ID)
	s.code.mu.Unlock()
	s.hub.Publish(Event{Type: CodeEventType, ConversationID: convID, Activity: "deleted"})
	s.log.Printf("code: session %s (conversation %s) deleted", cs.ID, convID)
	return nil
}

// CodeArchive streams the workspace as a tar file.
func (s *Service) CodeArchive(ctx context.Context, convID string) (io.ReadCloser, error) {
	cs, ok := s.CodeSessionOf(convID)
	if !ok || cs.ContainerID == "" {
		return nil, ErrNotFound
	}
	cl, _, err := s.docker()
	if err != nil {
		return nil, err
	}
	return cl.Archive(ctx, cs.ContainerID, sandbox.Workspace)
}

// ---------------------------------------------------------------- the log

func (s *Service) codeLogPath(id string) string {
	if s.media == nil || !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(id) {
		return ""
	}
	return filepath.Join(s.media.Dir(), "code", id+".jsonl")
}

func (s *Service) liveOf(id string) *codeLive {
	s.code.mu.Lock()
	defer s.code.mu.Unlock()
	if s.code.live == nil {
		s.code.live = map[string]*codeLive{}
	}
	l := s.code.live[id]
	if l == nil {
		l = &codeLive{}
		s.code.live[id] = l
	}
	return l
}

// load reads the log from disk the first time (l.mu held).
func (s *Service) load(l *codeLive, id string) {
	if l.loaded {
		return
	}
	l.loaded = true
	f, err := os.Open(s.codeLogPath(id))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 256<<10), 4<<20)
	for sc.Scan() {
		var ev CodeEvent
		if json.Unmarshal(sc.Bytes(), &ev) == nil {
			l.events = append(l.events, ev)
		}
	}
	if len(l.events) > maxCodeEvents {
		l.events = l.events[len(l.events)-maxCodeEvents:]
	}
}

// codeEvent adds to a session's log, saves it and tells the conversation.
func (s *Service) codeEvent(cs CodeSession, ev CodeEvent) CodeEvent {
	l := s.liveOf(cs.ID)
	l.mu.Lock()
	s.load(l, cs.ID)
	ev.N = 1
	if n := len(l.events); n > 0 {
		ev.N = l.events[n-1].N + 1
	}
	ev.At = time.Now().UTC()
	l.events = append(l.events, ev)
	if len(l.events) > maxCodeEvents {
		l.events = l.events[len(l.events)-maxCodeEvents:]
	}
	if p := s.codeLogPath(cs.ID); p != "" { // best effort: the events stay in memory either way
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if st, err := os.Stat(p); err != nil || st.Size() < maxCodeLogBytes {
			if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				b, _ := json.Marshal(ev)
				_, _ = f.Write(append(b, '\n'))
				f.Close()
			}
		}
	}
	l.mu.Unlock()
	s.hub.Publish(Event{Type: CodeEventType, ConversationID: cs.ConversationID, Activity: ev.Kind})
	return ev
}

// codeBusy tells the conversation a command is running (or finished).
func (s *Service) codeBusy(cs CodeSession, by string, byBot bool, command string, on bool) {
	s.hub.Publish(Event{Type: CodeEventType, ConversationID: cs.ConversationID, Activity: "running", Active: on, Name: by,
		Bot: map[bool]string{true: by}[byBot]})
}

// CodeEvents returns the log after event n (the last `most` of them).
func (s *Service) CodeEvents(cs CodeSession, after, most int) ([]CodeEvent, int) {
	l := s.liveOf(cs.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	s.load(l, cs.ID)
	last := 0
	if n := len(l.events); n > 0 {
		last = l.events[n-1].N
	}
	var out []CodeEvent
	for _, ev := range l.events {
		if ev.N > after {
			out = append(out, ev)
		}
	}
	if most > 0 && len(out) > most {
		out = out[len(out)-most:]
	}
	return out, last
}

// CodeDiff is the workspace's changes, as of the last command or write
// (for Git repositories: status, then the diff).
func (s *Service) CodeDiff(cs CodeSession) string {
	l := s.liveOf(cs.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.diff
}

const diffScript = `cd /workspace 2>/dev/null && git rev-parse --is-inside-work-tree >/dev/null 2>&1 || exit 0
echo "## status"; git status --short --branch 2>&1 | head -n 300
echo "## diff"; git -c core.quotepath=off diff --stat 2>&1 | tail -n 60
echo; git -c core.quotepath=off diff --no-color 2>&1`

// refreshDiff recomputes the workspace's changes (Git repositories only).
func (s *Service) refreshDiff(cs CodeSession) {
	cs, ok := s.CodeSessionOf(cs.ConversationID)
	if !ok || cs.ContainerID == "" || cs.Status != "running" {
		return
	}
	cl, _, err := s.docker()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", diffScript}, Timeout: 25 * time.Second, Limit: maxDiff})
	if err != nil {
		return
	}
	l := s.liveOf(cs.ID)
	l.mu.Lock()
	changed := l.diff != res.Output
	l.diff = res.Output
	l.mu.Unlock()
	if changed {
		s.hub.Publish(Event{Type: CodeEventType, ConversationID: cs.ConversationID, Activity: "diff"})
	}
}

// ---------------------------------------------------------------- housekeeping

// startReaper stops idle sessions and notices containers removed outside
// the Lounge, once a minute.
func (s *Service) startReaper() {
	s.code.reaper.Do(func() {
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for range t.C {
				s.reapCode()
			}
		}()
	})
}

// StartCodeHousekeeping is called at startup when sessions exist.
func (s *Service) StartCodeHousekeeping() {
	if len(s.CodeSessions()) > 0 {
		s.startReaper()
	}
}

func (s *Service) reapCode() {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	cfg := s.CodeConfig()
	for _, cs := range s.CodeSessions() {
		if _, err := s.store.GetConversation(ctx, cs.ConversationID); errors.Is(err, ErrNotFound) {
			if err := s.DeleteCode(ctx, cs.ConversationID); err != nil { // its conversation was deleted
				s.log.Printf("code: deleting session %s: %v", cs.ID, err)
			}
			continue
		}
		if cs.Status == "running" && time.Since(cs.LastUsed) > time.Duration(cfg.IdleMinutes)*time.Minute {
			if err := s.StopCode(ctx, cs.ConversationID, ""); err != nil {
				s.log.Printf("code: stopping idle session %s: %v", cs.ID, err)
			} else {
				s.log.Printf("code: stopped idle session %s", cs.ID)
			}
		}
	}
}
