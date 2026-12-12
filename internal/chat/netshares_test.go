package chat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/netshare"
)

// memShare is a share in memory.
type memShare struct {
	files map[string][]byte
	cfg   netshare.Config
}

func (m *memShare) List(_ context.Context, dir string) ([]netshare.Entry, error) {
	dir, err := netshare.Clean(dir)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []netshare.Entry
	for p, data := range m.files {
		rest, ok := strings.CutPrefix(p, dir)
		if dir != "" && (!ok || !strings.HasPrefix(rest, "/")) {
			continue
		}
		rest = strings.TrimPrefix(rest, "/")
		name, _, isDir := strings.Cut(rest, "/")
		if !seen[name] {
			seen[name] = true
			out = append(out, netshare.Entry{Name: name, Dir: isDir, Size: int64(len(data))})
		}
	}
	return out, nil
}
func (m *memShare) Stat(context.Context, string) (netshare.Entry, error) {
	return netshare.Entry{}, nil
}
func (m *memShare) Read(_ context.Context, p string, max int64) ([]byte, error) {
	p, err := netshare.Clean(p)
	if err != nil {
		return nil, err
	}
	d, ok := m.files[p]
	if !ok {
		return nil, errors.New("file does not exist")
	}
	if int64(len(d)) > max {
		return nil, netshare.ErrTooBig
	}
	return d, nil
}
func (m *memShare) Write(_ context.Context, p string, data []byte) error {
	p, err := netshare.Clean(p)
	if err != nil {
		return err
	}
	m.files[p] = data
	return nil
}
func (m *memShare) Mkdir(context.Context, string) error { return nil }
func (m *memShare) Close() error                        { return nil }

func fakeShare(t *testing.T) *memShare {
	m := &memShare{files: map[string][]byte{
		"notes.txt":        []byte("The vault code is in the safe."),
		"reports/q1.md":    []byte("# Q1\nRevenue went up."),
		"reports/big.bin":  make([]byte, 3<<20),
		"pictures/cat.raw": {0, 1, 2, 0, 0xff},
	}}
	old := openShare
	openShare = func(_ context.Context, c netshare.Config) (netshare.FS, error) {
		m.cfg = c
		return m, nil
	}
	t.Cleanup(func() { openShare = old })
	return m
}

