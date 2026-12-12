package chat

// Network shares: SMB and NFS folders the Lounge connects to itself (no
// mount, no restart), added by admins in Admin → Network shares.
//
// They're not Connected Apps: those are each person's own accounts (signed
// in with OAuth), while a share is the organization's storage, set up once by
// an admin with one service account.
//
// Each share is read-only and for admins only until an admin says otherwise:
//   - People: everyone signed in, or the people listed (admins always);
//   - Bots: the bots listed get share_list and share_read (and share_write
//     when the share is writable). Bots on cloud models (or with a cloud
//     backup model) only when "Cloud bots" is on, since what they read goes
//     to that service;
//   - Writable: off by default; then nothing is written, by anyone.
//
// Shares are reached on each use (connected, used, closed). Every read,
// write and import is kept in the share's log (Admin → Network shares → Log).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"mcpserver/internal/docs"
	"mcpserver/internal/ids"
	"mcpserver/internal/llm"
	"mcpserver/internal/netguard"
	"mcpserver/internal/netshare"
	"mcpserver/internal/tools"
)

const (
	netSharesKey    = "netshares.config"
	recShareLog     = "sharelog" // share/time-id → ShareLogEntry
	maxNetShares    = 20
	maxShareLog     = 500
	defaultShareMB  = 20
	maxShareMB      = 100
	maxShareWriteMB = 5
	shareTextLimit  = 60000 // characters of a file a bot gets
	shareOpLimit    = 90 * time.Second

	ShareListTool  = "share_list"
	ShareReadTool  = "share_read"
	ShareWriteTool = "share_write"
)

// openShare connects to a share (a fake in tests).
var openShare = netshare.Open

// NetShare is a share, as admins set it up.
type NetShare struct {
	Name        string   `json:"name"`
	Label       string   `json:"label,omitempty"`
	Kind        string   `json:"kind"` // smb, nfs
	Host        string   `json:"host"`
	Port        int      `json:"port,omitempty"`     // smb
	Share       string   `json:"share"`              // smb: share name; nfs: export path
	Root        string   `json:"root,omitempty"`     // a folder inside it
	User        string   `json:"user,omitempty"`     // smb
	Domain      string   `json:"domain,omitempty"`   // smb
	Password    string   `json:"password,omitempty"` // smb; sealed when stored, never sent to the page
	HasPassword bool     `json:"has_password,omitempty"`
	UID         uint32   `json:"uid,omitempty"`        // nfs
	GID         uint32   `json:"gid,omitempty"`        // nfs
	Endpoint    string   `json:"endpoint,omitempty"`   // s3, webdav: https://…
	Region      string   `json:"region,omitempty"`     // s3
	PathStyle   bool     `json:"path_style,omitempty"` // s3: endpoint/bucket/key
	UseKey      bool     `json:"use_key,omitempty"`    // sftp: sign in with the Lounge's key
	HostKey     string   `json:"host_key,omitempty"`   // sftp: the server's key, trusted by an admin
	Writable    bool     `json:"writable,omitempty"`
	Everyone    bool     `json:"everyone,omitempty"` // everyone signed in may use it (else admins and People)
	People      []string `json:"people,omitempty"`
	Bots        []string `json:"bots,omitempty"`
	CloudBots   bool     `json:"cloud_bots,omitempty"`
	MaxMB       int      `json:"max_mb,omitempty"` // largest file read or imported
	Off         bool     `json:"off,omitempty"`
}

// ShareInfo is a share as people see it (no address or account).
type ShareInfo struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Writable bool   `json:"writable"`
	MaxMB    int    `json:"max_mb"`
}

// ShareLogEntry is one use of a share.
type ShareLogEntry struct {
	At     time.Time `json:"at"`
	Share  string    `json:"share"`
	Who    string    `json:"who"` // a person's id, or bot:<name>
	Action string    `json:"action"`
	Path   string    `json:"path,omitempty"`
	Bytes  int       `json:"bytes,omitempty"`
	Error  string    `json:"error,omitempty"`
}

