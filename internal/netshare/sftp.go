package netshare

// SFTP (any server with SSH) as shares: a small SFTP version 3 client (the
// version OpenSSH speaks), one request at a time, over the vendored
// golang.org/x/crypto/ssh. The server's key must be the one the admin
// trusted; signing in is with the Lounge's own key or a password.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/third_party/xcrypto/ssh"
)

// UnknownHostKey: the server's key isn't trusted yet (or changed). Key is
// what it showed, in authorized_keys form, for the admin to check.
type UnknownHostKey struct {
	Key         string
	Fingerprint string
	Changed     bool
}

func (e *UnknownHostKey) Error() string {
	if e.Changed {
		return "the server's key changed (now " + e.Fingerprint + "): if that's expected, trust the new key; otherwise someone may be in the way"
	}
	return "the server's key isn't trusted yet: " + e.Fingerprint
}

// NewKey makes a key for the Lounge to sign in with (OpenSSH PEM, and its
// public half in authorized_keys form).
func NewKey() (private, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, "lounge")
	if err != nil {
		return "", "", err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(block)), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp))) + " lounge", nil
}

type sftpFS struct {
	conn *ssh.Client
	sess *ssh.Session
	w    io.WriteCloser
	r    io.Reader
	id   uint32
	base string // the folder on the server everything is under
	dead bool
}

const (
	fxInit     = 1
	fxVersion  = 2
	fxOpen     = 3
	fxClose    = 4
	fxRead     = 5
	fxWrite    = 6
	fxOpendir  = 11
	fxReaddir  = 12
	fxRemove   = 13
	fxMkdir    = 14
	fxRealpath = 16
	fxStat     = 17
	fxStatus   = 101
	fxHandle   = 102
	fxData     = 103
	fxName     = 104
	fxAttrs    = 105

	fxOK      = 0
	fxEOF     = 1
	fxNoFile  = 2
	fxDenied  = 3
	fxFailure = 4

	openRead  = 0x01
	openWrite = 0x02
	openCreat = 0x08
	openTrunc = 0x10

	chunk     = 32 << 10
	maxPacket = 256 << 10 // a READ answers at most chunk; a NAME of a folder, a few KB a name
)

func openSFTP(ctx context.Context, c Config, root string) (fs FS, err error) {
	defer recoverInto(&err)
	port := c.Port
	if port == 0 {
		port = 22
	}
	var auth []ssh.AuthMethod
	if c.PrivateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(c.PrivateKey))
		if err != nil {
			return nil, errors.New("the Lounge's key couldn't be read")
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if c.Password != "" {
		auth = append(auth, ssh.Password(c.Password))
	}
	if len(auth) == 0 {
		return nil, errors.New("a key or a password is needed")
	}
	var trusted ssh.PublicKey
	if c.HostKey != "" {
		trusted, _, _, _, err = ssh.ParseAuthorizedKey([]byte(c.HostKey))
		if err != nil {
			return nil, errors.New("the trusted server key couldn't be read")
		}
	}
	cfg := &ssh.ClientConfig{
		User: c.User,
		Auth: auth,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if trusted != nil && string(key.Marshal()) == string(trusted.Marshal()) {
				return nil
			}
			return &UnknownHostKey{Key: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), Fingerprint: ssh.FingerprintSHA256(key), Changed: trusted != nil}
		},
		Timeout: DialLimit,
	}
	d := net.Dialer{Timeout: DialLimit, Control: guardDial}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(port))
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach %s: %w", c.Host, err)
	}
	// The handshake and every request after it end with ctx.
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	_ = raw.SetDeadline(time.Now().Add(30 * time.Second)) // fails only on a closed connection, which the handshake reports
	sc, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		stop()
		raw.Close()
		var uk *UnknownHostKey
		if errors.As(err, &uk) {
			return nil, uk
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, errors.New("signing in didn't work: check the user, and that the Lounge's key (or the password) is allowed")
		}
		return nil, fmt.Errorf("couldn't connect over SSH: %w", err)
	}
	_ = raw.SetDeadline(time.Time{}) // as above
	client := ssh.NewClient(sc, chans, reqs)
	f := &sftpFS{conn: client}
	fail := func(e error) (FS, error) { f.Close(); stop(); return nil, e }
	if f.sess, err = client.NewSession(); err != nil {
		return fail(err)
	}
	if f.w, err = f.sess.StdinPipe(); err != nil {
		return fail(err)
	}
	if f.r, err = f.sess.StdoutPipe(); err != nil {
		return fail(err)
	}
	if err := f.sess.RequestSubsystem("sftp"); err != nil {
		return fail(errors.New("the server doesn't offer SFTP"))
	}
	// INIT → VERSION
	if err := f.send(fxInit, u32(3)); err != nil {
		return fail(err)
	}
	typ, _, err := f.recv()
	if err != nil || typ != fxVersion {
		return fail(errors.New("the server's SFTP didn't start"))
	}
	base := c.Share
	if base == "" {
		base = "."
	}
	if base, err = f.realpath(base); err != nil {
		return fail(fmt.Errorf("the folder %q: %w", c.Share, err))
	}
	f.base = path.Join(base, root)
	if e, err := f.stat(f.base); err != nil || !e.Dir {
		return fail(fmt.Errorf("the folder %q isn't on the server", path.Join(c.Share, root)))
	}
	stop() // from here, each operation watches its own ctx
	return f, nil
}

