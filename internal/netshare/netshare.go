// Package netshare reads and writes files on network shares, SMB (Windows
// file servers, most NAS) and NFSv3, without mounting anything: the Lounge
// connects itself, as the user it's given, with no extra privileges.
//
// Every path is confined to the share's folder: no "..", no absolute paths,
// no drive letters, streams (name:stream) or control characters. Files are
// read and written whole, up to a size limit. A share's malformed answer
// can't crash the server: the libraries' panics are turned into errors.
package netshare

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"mcpserver/internal/netguard"

	"mcpserver/internal/third_party/nfs"
	"mcpserver/internal/third_party/nfs/rpc"
	"mcpserver/internal/third_party/smb2"
)

// Kinds of share.
const (
	SMB    = "smb"
	NFS    = "nfs"
	S3     = "s3"
	WebDAV = "webdav"
	SFTP   = "sftp"
)

// Config is how to reach a share.
type Config struct {
	Kind     string
	Host     string // name or address
	Port     int    // SMB: 445 if 0; NFS: 0 asks the portmapper, else MOUNT and NFS are both on this port
	Share    string // SMB: the share's name; NFS: the export's path (/srv/files)
	Root     string // a folder inside it to stay in ("" for all of it)
	User     string // SMB
	Password string // SMB
	Domain   string // SMB (optional)
	UID, GID uint32 // NFS (AUTH_UNIX)

	// S3 and WebDAV: the server's address (https://…); S3: the bucket is
	// Share, the access key User and the secret Password.
	Endpoint  string
	Region    string // S3
	PathStyle bool   // S3: endpoint/bucket/key

	// SFTP: Share is the base folder on the server ("" = the account's home);
	// PrivateKey (OpenSSH PEM) signs in, else Password. HostKey is the
	// server's key the admin trusted (authorized_keys form): any other is
	// refused.
	PrivateKey string
	HostKey    string
}

// Entry is a file or folder.
type Entry struct {
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified,omitzero"`
}

// FS is an open share. Not for use by several goroutines at once.
type FS interface {
	List(ctx context.Context, dir string) ([]Entry, error)
	Stat(ctx context.Context, p string) (Entry, error)
	Read(ctx context.Context, p string, max int64) ([]byte, error)
	Write(ctx context.Context, p string, data []byte) error
	Mkdir(ctx context.Context, p string) error
	Close() error
}

// Limits.
const (
	MaxList   = 2000
	DialLimit = 10 * time.Second
)

// ErrTooBig: a file is over the size limit.
var ErrTooBig = errors.New("the file is too big")

// Clean checks a path inside a share and returns it with forward slashes,
// no leading slash ("" is the share's folder itself).
func Clean(p string) (string, error) {
	if len(p) > 1000 {
		return "", errors.New("that path is too long")
	}
	p = strings.ReplaceAll(p, "\\", "/")
	for _, r := range p {
		if unicode.IsControl(r) {
			return "", errors.New("that path has a control character")
		}
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", errors.New("paths can't go up out of the share's folder")
		}
		if strings.ContainsAny(part, ":*?\"<>|") {
			return "", fmt.Errorf("%q isn't allowed in a name here", part)
		}
	}
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "." {
		p = ""
	}
	return p, nil
}

// Open connects to a share and checks its folder is there.
func Open(ctx context.Context, c Config) (fs FS, err error) {
	defer recoverInto(&err)
	root, err := Clean(c.Root)
	if err != nil {
		return nil, err
	}
	switch c.Kind {
	case SMB:
		return openSMB(ctx, c, root)
	case NFS:
		return openNFS(ctx, c, root)
	case S3:
		return openS3(ctx, c, root)
	case WebDAV:
		return openWebDAV(ctx, c, root)
	case SFTP:
		return openSFTP(ctx, c, root)
	}
	return nil, fmt.Errorf("unknown kind of share %q", c.Kind)
}

func init() { rpc.DialControl = guardDial }

// guardDial refuses link-local and other special addresses (cloud metadata
// services) once a name is resolved, so a share's host name can't point there.
func guardDial(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	return netguard.CheckHost(host)
}