var (
	shareNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,29}$`)
	shareHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,252})$|^\[?[0-9A-Fa-f:.]+\]?$`)
	smbShareRe  = regexp.MustCompile(`^[^\\/:*?"<>|\x00-\x1f]{1,80}$`)
	s3BucketRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionRe    = regexp.MustCompile(`^[a-z0-9-]{2,30}$`)
)

func (sh NetShare) maxBytes() int64 {
	mb := sh.MaxMB
	if mb <= 0 {
		mb = defaultShareMB
	}
	return int64(mb) << 20
}

func (sh NetShare) label() string {
	if sh.Label != "" {
		return sh.Label
	}
	return sh.Name
}

func (s *Service) shareConfig(sh NetShare) netshare.Config {
	c := netshare.Config{Kind: sh.Kind, Host: sh.Host, Port: sh.Port, Share: sh.Share, Root: sh.Root,
		User: sh.User, Password: sh.Password, Domain: sh.Domain, UID: sh.UID, GID: sh.GID,
		Endpoint: sh.Endpoint, Region: sh.Region, PathStyle: sh.PathStyle, HostKey: sh.HostKey}
	if sh.Kind == netshare.SFTP && sh.UseKey {
		c.PrivateKey, _, _ = s.sftpKey(context.Background(), false)
	}
	return c
}

// samePlace: two settings of a share reach the same server as the same
// account (so a saved password may be kept).
func (sh NetShare) samePlace(o NetShare) bool {
	return sh.Kind == o.Kind && sh.Host == o.Host && sh.Endpoint == o.Endpoint && sh.User == o.User
}

const sftpKeyKey = "netshares.sftpkey"

// sftpKey: the Lounge's own SSH key for SFTP shares (made the first time
// it's asked for with make): the private half (sealed when stored) and the
// public half, for authorized_keys.
func (s *Service) sftpKey(ctx context.Context, make bool) (private, public string, err error) {
	var k struct{ Private, Public string }
	if jsonUnmarshal(s.settingValues()[sftpKeyKey], &k) == nil && k.Private != "" {
		if priv := s.sealer.openOrEmpty(k.Private); priv != "" {
			return priv, k.Public, nil
		}
	}
	if !make {
		return "", "", nil
	}
	priv, pub, err := netshare.NewKey()
	if err != nil {
		return "", "", err
	}
	k.Private, k.Public = s.sealer.seal(priv), pub
	if err := s.store.SetSetting(ctx, sftpKeyKey, jsonString(k)); err != nil {
		return "", "", err
	}
	s.forgetSettings()
	return priv, pub, nil
}

// SFTPPublicKey is the Lounge's public key for SFTP servers' authorized_keys
// (made the first time).
func (s *Service) SFTPPublicKey(ctx context.Context) (string, error) {
	_, pub, err := s.sftpKey(ctx, true)
	return pub, err
}

// netShares: the stored list, passwords opened.
func (s *Service) netShares() []NetShare {
	var list []NetShare
	_ = json.Unmarshal([]byte(s.settingValues()[netSharesKey]), &list)
	for i := range list {
		list[i].Password = s.sealer.openOrEmpty(list[i].Password)
	}
	return list
}

func (s *Service) netShare(name string) (NetShare, bool) {
	for _, sh := range s.netShares() {
		if sh.Name == name {
			return sh, true
		}
	}
	return NetShare{}, false
}

// NetShares is the list for the admin page: no passwords.
func (s *Service) NetShares() []NetShare {
	list := s.netShares()
	for i := range list {
		list[i].HasPassword = list[i].Password != ""
		list[i].Password = ""
	}
	if list == nil {
		list = []NetShare{}
	}
	return list
}

