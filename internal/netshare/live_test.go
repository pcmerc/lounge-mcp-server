package netshare

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLiveSMB runs against a real SMB server when LOUNGE_TEST_SMB is set:
// host:port, with a share FILES holding team/hello.txt and team/reports/q1.md,
// and outside.txt next to team; user lounge, password s3cret-pass.
func TestLiveSMB(t *testing.T) {
	addr := os.Getenv("LOUNGE_TEST_SMB")
	if addr == "" {
		t.Skip("LOUNGE_TEST_SMB not set")
	}
	host, portS, _ := strings.Cut(addr, ":")
	port, _ := strconv.Atoi(portS)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg := Config{Kind: SMB, Host: host, Port: port, Share: "FILES", Root: "team", User: "lounge", Password: "s3cret-pass"}
	if _, err := Open(ctx, Config{Kind: SMB, Host: host, Port: port, Share: "FILES", User: "lounge", Password: "wrong"}); err == nil {
		t.Fatal("a wrong password worked")
	}
	fs, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	all, err := fs.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var list []Entry
	for _, e := range all {
		if e.Name != "out" { // written by an earlier run
			list = append(list, e)
		}
	}
	if len(list) != 2 || !list[0].Dir || list[0].Name != "reports" || list[1].Name != "hello.txt" {
		t.Fatalf("list: %+v", list)
	}
	data, err := fs.Read(ctx, "hello.txt", 1<<20)
	if err != nil || string(data) != "hello from the NAS\n" {
		t.Fatalf("read: %q %v", data, err)
	}
	if _, err := fs.Read(ctx, "hello.txt", 5); err != ErrTooBig {
		t.Fatalf("limit: %v", err)
	}
	if _, err := fs.Read(ctx, "../outside.txt", 1<<20); err == nil {
		t.Fatal("read outside the root")
	}
	if _, err := fs.Read(ctx, `..\outside.txt`, 1<<20); err == nil {
		t.Fatal("read outside the root (backslashes)")
	}
	if err := fs.Mkdir(ctx, "out/deeper"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Write(ctx, "out/deeper/note.txt", []byte("written by the Lounge")); err != nil {
		t.Fatal(err)
	}
	if err := fs.Write(ctx, "out/deeper/note.txt", []byte("again")); err != nil {
		t.Fatal(err)
	}
	if data, _ := fs.Read(ctx, "out/deeper/note.txt", 100); string(data) != "again" {
		t.Fatalf("rewritten: %q", data)
	}
	if e, err := fs.Stat(ctx, "reports/q1.md"); err != nil || e.Dir || e.Size != 5 {
		t.Fatalf("stat: %+v %v", e, err)
	}
}

// TestLiveNFS runs against a real NFSv3 server when LOUNGE_TEST_NFS is set:
// host:port (MOUNT and NFS on one port), exporting "/" with team/hello.txt,
// team/reports/q1.md and outside.txt.
func TestLiveNFS(t *testing.T) {
	addr := os.Getenv("LOUNGE_TEST_NFS")
	if addr == "" {
		t.Skip("LOUNGE_TEST_NFS not set")
	}
	host, portS, _ := strings.Cut(addr, ":")
	port, _ := strconv.Atoi(portS)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fs, err := Open(ctx, Config{Kind: NFS, Host: host, Port: port, Share: "/", Root: "team", UID: 1000, GID: 1000})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	all, err := fs.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var list []Entry
	for _, e := range all {
		if e.Name != "out" { // written by an earlier run
			list = append(list, e)
		}
	}
	if len(list) != 2 || !list[0].Dir || list[0].Name != "reports" || list[1].Name != "hello.txt" {
		t.Fatalf("list: %+v", list)
	}
	data, err := fs.Read(ctx, "hello.txt", 1<<20)
	if err != nil || string(data) != "hello over NFS\n" {
		t.Fatalf("read: %q %v", data, err)
	}
	if _, err := fs.Read(ctx, "hello.txt", 5); err != ErrTooBig {
		t.Fatalf("limit: %v", err)
	}
	if _, err := fs.Read(ctx, "../outside.txt", 1<<20); err == nil {
		t.Fatal("read outside the root")
	}
	if err := fs.Mkdir(ctx, "out/deeper"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Write(ctx, "out/deeper/note.txt", []byte("written by the Lounge, a longer first version")); err != nil {
		t.Fatal(err)
	}
	if err := fs.Write(ctx, "out/deeper/note.txt", []byte("again")); err != nil {
		t.Fatal(err)
	}
	if data, _ := fs.Read(ctx, "out/deeper/note.txt", 100); string(data) != "again" {
		t.Fatalf("rewritten: %q", data)
	}
	if _, err := Open(ctx, Config{Kind: NFS, Host: host, Port: port, Share: "/", Root: "missing", UID: 1000, GID: 1000}); err == nil {
		t.Fatal("a missing root opened")
	}
}

// liveCheck runs the same checks on any kind of share whose root is "team"
// holding hello.txt ("hello from the NAS\n") and reports/q1.md ("# Q1\n"),
// with outside.txt next to team.
func liveCheck(t *testing.T, cfg Config) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fs, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	list, err := fs.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range list {
		if e.Name != "out" { // written by an earlier run
			names = append(names, e.Name+map[bool]string{true: "/"}[e.Dir])
		}
	}
	if strings.Join(names, ",") != "reports/,hello.txt" {
		t.Fatalf("list: %v", names)
	}
	data, err := fs.Read(ctx, "hello.txt", 1<<20)
	if err != nil || string(data) != "hello from the NAS\n" {
		t.Fatalf("read: %q %v", data, err)
	}
	if _, err := fs.Read(ctx, "hello.txt", 5); err != ErrTooBig {
		t.Fatalf("limit: %v", err)
	}
	if _, err := fs.Read(ctx, "missing.txt", 100); err == nil {
		t.Fatal("read a missing file")
	}
	for _, p := range []string{"../outside.txt", `..\outside.txt`, "reports/../../outside.txt"} {
		if _, err := fs.Read(ctx, p, 1<<20); err == nil {
			t.Fatalf("read outside the root: %s", p)
		}
	}
	if err := fs.Mkdir(ctx, "out/deeper"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Write(ctx, "out/deeper/note.txt", []byte("written by the Lounge, a longer first version")); err != nil {
		t.Fatal(err)
	}
	if err := fs.Write(ctx, "out/deeper/note.txt", []byte("again")); err != nil {
		t.Fatal(err)
	}
	if data, err := fs.Read(ctx, "out/deeper/note.txt", 100); string(data) != "again" {
		t.Fatalf("rewritten: %q %v", data, err)
	}
	if e, err := fs.Stat(ctx, "reports/q1.md"); err != nil || e.Dir || e.Size != 5 {
		t.Fatalf("stat: %+v %v", e, err)
	}
	if e, err := fs.Stat(ctx, "reports"); err != nil || !e.Dir {
		t.Fatalf("stat folder: %+v %v", e, err)
	}
	sub, err := fs.List(ctx, "out/deeper")
	if err != nil || len(sub) != 1 || sub[0].Name != "note.txt" || sub[0].Size != 5 {
		t.Fatalf("list sub: %+v %v", sub, err)
	}
}

func liveAddr(t *testing.T, env string) (string, int) {
	addr := os.Getenv(env)
	if addr == "" {
		t.Skip(env + " not set")
	}
	host, p, _ := strings.Cut(addr, ":")
	port, _ := strconv.Atoi(p)
	return host, port
}

// LOUNGE_TEST_S3=host:port: rclone serve s3 with --auth-key LOUNGEKEY,lounge-secret-123
// and a bucket "files".
func TestLiveS3(t *testing.T) {
	host, port := liveAddr(t, "LOUNGE_TEST_S3")
	ep := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
	cfg := Config{Kind: S3, Endpoint: ep, Share: "files", Root: "team", PathStyle: true, User: "LOUNGEKEY", Password: "lounge-secret-123"}
	bad := cfg
	bad.Password = "wrong"
	if _, err := Open(context.Background(), bad); err == nil {
		t.Fatal("a wrong secret worked")
	}
	liveCheck(t, cfg)
}

// LOUNGE_TEST_DAV=host:port: rclone serve webdav --user dav --pass dav-pass-123.
func TestLiveWebDAV(t *testing.T) {
	host, port := liveAddr(t, "LOUNGE_TEST_DAV")
	ep := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
	cfg := Config{Kind: WebDAV, Endpoint: ep, Root: "team", User: "dav", Password: "dav-pass-123"}
	bad := cfg
	bad.Password = "wrong"
	if _, err := Open(context.Background(), bad); err == nil {
		t.Fatal("a wrong password worked")
	}
	liveCheck(t, cfg)
}

// LOUNGE_TEST_SFTP=host:port: rclone serve sftp --user lounge --pass
// sftp-pass-123 --authorized-keys (the key in LOUNGE_TEST_SFTP_KEY).
func TestLiveSFTP(t *testing.T) {
	host, port := liveAddr(t, "LOUNGE_TEST_SFTP")
	cfg := Config{Kind: SFTP, Host: host, Port: port, User: "lounge", Password: "sftp-pass-123", Root: "team"}
	// First: the server's key isn't trusted, and the error says what it is.
	_, err := Open(context.Background(), cfg)
	var uk *UnknownHostKey
	if !errors.As(err, &uk) || !strings.HasPrefix(uk.Fingerprint, "SHA256:") || uk.Changed {
		t.Fatalf("untrusted: %v", err)
	}
	cfg.HostKey = uk.Key
	liveCheck(t, cfg)
	// A different trusted key: refused, as changed.
	_, pub, _ := NewKey()
	wrong := cfg
	wrong.HostKey = pub
	if _, err := Open(context.Background(), wrong); !errors.As(err, &uk) || !uk.Changed {
		t.Fatalf("a changed key: %v", err)
	}
	// With the Lounge's key and no password.
	if kf := os.Getenv("LOUNGE_TEST_SFTP_KEY"); kf != "" {
		key, _ := os.ReadFile(kf)
		k := cfg
		k.Password, k.PrivateKey = "", string(key)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		fs, err := Open(ctx, k)
		if err != nil {
			t.Fatalf("with the key: %v", err)
		}
		fs.Close()
	}
	bad := cfg
	bad.Password = "wrong"
	if _, err := Open(context.Background(), bad); err == nil {
		t.Fatal("a wrong password worked")
	}
}