func guardHost(host string) error { return netguard.CheckHost(host) }

func recoverInto(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("the share answered something that couldn't be read (%v)", r)
	}
}

func sortEntries(list []Entry) []Entry {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Dir != list[j].Dir {
			return list[i].Dir
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list
}

func readAll(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, ErrTooBig
	}
	return data, nil
}

// ---------------------------------------------------------------- SMB

type smbFS struct {
	conn    net.Conn
	session *smb2.Session
	share   *smb2.Share
	root    string
}

func openSMB(ctx context.Context, c Config, root string) (FS, error) {
	port := c.Port
	if port == 0 {
		port = 445
	}
	d := net.Dialer{Timeout: DialLimit, Control: guardDial}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("couldn't reach %s: %w", c.Host, err)
	}
	dialer := &smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: c.User, Password: c.Password, Domain: c.Domain}}
	session, err := dialer.DialContext(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("signing in to %s didn't work: %w", c.Host, err)
	}
	share, err := session.WithContext(ctx).Mount(c.Share)
	if err != nil {
		_ = session.Logoff()
		conn.Close()
		return nil, fmt.Errorf("couldn't open the share %q: %w", c.Share, err)
	}
	fs := &smbFS{conn: conn, session: session, share: share, root: root}
	if root != "" {
		if st, err := share.WithContext(ctx).Stat(fs.full("")); err != nil || !st.IsDir() {
			fs.Close()
			return nil, fmt.Errorf("the folder %q isn't on the share", root)
		}
	}
	return fs, nil
}