// checkShare cleans and checks one share (its password still open).
func (s *Service) checkShare(sh *NetShare) error {
	sh.Name = strings.ToLower(strings.TrimSpace(sh.Name))
	if !shareNameRe.MatchString(sh.Name) {
		return inputErr("a share's name: lowercase letters, numbers and dashes, up to 30")
	}
	sh.Label = strings.TrimSpace(sh.Label)
	if utf8.RuneCountInString(sh.Label) > 60 {
		return inputErr("%s: the label is up to 60 characters", sh.Name)
	}
	sh.Host = strings.TrimSpace(sh.Host)
	sh.Endpoint = strings.TrimSpace(sh.Endpoint)
	if sh.Kind == netshare.S3 || sh.Kind == netshare.WebDAV {
		u, err := netshare.CheckEndpoint(sh.Endpoint)
		if err != nil {
			return inputErr("%s: %v", sh.Name, err)
		}
		sh.Endpoint, sh.Host = u.String(), ""
	} else {
		sh.Endpoint = ""
		if !shareHostRe.MatchString(sh.Host) {
			return inputErr("%s: the server is a host name or an address", sh.Name)
		}
		if err := netguard.CheckHost(sh.Host); err != nil {
			return inputErr("%s: %v", sh.Name, err)
		}
	}
	root, err := netshare.Clean(sh.Root)
	if err != nil {
		return inputErr("%s: the folder: %v", sh.Name, err)
	}
	sh.Root = root
	if sh.Port < 0 || sh.Port > 65535 {
		return inputErr("%s: the port is 1-65535", sh.Name)
	}
	if sh.MaxMB < 0 || sh.MaxMB > maxShareMB {
		return inputErr("%s: files of up to %d MB", sh.Name, maxShareMB)
	}
	sh.HasPassword = false
	switch sh.Kind {
	case netshare.SMB:
		sh.Share = strings.Trim(strings.TrimSpace(sh.Share), `\/`)
		if !smbShareRe.MatchString(sh.Share) {
			return inputErr("%s: the share's name, like files or public", sh.Name)
		}
		sh.User, sh.Domain = strings.TrimSpace(sh.User), strings.TrimSpace(sh.Domain)
		if len(sh.User) > 100 || len(sh.Domain) > 100 || len(sh.Password) > 256 {
			return inputErr("%s: the account is too long", sh.Name)
		}
		sh.UID, sh.GID = 0, 0
	case netshare.NFS:
		sh.Share = strings.TrimSpace(sh.Share)
		if !strings.HasPrefix(sh.Share, "/") || len(sh.Share) > 300 || strings.Contains(sh.Share, "..") {
			return inputErr("%s: the export's path, like /srv/files", sh.Name)
		}
		if sh.UID == 0 || sh.GID == 0 {
			return inputErr("%s: the user and group ids files are read as (not 0, root)", sh.Name)
		}
		sh.User, sh.Domain, sh.Password = "", "", ""
	case netshare.S3:
		sh.Share = strings.TrimSpace(sh.Share)
		if !s3BucketRe.MatchString(sh.Share) {
			return inputErr("%s: the bucket's name: lowercase letters, numbers, dots and dashes", sh.Name)
		}
		sh.Region = strings.TrimSpace(sh.Region)
		if sh.Region != "" && !regionRe.MatchString(sh.Region) {
			return inputErr("%s: a region looks like us-east-1 (or auto)", sh.Name)
		}
		sh.User = strings.TrimSpace(sh.User)
		if sh.User == "" || len(sh.User) > 128 || len(sh.Password) > 256 {
			return inputErr("%s: the access key and secret are needed", sh.Name)
		}
		sh.Port, sh.Domain, sh.UID, sh.GID = 0, "", 0, 0
	case netshare.WebDAV:
		sh.Share = ""
		sh.User = strings.TrimSpace(sh.User)
		if len(sh.User) > 100 || len(sh.Password) > 256 {
			return inputErr("%s: the account is too long", sh.Name)
		}
		sh.Port, sh.Domain, sh.UID, sh.GID, sh.PathStyle, sh.Region = 0, "", 0, 0, false, ""
	case netshare.SFTP:
		sh.Share = strings.TrimSpace(sh.Share)
		if len(sh.Share) > 300 || strings.ContainsAny(sh.Share, "\x00\n") {
			return inputErr("%s: the folder on the server, like /srv/files (empty: the account's home)", sh.Name)
		}
		sh.User = strings.TrimSpace(sh.User)
		if sh.User == "" || len(sh.User) > 100 || len(sh.Password) > 256 {
			return inputErr("%s: the user is needed", sh.Name)
		}
		sh.HostKey = strings.TrimSpace(sh.HostKey)
		if len(sh.HostKey) > 2000 {
			return inputErr("%s: the server's key is too long", sh.Name)
		}
		if sh.UseKey {
			sh.Password = ""
		}
		sh.Domain, sh.UID, sh.GID, sh.PathStyle, sh.Region = "", 0, 0, false, ""
	default:
		return inputErr("%s: a share is smb, nfs, s3, webdav or sftp", sh.Name)
	}
	var people []string
	for _, p := range sh.People {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(people, p) {
			people = append(people, p)
		}
	}
	sh.People = people
	var bots []string
	for _, b := range sh.Bots {
		if b = strings.TrimSpace(b); b != "" && !slices.Contains(bots, b) {
			bots = append(bots, b)
		}
	}
	sh.Bots = bots
	if len(sh.People) > 500 || len(sh.Bots) > 200 {
		return inputErr("%s: too many people or bots", sh.Name)
	}
	return nil
}