func TestNetSharesSettings(t *testing.T) {
	svc, _ := newService(t, &scripted{})
	if err := svc.SetSecretKey([]byte(strings.Repeat("k", 32))); err != nil {
		t.Fatalf("svc.SetSecretKey: %v", err)
	}
	ctx := t.Context()
	bad := [][]NetShare{
		{{Name: "Bad Name", Kind: "smb", Host: "nas", Share: "files"}},
		{{Name: "a", Kind: "ftp", Host: "nas", Share: "files"}},
		{{Name: "a", Kind: "smb", Host: "169.254.169.254", Share: "files"}},
		{{Name: "a", Kind: "smb", Host: "metadata.google.internal", Share: "files"}},
		{{Name: "a", Kind: "smb", Host: "nas; rm -rf /", Share: "files"}},
		{{Name: "a", Kind: "smb", Host: "nas", Share: "fi:les"}},
		{{Name: "a", Kind: "smb", Host: "nas", Share: "files", Root: "../up"}},
		{{Name: "a", Kind: "nfs", Host: "nas", Share: "srv/files", UID: 1000, GID: 1000}},
		{{Name: "a", Kind: "nfs", Host: "nas", Share: "/srv/files"}}, // no uid: would be root
		{{Name: "a", Kind: "nfs", Host: "nas", Share: "/srv/../etc", UID: 1, GID: 1}},
		{{Name: "a", Kind: "smb", Host: "nas", Share: "files", MaxMB: 5000}},
		{{Name: "a", Kind: "smb", Host: "nas", Share: "files"}, {Name: "a", Kind: "smb", Host: "nas", Share: "x"}},
		{{Name: "a", Kind: "s3", Endpoint: "ftp://s3.example.com", Share: "bucket", User: "k", Password: "s"}},
		{{Name: "a", Kind: "s3", Endpoint: "http://s3.example.com", Share: "bucket", User: "k", Password: "s"}}, // http off your network
		{{Name: "a", Kind: "s3", Endpoint: "https://169.254.169.254", Share: "bucket", User: "k", Password: "s"}},
		{{Name: "a", Kind: "s3", Endpoint: "https://k:s@s3.example.com", Share: "bucket", User: "k", Password: "s"}},
		{{Name: "a", Kind: "s3", Endpoint: "https://s3.example.com", Share: "Bad_Bucket", User: "k", Password: "s"}},
		{{Name: "a", Kind: "s3", Endpoint: "https://s3.example.com", Share: "bucket"}}, // no key
		{{Name: "a", Kind: "webdav", Endpoint: "http://cloud.example.com/dav"}},
		{{Name: "a", Kind: "sftp", Host: "box", User: "u", Password: "p"}},                   // no trusted host key
		{{Name: "a", Kind: "sftp", Host: "box", Password: "p", HostKey: "ssh-ed25519 AAAA"}}, // no user
	}
	for i, l := range bad {
		if err := svc.SaveNetShares(ctx, l); err == nil {
			t.Errorf("case %d saved", i)
		}
	}
	// Good ones of the new kinds; http is fine on your own network.
	if err := svc.SaveNetShares(ctx, []NetShare{
		{Name: "minio", Kind: "s3", Endpoint: "http://minio:9000/", Share: "files", User: "k", Password: "s", PathStyle: true},
		{Name: "cloud", Kind: "webdav", Endpoint: "https://cloud.example.com/remote.php/dav/files/me/", User: "me", Password: "app-pass"},
		{Name: "box", Kind: "sftp", Host: "box.lan", User: "lounge", UseKey: true, Password: "ignored", HostKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMpV3YVnAjWp+btr4tIQhD6c1yzstntRMB/yTPHhWCVv"},
	}); err != nil {
		t.Fatal(err)
	}
	if sh, _ := svc.netShare("box"); sh.Password != "" || !sh.UseKey {
		t.Fatal("an SFTP share signing in with the key kept a password")
	}
	if sh, _ := svc.netShare("minio"); sh.Endpoint != "http://minio:9000" {
		t.Fatalf("endpoint: %q", sh.Endpoint)
	}
	pub, err := svc.SFTPPublicKey(ctx)
	if err != nil || !strings.HasPrefix(pub, "ssh-ed25519 ") {
		t.Fatalf("lounge key: %q %v", pub, err)
	}
	if again, _ := svc.SFTPPublicKey(ctx); again != pub {
		t.Fatal("the Lounge's key changed")
	}
	if raw := svc.settingValues()[sftpKeyKey]; strings.Contains(raw, "PRIVATE KEY") {
		t.Fatal("the private key is stored in the clear")
	}
	if c := svc.shareConfig(svc.mustShare(t, "box")); !strings.Contains(c.PrivateKey, "PRIVATE KEY") {
		t.Fatal("the key isn't given to SFTP shares")
	}
	if err := svc.SaveNetShares(ctx, []NetShare{{Name: "nas", Kind: "smb", Host: "nas.local", Share: `\files\`, User: "lounge", Password: "hunter22", Root: "/team/"}}); err != nil {
		t.Fatal(err)
	}
	if raw := svc.settingValues()[netSharesKey]; strings.Contains(raw, "hunter22") {
		t.Fatalf("password stored in the clear: %s", raw)
	}
	l := svc.NetShares()
	if len(l) != 1 || l[0].Password != "" || !l[0].HasPassword || l[0].Share != "files" || l[0].Root != "team" || l[0].Writable || l[0].Everyone {
		t.Fatalf("listed: %+v", l)
	}
	// Saved again without the password: kept. With another account: not.
	l[0].Label = "Team files"
	if err := svc.SaveNetShares(ctx, l); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	if sh, _ := svc.netShare("nas"); sh.Password != "hunter22" {
		t.Fatalf("password lost: %q", sh.Password)
	}
	l[0].User = "someone-else"
	if err := svc.SaveNetShares(ctx, l); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	if sh, _ := svc.netShare("nas"); sh.Password != "" {
		t.Fatal("password kept for another account")
	}
}

func TestNetSharesPeople(t *testing.T) {
	svc, _ := newService(t, &scripted{})
	ctx := t.Context()
	m := fakeShare(t)
	if err := svc.SaveNetShares(ctx, []NetShare{{Name: "nas", Kind: "nfs", Host: "10.0.0.5", Share: "/srv", UID: 1000, GID: 1000}}); err != nil {
		t.Fatal(err)
	}
	admin := &User{ID: "ann", IsAdmin: true}
	bob := &User{ID: "bob"}
	if len(svc.SharesFor(admin)) != 1 || len(svc.SharesFor(bob)) != 0 {
		t.Fatal("by default only admins may use a share")
	}
	if _, err := svc.ShareList(ctx, bob, "nas", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob listed: %v", err)
	}
	list, err := svc.ShareList(ctx, admin, "nas", "")
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %v %v", list, err)
	}
	if m.cfg.UID != 1000 || m.cfg.Share != "/srv" {
		t.Fatalf("config: %+v", m.cfg)
	}
	if _, err := svc.ShareRead(ctx, admin, "nas", "../../etc/passwd", "import"); err == nil {
		t.Fatal("read outside the share")
	}
	if data, err := svc.ShareRead(ctx, admin, "nas", "reports/big.bin", "import"); err != nil || len(data) != 3<<20 {
		t.Fatalf("3 MB file (the limit is 20): %v", err)
	}
	// Bob is let in by name.
	l := svc.NetShares()
	l[0].People = []string{"bob"}
	l[0].MaxMB = 1
	if err := svc.SaveNetShares(ctx, l); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	if data, err := svc.ShareRead(ctx, bob, "nas", "notes.txt", "import"); err != nil || string(data) != "The vault code is in the safe." {
		t.Fatalf("bob read: %q %v", data, err)
	}
	if _, err := svc.ShareRead(ctx, bob, "nas", "reports/big.bin", "import"); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Fatalf("limit: %v", err)
	}
	// Off: nobody.
	l[0].Off = true
	if err := svc.SaveNetShares(ctx, l); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	if len(svc.SharesFor(admin)) != 0 {
		t.Fatal("an off share is listed")
	}
	log := svc.ShareLog("nas", 0)
	if len(log) < 3 || log[0].Who == "" {
		t.Fatalf("log: %+v", log)
	}
	// Removing the share removes its log.
	if err := svc.SaveNetShares(ctx, nil); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	if len(svc.ShareLog("nas", 0)) != 0 {
		t.Fatal("log kept")
	}
}

func toolNames(defs []llm.ToolDef) []string {
	var out []string
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}

func TestNetSharesBotTools(t *testing.T) {
	svc, _ := newService(t, &scripted{})
	ctx := t.Context()
	m := fakeShare(t)
	if _, err := svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: "http://127.0.0.1:1", APIKey: "k", DefaultModel: "m", Cloud: true}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	local := Bot{Name: "helper", Backend: "fake"}
	cloud := Bot{Name: "sky", Backend: "cloudy"}
	if err := svc.SaveNetShares(ctx, []NetShare{{Name: "nas", Kind: "smb", Host: "nas", Share: "files"}}); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	if defs, _ := svc.botTools(local, "c1"); len(defs) != 0 {
		t.Fatalf("a bot not on the list got %v", toolNames(defs))
	}
	l := svc.NetShares()
	l[0].Bots = []string{"helper", "sky"}
	if err := svc.SaveNetShares(ctx, l); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	defs, set := svc.botTools(local, "c1")
	if names := toolNames(defs); !slices.Equal(names, []string{ShareListTool, ShareReadTool}) {
		t.Fatalf("read-only share: %v", names)
	}
	if defs, _ := svc.botTools(cloud, "c1"); len(defs) != 0 {
		t.Fatal("a cloud bot got the share without Cloud bots")
	}
	run := func(name, args string) (string, error) {
		res, err := set[name].(*shareTool).RunJSON(ctx, json.RawMessage(args))
		return res.Output, err
	}
	out, err := run(ShareListTool, `{"share":"nas","path":"reports"}`)
	if err != nil || !strings.Contains(out, "q1.md") {
		t.Fatalf("list: %q %v", out, err)
	}
	out, err = run(ShareReadTool, `{"share":"nas","path":"reports/q1.md"}`)
	if err != nil || !strings.Contains(out, "Revenue went up") {
		t.Fatalf("read: %q %v", out, err)
	}
	if out, _ := run(ShareReadTool, `{"share":"nas","path":"pictures/cat.raw"}`); !strings.Contains(out, "can't read as text") {
		t.Fatalf("binary: %q", out)
	}
	if _, err := run(ShareReadTool, `{"share":"other","path":"notes.txt"}`); err == nil {
		t.Fatal("read an unknown share")
	}
	if _, err := run(ShareReadTool, `{"share":"nas","path":"../secret"}`); err == nil {
		t.Fatal("read outside")
	}
	// Writable: the write tool appears and works; cloud bots with the switch on.
	l[0].Writable, l[0].CloudBots = true, true
	if err := svc.SaveNetShares(ctx, l); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	defs, set = svc.botTools(local, "c1")
	if !slices.Contains(toolNames(defs), ShareWriteTool) {
		t.Fatal("no write tool")
	}
	if _, err := run(ShareWriteTool, `{"share":"nas","path":"out/summary.md","content":"done"}`); err != nil || string(m.files["out/summary.md"]) != "done" {
		t.Fatalf("write: %v %q", err, m.files["out/summary.md"])
	}
	if defs, _ := svc.botTools(cloud, "c1"); len(defs) == 0 {
		t.Fatal("Cloud bots on, but the cloud bot got nothing")
	}
	// Made read-only again: an old tool set can't write.
	l[0].Writable = false
	if err := svc.SaveNetShares(ctx, l); err != nil {
		t.Fatalf("svc.SaveNetShares: %v", err)
	}
	if _, err := run(ShareWriteTool, `{"share":"nas","path":"x.txt","content":"no"}`); err == nil {
		t.Fatal("wrote to a read-only share")
	}
	found := false
	for _, e := range svc.ShareLog("nas", 0) {
		found = found || (e.Who == "bot:helper" && e.Action == "write" && e.Path == "out/summary.md")
	}
	if !found {
		t.Fatal("the write isn't in the log")
	}
}

func (s *Service) mustShare(t *testing.T, name string) NetShare {
	sh, ok := s.netShare(name)
	if !ok {
		t.Fatalf("no share %s", name)
	}
	return sh
}