func (f *smbFS) full(p string) string {
	return strings.ReplaceAll(strings.Trim(path.Join(f.root, p), "/"), "/", `\`)
}

func (f *smbFS) at(ctx context.Context) *smb2.Share { return f.share.WithContext(ctx) }

func (f *smbFS) List(ctx context.Context, dir string) (out []Entry, err error) {
	defer recoverInto(&err)
	if dir, err = Clean(dir); err != nil {
		return nil, err
	}
	list, err := f.at(ctx).ReadDir(f.full(dir))
	if err != nil {
		return nil, err
	}
	for _, fi := range list {
		if len(out) >= MaxList {
			break
		}
		out = append(out, Entry{Name: fi.Name(), Dir: fi.IsDir(), Size: fi.Size(), Modified: fi.ModTime().UTC()})
	}
	return sortEntries(out), nil
}

func (f *smbFS) Stat(ctx context.Context, p string) (e Entry, err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil {
		return Entry{}, err
	}
	fi, err := f.at(ctx).Stat(f.full(p))
	if err != nil {
		return Entry{}, err
	}
	return Entry{Name: path.Base("/" + p), Dir: fi.IsDir(), Size: fi.Size(), Modified: fi.ModTime().UTC()}, nil
}

func (f *smbFS) Read(ctx context.Context, p string, max int64) (data []byte, err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil {
		return nil, err
	}
	fh, err := f.at(ctx).Open(f.full(p))
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, errors.New("that's a folder")
	}
	if st.Size() > max {
		return nil, ErrTooBig
	}
	// Read exactly its size: some servers answer a read past the end
	// with an error the library can't parse.
	data = make([]byte, st.Size())
	if _, err := io.ReadFull(fh, data); err != nil {
		return nil, err
	}
	return data, nil
}

func (f *smbFS) Write(ctx context.Context, p string, data []byte) (err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil || p == "" {
		return errors.New("that isn't a file's path")
	}
	return f.at(ctx).WriteFile(f.full(p), data, 0o644)
}

func (f *smbFS) Mkdir(ctx context.Context, p string) (err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil || p == "" {
		return errors.New("that isn't a folder's path")
	}
	return f.at(ctx).MkdirAll(f.full(p), 0o755)
}

func (f *smbFS) Close() error {
	// Signing off is a courtesy: closing the connection is what counts, and a
	// broken session can panic on the way out.
	defer func() { _ = recover() }()
	_ = f.share.Umount()
	_ = f.session.Logoff()
	return f.conn.Close()
}

// ---------------------------------------------------------------- NFS

type nfsFS struct {
	mount  *nfs.Mount
	target *nfs.Target
	root   string
}

func openNFS(ctx context.Context, c Config, root string) (FS, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	addr := c.Host // the portmapper says where MOUNT and NFS are
	if c.Port > 0 {
		addr = net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) // both on this port
	}
	m, err := nfs.DialMount(addr)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach %s's NFS service: %w", c.Host, err)
	}
	t, err := m.Mount(c.Share, rpc.NewAuthUnix("lounge", c.UID, c.GID).Auth())
	if err != nil {
		m.Close()
		hint := ""
		if strings.Contains(err.Error(), "ACCES") {
			hint = " (the export must allow this server; and since the Lounge doesn't run as root, its options need \"insecure\")"
		}
		return nil, fmt.Errorf("couldn't open the export %q: %w%s", c.Share, err, hint)
	}
	fs := &nfsFS{mount: m, target: t, root: root}
	if root != "" {
		if fi, _, err := t.Lookup(fs.full("")); err != nil || !fi.IsDir() {
			fs.Close()
			return nil, fmt.Errorf("the folder %q isn't in the export", root)
		}
	}
	return fs, nil
}

func (f *nfsFS) full(p string) string { return "/" + strings.Trim(path.Join(f.root, p), "/") }

func (f *nfsFS) List(ctx context.Context, dir string) (out []Entry, err error) {
	defer recoverInto(&err)
	if dir, err = Clean(dir); err != nil {
		return nil, err
	}
	list, err := f.target.ReadDirPlus(f.full(dir))
	if err != nil {
		return nil, err
	}
	for _, e := range list {
		if e.FileName == "." || e.FileName == ".." {
			continue
		}
		if len(out) >= MaxList {
			break
		}
		out = append(out, Entry{Name: e.FileName, Dir: e.IsDir(), Size: e.Size(), Modified: e.ModTime().UTC()})
	}
	return sortEntries(out), nil
}

func (f *nfsFS) Stat(ctx context.Context, p string) (e Entry, err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil {
		return Entry{}, err
	}
	fi, _, err := f.target.Lookup(f.full(p))
	if err != nil {
		return Entry{}, err
	}
	return Entry{Name: path.Base("/" + p), Dir: fi.IsDir(), Size: fi.Size(), Modified: fi.ModTime().UTC()}, nil
}

func (f *nfsFS) Read(ctx context.Context, p string, max int64) (data []byte, err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil {
		return nil, err
	}
	fi, _, err := f.target.Lookup(f.full(p))
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, errors.New("that's a folder")
	}
	if fi.Size() > max {
		return nil, ErrTooBig
	}
	fh, err := f.target.Open(f.full(p))
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	return readAll(fh, max)
}

func (f *nfsFS) Write(ctx context.Context, p string, data []byte) (err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil || p == "" {
		return errors.New("that isn't a file's path")
	}
	full := f.full(p)
	if fi, _, err := f.target.Lookup(full); err == nil {
		if fi.IsDir() {
			return errors.New("that's a folder")
		}
		if err := f.target.Remove(full); err != nil { // replaced whole (OpenFile doesn't truncate)
			return err
		}
	}
	fh, err := f.target.OpenFile(full, 0o644)
	if err != nil {
		return err
	}
	if _, err := fh.Write(data); err != nil {
		fh.Close()
		return err
	}
	return fh.Close()
}

func (f *nfsFS) Mkdir(ctx context.Context, p string) (err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil || p == "" {
		return errors.New("that isn't a folder's path")
	}
	cur := ""
	for _, part := range strings.Split(p, "/") {
		cur = path.Join(cur, part)
		if fi, _, err := f.target.Lookup(f.full(cur)); err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("%s is a file", cur)
			}
			continue
		}
		if _, err := f.target.Mkdir(f.full(cur), 0o755); err != nil && !os.IsExist(err) {
			return err
		}
	}
	return nil
}

func (f *nfsFS) Close() error {
	defer func() { _ = recover() }() // a broken mount can panic on the way out
	f.target.Close()
	_ = f.mount.Unmount() // a courtesy: closing is what counts
	return f.mount.Close()
}