// ---------------------------------------------------------------- packets

type buf []byte

func u32(v uint32) buf         { return binary.BigEndian.AppendUint32(nil, v) }
func (b buf) u32(v uint32) buf { return binary.BigEndian.AppendUint32(b, v) }
func (b buf) u64(v uint64) buf { return binary.BigEndian.AppendUint64(b, v) }
func (b buf) str(s string) buf { return append(b.u32(uint32(len(s))), s...) }

type reader struct {
	b   []byte
	err error
}

func (r *reader) u32() uint32 {
	if len(r.b) < 4 {
		r.err = errors.New("short packet")
		return 0
	}
	v := binary.BigEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}
func (r *reader) u64() uint64 {
	if len(r.b) < 8 {
		r.err = errors.New("short packet")
		return 0
	}
	v := binary.BigEndian.Uint64(r.b)
	r.b = r.b[8:]
	return v
}
func (r *reader) str() string {
	n := r.u32()
	if r.err != nil || uint64(n) > uint64(len(r.b)) {
		r.err = errors.New("short packet")
		return ""
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	return s
}

// send writes a packet; for requests (all but INIT) body starts after the id.
func (f *sftpFS) send(typ byte, body buf) error {
	// Writes go in chunks, so only a bug makes one this big; its length
	// wouldn't fit the header.
	if len(body) > maxPacket {
		return fmt.Errorf("an SFTP request of %d bytes is too big", len(body))
	}
	pkt := make(buf, 0, 9+len(body))
	pkt = pkt.u32(uint32(1 + len(body)))
	pkt = append(pkt, typ)
	pkt = append(pkt, body...)
	_, err := f.w.Write(pkt)
	return err
}

func (f *sftpFS) recv() (byte, []byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(f.r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n < 1 || n > maxPacket {
		return 0, nil, errors.New("the server sent a packet that's too big")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(f.r, b); err != nil {
		return 0, nil, err
	}
	return b[0], b[1:], nil
}

// call sends a request and returns the answer's type and body (after the id).
func (f *sftpFS) call(ctx context.Context, typ byte, body buf) (byte, *reader, error) {
	if f.dead {
		return 0, nil, errors.New("the connection to the server was closed")
	}
	stop := context.AfterFunc(ctx, func() { f.dead = true; f.conn.Close() })
	defer stop()
	f.id++
	id := f.id
	if err := f.send(typ, append(u32(id), body...)); err != nil {
		return 0, nil, f.lost(ctx, err)
	}
	rt, b, err := f.recv()
	if err != nil {
		return 0, nil, f.lost(ctx, err)
	}
	r := &reader{b: b}
	if got := r.u32(); r.err != nil || got != id {
		f.dead = true
		return 0, nil, errors.New("the server answered out of order")
	}
	if rt == fxStatus {
		code := r.u32()
		msg := r.str()
		return rt, r, statusErr(code, msg)
	}
	return rt, r, nil
}

func (f *sftpFS) lost(ctx context.Context, err error) error {
	f.dead = true
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type statusError struct {
	code uint32
	msg  string
}

func (e *statusError) Error() string {
	switch e.code {
	case fxNoFile:
		return "file does not exist"
	case fxDenied:
		return "access denied"
	}
	if e.msg != "" {
		return e.msg
	}
	return "the server refused (" + strconv.Itoa(int(e.code)) + ")"
}

func statusErr(code uint32, msg string) error {
	if code == fxOK {
		return nil
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return &statusError{code, msg}
}

func isEOF(err error) bool {
	var s *statusError
	return errors.As(err, &s) && s.code == fxEOF
}

// attrs reads an ATTRS block.
func attrs(r *reader) Entry {
	var e Entry
	flags := r.u32()
	if flags&0x1 != 0 {
		e.Size = int64(r.u64())
	}
	if flags&0x2 != 0 {
		r.u32()
		r.u32()
	}
	if flags&0x4 != 0 {
		perm := r.u32()
		e.Dir = perm&0o170000 == 0o040000
	}
	if flags&0x8 != 0 {
		r.u32()
		e.Modified = time.Unix(int64(r.u32()), 0).UTC()
	}
	if flags&0x80000000 != 0 {
		n := r.u32()
		for i := uint32(0); i < n && r.err == nil; i++ {
			r.str()
			r.str()
		}
	}
	return e
}

// ---------------------------------------------------------------- operations

func (f *sftpFS) realpath(p string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	typ, r, err := f.call(ctx, fxRealpath, buf(nil).str(p))
	if err != nil {
		return "", err
	}
	if typ != fxName || r.u32() < 1 {
		return "", errors.New("unexpected answer")
	}
	name := r.str()
	return name, r.err
}

func (f *sftpFS) stat(full string) (Entry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return f.statCtx(ctx, full)
}

func (f *sftpFS) statCtx(ctx context.Context, full string) (Entry, error) {
	typ, r, err := f.call(ctx, fxStat, buf(nil).str(full))
	if err != nil {
		return Entry{}, err
	}
	if typ != fxAttrs {
		return Entry{}, errors.New("unexpected answer")
	}
	e := attrs(r)
	e.Name = path.Base(full)
	return e, r.err
}

func (f *sftpFS) full(p string) string { return path.Join(f.base, p) }

func (f *sftpFS) handle(ctx context.Context, typ byte, body buf) (string, error) {
	rt, r, err := f.call(ctx, typ, body)
	if err != nil {
		return "", err
	}
	if rt != fxHandle {
		return "", errors.New("unexpected answer")
	}
	h := r.str()
	if len(h) > 256 {
		return "", errors.New("unexpected answer")
	}
	return h, r.err
}

func (f *sftpFS) closeHandle(ctx context.Context, h string) error {
	_, _, err := f.call(ctx, fxClose, buf(nil).str(h))
	return err
}

func (f *sftpFS) List(ctx context.Context, dir string) (out []Entry, err error) {
	defer recoverInto(&err)
	if dir, err = Clean(dir); err != nil {
		return nil, err
	}
	h, err := f.handle(ctx, fxOpendir, buf(nil).str(f.full(dir)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.closeHandle(ctx, h) }() // only read from
	for len(out) < MaxList {
		typ, r, err := f.call(ctx, fxReaddir, buf(nil).str(h))
		if isEOF(err) {
			break
		}
		if err != nil {
			return nil, err
		}
		if typ != fxName {
			return nil, errors.New("unexpected answer")
		}
		n := r.u32()
		for i := uint32(0); i < n && r.err == nil && len(out) < MaxList; i++ {
			name := r.str()
			r.str() // long name
			e := attrs(r)
			if name == "." || name == ".." || name == "" || strings.ContainsAny(name, "/\x00") {
				continue
			}
			e.Name = name
			out = append(out, e)
		}
		if r.err != nil {
			return nil, r.err
		}
	}
	return sortEntries(out), nil
}

func (f *sftpFS) Stat(ctx context.Context, p string) (e Entry, err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil {
		return Entry{}, err
	}
	return f.statCtx(ctx, f.full(p))
}

func (f *sftpFS) Read(ctx context.Context, p string, max int64) (data []byte, err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil || p == "" {
		return nil, errors.New("that isn't a file's path")
	}
	e, err := f.statCtx(ctx, f.full(p))
	if err != nil {
		return nil, err
	}
	if e.Dir {
		return nil, errors.New("that's a folder")
	}
	if e.Size > max {
		return nil, ErrTooBig
	}
	h, err := f.handle(ctx, fxOpen, buf(nil).str(f.full(p)).u32(openRead).u32(0))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.closeHandle(ctx, h) }() // only read from
	var off uint64
	for {
		typ, r, err := f.call(ctx, fxRead, buf(nil).str(h).u64(off).u32(chunk))
		if isEOF(err) {
			break
		}
		if err != nil {
			return nil, err
		}
		if typ != fxData {
			return nil, errors.New("unexpected answer")
		}
		d := r.str()
		if r.err != nil {
			return nil, r.err
		}
		if len(d) == 0 {
			break
		}
		data = append(data, d...)
		off += uint64(len(d))
		if int64(len(data)) > max {
			return nil, ErrTooBig
		}
	}
	return data, nil
}

func (f *sftpFS) Write(ctx context.Context, p string, data []byte) (err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil || p == "" {
		return errors.New("that isn't a file's path")
	}
	h, err := f.handle(ctx, fxOpen, buf(nil).str(f.full(p)).u32(openWrite|openCreat|openTrunc).u32(0x4).u32(0o644))
	if err != nil {
		return err
	}
	for off := 0; off < len(data); off += chunk {
		end := min(off+chunk, len(data))
		if _, _, err := f.call(ctx, fxWrite, buf(nil).str(h).u64(uint64(off)).str(string(data[off:end]))); err != nil {
			_ = f.closeHandle(ctx, h) // the write's error is the one to report
			return err
		}
	}
	return f.closeHandle(ctx, h)
}

func (f *sftpFS) Mkdir(ctx context.Context, p string) (err error) {
	defer recoverInto(&err)
	if p, err = Clean(p); err != nil || p == "" {
		return errors.New("that isn't a folder's path")
	}
	cur := ""
	for _, part := range strings.Split(p, "/") {
		cur = path.Join(cur, part)
		if e, err := f.statCtx(ctx, f.full(cur)); err == nil {
			if !e.Dir {
				return fmt.Errorf("%s is a file", cur)
			}
			continue
		}
		if _, _, err := f.call(ctx, fxMkdir, buf(nil).str(f.full(cur)).u32(0x4).u32(0o755)); err != nil {
			return err
		}
	}
	return nil
}

func (f *sftpFS) Close() error {
	if f.sess != nil {
		f.sess.Close()
	}
	if f.conn != nil {
		return f.conn.Close()
	}
	return nil
}