// SaveNetShares stores the list. A share that keeps its name keeps its
// password when none is given.
func (s *Service) SaveNetShares(ctx context.Context, list []NetShare) error {
	if len(list) > maxNetShares {
		return inputErr("up to %d network shares", maxNetShares)
	}
	old := map[string]NetShare{}
	for _, sh := range s.netShares() {
		old[sh.Name] = sh
	}
	seen := map[string]bool{}
	out := make([]NetShare, 0, len(list))
	for _, sh := range list {
		if err := s.checkShare(&sh); err != nil {
			return err
		}
		if seen[sh.Name] {
			return inputErr("two shares are called %q", sh.Name)
		}
		seen[sh.Name] = true
		if sh.Password == "" && sh.Kind != netshare.NFS && !sh.UseKey {
			if o, ok := old[sh.Name]; ok && o.samePlace(sh) {
				sh.Password = o.Password // a new server or account needs it typed again
			}
		}
		if sh.Kind == netshare.SFTP && sh.HostKey == "" {
			return inputErr("%s: press Test first, to see the server's key and trust it", sh.Name)
		}
		if sh.Password != "" {
			sh.Password = s.sealer.seal(sh.Password)
		}
		out = append(out, sh)
	}
	b, _ := json.Marshal(out)
	if err := s.store.SetSetting(ctx, netSharesKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	for name := range old {
		if !seen[name] {
			_ = s.recDelPrefix(ctx, recShareLog, name+"/")
		}
	}
	return nil
}

// ProbeNetShare connects to a share before it's saved (a blank password is
// the saved one) and says how many things are in its folder.
func (s *Service) ProbeNetShare(ctx context.Context, sh NetShare) (string, error) {
	if err := s.checkShare(&sh); err != nil {
		return "", err
	}
	if sh.Password == "" {
		if o, ok := s.netShare(sh.Name); ok && o.samePlace(sh) {
			sh.Password = o.Password
		}
	}
	fs, err := openShare(ctx, s.shareConfig(sh))
	if err != nil {
		return "", err
	}
	defer fs.Close()
	list, err := fs.List(ctx, "")
	if err != nil {
		return "", fmt.Errorf("connected, but couldn't list the folder: %w", err)
	}
	return fmt.Sprintf("connected; %d things in the folder", len(list)), nil
}

// ---------------------------------------------------------------- access

// mayUseShare: this person may browse and import from the share.
func mayUseShare(u *User, sh NetShare) bool {
	if sh.Off || u == nil {
		return false
	}
	return u.IsAdmin || sh.Everyone || slices.Contains(sh.People, u.ID)
}

// botMayUseShare: this bot gets the share's tools.
func (s *Service) botMayUseShare(b Bot, sh NetShare) bool {
	if sh.Off || !slices.Contains(sh.Bots, b.Name) {
		return false
	}
	if sh.CloudBots {
		return true
	}
	if s.cloudBackend(b.Backend) {
		return false
	}
	for _, f := range b.Fallbacks {
		if s.cloudBackend(f.Backend) {
			return false
		}
	}
	return true
}

// SharesFor lists the shares someone may use.
func (s *Service) SharesFor(u *User) []ShareInfo {
	out := []ShareInfo{}
	for _, sh := range s.netShares() {
		if mayUseShare(u, sh) {
			out = append(out, sh.info())
		}
	}
	return out
}

func (sh NetShare) info() ShareInfo {
	return ShareInfo{Name: sh.Name, Label: sh.label(), Kind: sh.Kind, Writable: sh.Writable, MaxMB: int(sh.maxBytes() >> 20)}
}

func (s *Service) shareForUser(u *User, name string) (NetShare, error) {
	sh, ok := s.netShare(name)
	if !ok || !mayUseShare(u, sh) {
		return NetShare{}, ErrNotFound
	}
	return sh, nil
}

// withShare connects, runs fn, closes, and logs it.
func (s *Service) withShare(ctx context.Context, sh NetShare, who, action, p string, fn func(context.Context, netshare.FS) (int, error)) error {
	ctx, cancel := context.WithTimeout(ctx, shareOpLimit)
	defer cancel()
	fs, err := openShare(ctx, s.shareConfig(sh))
	n := 0
	if err == nil {
		n, err = fn(ctx, fs)
		fs.Close()
	}
	if action != "list" || err != nil {
		e := ShareLogEntry{At: time.Now().UTC(), Share: sh.Name, Who: who, Action: action, Path: p, Bytes: n}
		if err != nil {
			e.Error = err.Error()
		}
		s.logShare(context.WithoutCancel(ctx), e)
	}
	return err
}

func (s *Service) logShare(ctx context.Context, e ShareLogEntry) {
	key := e.Share + "/" + e.At.Format("20060102T150405.000000000") + "-" + ids.New()[:6]
	_ = s.recPut(ctx, recShareLog, key, jsonString(e))
	keys := s.recList(recShareLog, e.Share+"/")
	if len(keys) <= maxShareLog {
		return
	}
	all := s.recEntries(recShareLog, e.Share+"/")
	names := make([]string, 0, len(all))
	for k := range all {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names[:len(names)-maxShareLog] {
		_ = s.recDel(ctx, recShareLog, k)
	}
}

// ShareLog is a share's latest uses, newest first.
func (s *Service) ShareLog(name string, limit int) []ShareLogEntry {
	out := []ShareLogEntry{}
	for _, v := range s.recEntries(recShareLog, name+"/") {
		var e ShareLogEntry
		if jsonUnmarshal(v, &e) == nil {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ---------------------------------------------------------------- people

// ShareList lists a folder of a share for someone.
func (s *Service) ShareList(ctx context.Context, u *User, name, dir string) ([]netshare.Entry, error) {
	sh, err := s.shareForUser(u, name)
	if err != nil {
		return nil, err
	}
	var out []netshare.Entry
	err = s.withShare(ctx, sh, u.ID, "list", dir, func(ctx context.Context, fs netshare.FS) (int, error) {
		var err error
		out, err = fs.List(ctx, dir)
		return 0, err
	})
	if out == nil {
		out = []netshare.Entry{}
	}
	return out, shareErr(err)
}

// ShareRead reads a file of a share for someone (to import it), up to the
// share's size limit.
func (s *Service) ShareRead(ctx context.Context, u *User, name, p, why string) ([]byte, error) {
	sh, err := s.shareForUser(u, name)
	if err != nil {
		return nil, err
	}
	var data []byte
	err = s.withShare(ctx, sh, u.ID, why, p, func(ctx context.Context, fs netshare.FS) (int, error) {
		var err error
		data, err = fs.Read(ctx, p, sh.maxBytes())
		if errors.Is(err, netshare.ErrTooBig) {
			err = fmt.Errorf("files from this share can be up to %d MB", sh.maxBytes()>>20)
		}
		return len(data), err
	})
	return data, shareErr(err)
}

// shareErr: a problem on the share is the person's to fix (an input error),
// with the share's own words.
func shareErr(err error) error {
	if err == nil || errors.Is(err, ErrNotFound) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return inputErr("the share took too long to answer")
	}
	return inputErr("%v", err)
}

// ---------------------------------------------------------------- bots

func (s *Service) botShares(b Bot) []NetShare {
	var out []NetShare
	for _, sh := range s.netShares() {
		if s.botMayUseShare(b, sh) {
			out = append(out, sh)
		}
	}
	return out
}

// shareTools adds the share tools for a bot that may use a share.
func (s *Service) shareTools(b Bot, convID string, set map[string]tools.Tool, defs []llm.ToolDef) []llm.ToolDef {
	list := s.botShares(b)
	if len(list) == 0 {
		return defs
	}
	writable := false
	for _, sh := range list {
		writable = writable || sh.Writable
	}
	add := []tools.Tool{&shareTool{svc: s, bot: b, conv: convID, op: ShareListTool}, &shareTool{svc: s, bot: b, conv: convID, op: ShareReadTool}}
	if writable {
		add = append(add, &shareTool{svc: s, bot: b, conv: convID, op: ShareWriteTool})
	}
	for _, t := range add {
		if _, taken := set[t.Name()]; taken {
			continue
		}
		desc, schema := tools.Describe(t)
		set[t.Name()] = t
		defs = append(defs, llm.ToolDef{Name: t.Name(), Description: desc, Parameters: schema})
	}
	return defs
}

type shareTool struct {
	svc  *Service
	bot  Bot
	conv string
	op   string
}

func (t *shareTool) Name() string { return t.op }

func (t *shareTool) shareNames(writableOnly bool) []string {
	var out []string
	for _, sh := range t.svc.botShares(t.bot) {
		if !writableOnly || sh.Writable {
			out = append(out, sh.Name)
		}
	}
	return out
}

func (t *shareTool) Description() string {
	var lines []string
	for _, sh := range t.svc.botShares(t.bot) {
		mode := "read-only"
		if sh.Writable {
			mode = "can write"
		}
		lines = append(lines, fmt.Sprintf("%s (%s, %s)", sh.Name, sh.label(), mode))
	}
	shares := strings.Join(lines, "; ")
	switch t.op {
	case ShareListTool:
		return "List a folder on a network share (files and folders, with sizes). Shares: " + shares + ". Paths are relative to the share, like reports/2024; leave path empty for the top."
	case ShareReadTool:
		return "Read a file on a network share: its text (documents like PDF and Word are read as text). Shares: " + shares + "."
	}
	return "Write a text file on a network share (replacing it if it's there; folders are made as needed). Only for shares that can write: " + strings.Join(t.shareNames(true), ", ") + ". Only write when asked to."
}

func (t *shareTool) InputSchema() map[string]any {
	names := t.shareNames(t.op == ShareWriteTool)
	props := map[string]any{
		"share": map[string]any{"type": "string", "enum": names},
		"path":  map[string]any{"type": "string", "description": "Path inside the share, with / between folders"},
	}
	req := []string{"share", "path"}
	if t.op == ShareListTool {
		req = []string{"share"}
	}
	if t.op == ShareWriteTool {
		props["content"] = map[string]any{"type": "string", "description": "The file's whole text"}
		req = append(req, "content")
	}
	return map[string]any{"type": "object", "properties": props, "required": req}
}

func (t *shareTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}

func (t *shareTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Share   string `json:"share"`
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return tools.Result{}, fmt.Errorf("invalid arguments: %v", err)
	}
	var sh NetShare
	found := false
	for _, x := range t.svc.botShares(t.bot) { // checked again on each use
		if x.Name == a.Share {
			sh, found = x, true
		}
	}
	if !found {
		return tools.Result{}, fmt.Errorf("unknown share %q; these are yours: %s", a.Share, strings.Join(t.shareNames(false), ", "))
	}
	who := "bot:" + t.bot.Name
	var out string
	switch t.op {
	case ShareListTool:
		err := t.svc.withShare(ctx, sh, who, "list", a.Path, func(ctx context.Context, fs netshare.FS) (int, error) {
			list, err := fs.List(ctx, a.Path)
			if err != nil {
				return 0, err
			}
			var b strings.Builder
			for _, e := range list {
				if e.Dir {
					fmt.Fprintf(&b, "%s/\n", e.Name)
				} else {
					fmt.Fprintf(&b, "%s  (%s)\n", e.Name, humanBytes(e.Size))
				}
			}
			if len(list) == 0 {
				b.WriteString("(empty folder)")
			}
			if len(list) >= netshare.MaxList {
				fmt.Fprintf(&b, "(only the first %d are listed)", netshare.MaxList)
			}
			out = b.String()
			return 0, nil
		})
		if err != nil {
			return tools.Result{}, err
		}
	case ShareReadTool:
		err := t.svc.withShare(ctx, sh, who, "read", a.Path, func(ctx context.Context, fs netshare.FS) (int, error) {
			data, err := fs.Read(ctx, a.Path, sh.maxBytes())
			if errors.Is(err, netshare.ErrTooBig) {
				return 0, fmt.Errorf("files on this share can be read up to %d MB", sh.maxBytes()>>20)
			}
			if err != nil {
				return 0, err
			}
			out = fileText(ctx, path.Base("/"+a.Path), data)
			return len(data), nil
		})
		if err != nil {
			return tools.Result{}, err
		}
	case ShareWriteTool:
		if !sh.Writable {
			return tools.Result{}, errors.New("that share is read-only")
		}
		if len(a.Content) > maxShareWriteMB<<20 {
			return tools.Result{}, fmt.Errorf("a file written to a share is up to %d MB", maxShareWriteMB)
		}
		err := t.svc.withShare(ctx, sh, who, "write", a.Path, func(ctx context.Context, fs netshare.FS) (int, error) {
			if dir := path.Dir("/" + a.Path); dir != "/" {
				if err := fs.Mkdir(ctx, dir); err != nil {
					return 0, err
				}
			}
			return len(a.Content), fs.Write(ctx, a.Path, []byte(a.Content))
		})
		if err != nil {
			return tools.Result{}, err
		}
		out = fmt.Sprintf("wrote %s (%s) to %s", a.Path, humanBytes(int64(len(a.Content))), sh.Name)
	}
	return tools.Result{Output: out}, nil
}

// fileText: a file's text for a bot: documents read as text, text as it is,
// anything else described.
func fileText(ctx context.Context, name string, data []byte) string {
	text := ""
	if r, err := docs.ExtractLoose(ctx, name, data); err == nil {
		text = r.Text
	} else if utf8.Valid(data) && !strings.ContainsRune(string(data[:min(len(data), 8000)]), 0) {
		text = string(data)
	} else {
		return fmt.Sprintf("(%s is a %s file the Lounge can't read as text)", name, humanBytes(int64(len(data))))
	}
	if utf8.RuneCountInString(text) > shareTextLimit {
		r := []rune(text)
		text = string(r[:shareTextLimit]) + fmt.Sprintf("\n…(cut: the file has %d characters; only the first %d are shown)", len(r), shareTextLimit)
	}
	return text
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
