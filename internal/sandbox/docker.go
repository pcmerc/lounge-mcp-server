// Package sandbox runs code sessions in Docker containers, through the
// Docker Engine API (no docker CLI needed): over its Unix socket, or over
// TCP, preferably with TLS client certificates.
//
// Every container is hardened the same way: all Linux capabilities dropped,
// no-new-privileges, a non-root user, limits on memory, CPU and process
// count, no network unless an admin allows it, a private /tmp, and nothing
// from the host mounted: only the session's own workspace volume. An admin
// can also pick a stronger runtime such as gVisor (runsc).
package sandbox

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Labels on everything this package creates.
const (
	LabelSession = "lounge.code.session"
	LabelManaged = "lounge.managed"
)

// Client talks to one Docker Engine.
type Client struct {
	http *http.Client
	base string // http://docker for a socket, or https://host:port
}

// Dial makes a client for endpoint: unix:///var/run/docker.sock (the
// default), or tcp://host:2376. tlsDir, for TCP, holds ca.pem, cert.pem and
// key.pem (as `docker context` uses); without it TCP is unencrypted.
func Dial(endpoint, tlsDir string) (*Client, error) {
	if endpoint == "" {
		endpoint = "unix:///var/run/docker.sock"
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("docker address: %w", err)
	}
	tr := &http.Transport{MaxIdleConns: 8, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 0}
	c := &Client{http: &http.Client{Transport: tr}}
	switch u.Scheme {
	case "unix":
		sock := u.Path
		if sock == "" {
			return nil, errors.New("docker address: unix:// needs a socket path")
		}
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
		c.base = "http://docker"
	case "tcp", "http", "https":
		if u.Host == "" {
			return nil, errors.New("docker address: tcp:// needs host:port")
		}
		if tlsDir != "" {
			cfg, err := loadTLS(tlsDir, u.Hostname())
			if err != nil {
				return nil, err
			}
			tr.TLSClientConfig = cfg
			c.base = "https://" + u.Host
		} else if u.Scheme == "https" {
			tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
			c.base = "https://" + u.Host
		} else {
			c.base = "http://" + u.Host
		}
	default:
		return nil, fmt.Errorf("docker address must start with unix:// or tcp://, not %q", u.Scheme)
	}
	return c, nil
}

func loadTLS(dir, host string) (*tls.Config, error) {
	ca, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, fmt.Errorf("docker TLS: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("docker TLS: ca.pem has no certificates")
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		return nil, fmt.Errorf("docker TLS: %w", err)
	}
	return &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cert}, ServerName: host, MinVersion: tls.VersionTLS12}, nil
}

// APIError is a refusal from Docker.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("docker: %s (HTTP %d)", e.Message, e.Status) }

// NotFound reports whether err is Docker saying something doesn't exist.
func NotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

func (c *Client) do(ctx context.Context, method, p string, q url.Values, body any, out any) error {
	resp, err := c.send(ctx, method, p, q, body, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)) // so the connection can be reused
	return nil
}

// send makes a request; body is JSON, or an io.Reader sent as-is with ctype.
func (c *Client) send(ctx context.Context, method, p string, q url.Values, body any, ctype string) (*http.Response, error) {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case io.Reader:
		rd = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(data)
		ctype = "application/json"
	}
	u := c.base + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("can't reach Docker: %w", err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		var m struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &m) != nil || m.Message == "" {
			m.Message = strings.TrimSpace(string(data))
		}
		return nil, &APIError{Status: resp.StatusCode, Message: m.Message}
	}
	return resp, nil
}

// Info is what "Check Docker" shows.
type Info struct {
	Version    string   `json:"version"`
	APIVersion string   `json:"api_version"`
	OS         string   `json:"os"`
	Arch       string   `json:"arch"`
	Runtimes   []string `json:"runtimes"`
}

// Ping checks the connection.
func (c *Client) Ping(ctx context.Context) (Info, error) {
	var v struct {
		Version, ApiVersion, Os, Arch string
	}
	if err := c.do(ctx, "GET", "/version", nil, nil, &v); err != nil {
		return Info{}, err
	}
	info := Info{Version: v.Version, APIVersion: v.ApiVersion, OS: v.Os, Arch: v.Arch}
	var sys struct {
		Runtimes map[string]any
	}
	if c.do(ctx, "GET", "/info", nil, nil, &sys) == nil {
		for name := range sys.Runtimes {
			info.Runtimes = append(info.Runtimes, name)
		}
	}
	return info, nil
}

// HasImage reports whether the image is already there.
func (c *Client) HasImage(ctx context.Context, image string) (bool, error) {
	err := c.do(ctx, "GET", "/images/"+url.PathEscape(image)+"/json", nil, nil, nil)
	if NotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// PullImage downloads an image (Docker streams progress; an error can come
// at the end of the stream).
func (c *Client) PullImage(ctx context.Context, image string) error {
	name, tag := image, "latest"
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		name, tag = image[:i], image[i+1:]
	}
	if i := strings.Index(name, "@"); i >= 0 { // a digest
		name, tag = image, ""
	}
	q := url.Values{"fromImage": {name}}
	if tag != "" {
		q.Set("tag", tag)
	}
	resp, err := c.send(ctx, "POST", "/images/create", q, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct {
			Error string `json:"error"`
		}
		if err := dec.Decode(&m); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if m.Error != "" {
			return &APIError{Status: 500, Message: m.Error}
		}
	}
}

// Limits for a session's container.
type Limits struct {
	MemoryMB int
	CPUs     float64
	Pids     int
}

// Spec describes a session's container.
type Spec struct {
	Name    string // container name
	Image   string
	User    string // "1000:1000"
	Volume  string // the workspace volume, mounted at /workspace ("" = none: a throwaway container)
	WorkDir string // default /workspace (/tmp without a volume)
	Network string // "none", "bridge" or a network's name
	Runtime string // "" (runc) or e.g. "runsc"
	Limits  Limits
	Labels  map[string]string
	Env     []string
}

// Workspace is where the session's files live in the container.
const Workspace = "/workspace"

// CreateVolume makes the workspace volume and gives it to the session's
// user (a fresh volume belongs to root), using a short-lived helper
// container that may only change ownership.
func (c *Client) CreateVolume(ctx context.Context, name, image, user string, labels map[string]string) error {
	if err := c.do(ctx, "POST", "/volumes/create", nil, map[string]any{"Name": name, "Labels": labels}, nil); err != nil {
		return err
	}
	if user == "" || strings.HasPrefix(user, "0") || user == "root" {
		return nil
	}
	helper := Spec{Name: name + "-init", Image: image, User: "0:0", Volume: name, Network: "none", Labels: labels,
		Limits: Limits{MemoryMB: 64, CPUs: 0.5, Pids: 32}}
	id, err := c.create(ctx, helper, []string{"chown", user, Workspace}, []string{"CHOWN"})
	if err != nil {
		return err
	}
	// Named <volume>-init, so one left behind is removed with the volume.
	defer func() { _ = c.Remove(context.WithoutCancel(ctx), id) }()
	if err := c.Start(ctx, id); err != nil {
		return err
	}
	var w struct {
		StatusCode int
		Error      *struct{ Message string }
	}
	if err := c.do(ctx, "POST", "/containers/"+id+"/wait", nil, nil, &w); err != nil {
		return err
	}
	if w.StatusCode != 0 {
		return fmt.Errorf("couldn't prepare the workspace for user %s (chown exited %d)", user, w.StatusCode)
	}
	return nil
}

// RemoveVolume deletes a workspace for good.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	err := c.do(ctx, "DELETE", "/volumes/"+url.PathEscape(name), url.Values{"force": {"1"}}, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

// Create makes a session's container. It idles (sleep) so commands can be
// run in it one at a time.
func (c *Client) Create(ctx context.Context, s Spec) (string, error) {
	return c.create(ctx, s, []string{"sleep", "infinity"}, nil)
}

func (c *Client) create(ctx context.Context, s Spec, cmd, capAdd []string) (string, error) {
	limits := s.Limits
	if limits.MemoryMB <= 0 {
		limits.MemoryMB = 2048
	}
	if limits.CPUs <= 0 {
		limits.CPUs = 2
	}
	if limits.Pids <= 0 {
		limits.Pids = 512
	}
	network := s.Network
	if network == "" {
		network = "none"
	}
	var binds []string
	workDir := s.WorkDir
	if s.Volume != "" {
		binds = []string{s.Volume + ":" + Workspace + ":nocopy"} // keep the volume's own ownership
		if workDir == "" {
			workDir = Workspace
		}
	} else if workDir == "" {
		workDir = "/tmp"
	}
	host := map[string]any{
		"Binds":          binds,
		"NetworkMode":    network,
		"CapDrop":        []string{"ALL"},
		"CapAdd":         capAdd,
		"SecurityOpt":    []string{"no-new-privileges:true"},
		"Privileged":     false,
		"Memory":         int64(limits.MemoryMB) << 20,
		"MemorySwap":     int64(limits.MemoryMB) << 20, // no swap beyond the limit
		"NanoCpus":       int64(limits.CPUs * 1e9),
		"PidsLimit":      limits.Pids,
		"Tmpfs":          map[string]string{"/tmp": "rw,nosuid,nodev,size=512m,mode=1777"},
		"ReadonlyRootfs": false,
		"Init":           true, // reaps zombies, passes signals
		"IpcMode":        "private",
		"LogConfig":      map[string]any{"Type": "none"},
	}
	if s.Runtime != "" {
		host["Runtime"] = s.Runtime
	}
	body := map[string]any{
		"Image": s.Image, "Cmd": cmd, "User": s.User, "WorkingDir": workDir, "Env": s.Env,
		"Labels": s.Labels, "Tty": false, "OpenStdin": false, "NetworkDisabled": network == "none",
		"HostConfig": host,
	}
	q := url.Values{}
	if s.Name != "" {
		q.Set("name", s.Name)
	}
	var out struct {
		Id string
	}
	if err := c.do(ctx, "POST", "/containers/create", q, body, &out); err != nil {
		return "", err
	}
	return out.Id, nil
}

// Start starts a container (no-op if it's running).
func (c *Client) Start(ctx context.Context, id string) error {
	err := c.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/start", nil, nil, nil)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotModified {
		return nil
	}
	return err
}

// Stop stops a container, keeping it and its workspace.
func (c *Client) Stop(ctx context.Context, id string) error {
	err := c.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/stop", url.Values{"t": {"5"}}, nil, nil)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotModified {
		return nil
	}
	return err
}

// Remove deletes a container (stopping it first).
func (c *Client) Remove(ctx context.Context, id string) error {
	err := c.do(ctx, "DELETE", "/containers/"+url.PathEscape(id), url.Values{"force": {"1"}}, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

// Running reports whether a container exists and is running.
func (c *Client) Running(ctx context.Context, id string) (exists, running bool, err error) {
	var st struct {
		State struct{ Running bool }
	}
	err = c.do(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil, nil, &st)
	if NotFound(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, st.State.Running, nil
}

// Managed lists the containers this package made (label lounge.managed).
func (c *Client) Managed(ctx context.Context) (map[string]bool, error) {
	var list []struct {
		Id     string
		State  string
		Labels map[string]string
	}
	f, _ := json.Marshal(map[string][]string{"label": {LabelManaged + "=1"}})
	if err := c.do(ctx, "GET", "/containers/json", url.Values{"all": {"1"}, "filters": {string(f)}}, nil, &list); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, x := range list {
		out[x.Id] = x.State == "running"
	}
	return out, nil
}

// ExecSpec is one command.
type ExecSpec struct {
	Cmd     []string
	Env     []string // only for this command
	User    string
	WorkDir string
	Timeout time.Duration // killed after this (0 = no limit beyond ctx)
	Limit   int           // bytes of output kept (head and tail); default 64 KB
}

// ExecResult is how a command went.
type ExecResult struct {
	Output    string        `json:"output"` // stdout and stderr, interleaved as they came
	Truncated bool          `json:"truncated,omitempty"`
	ExitCode  int           `json:"exit_code"`
	TimedOut  bool          `json:"timed_out,omitempty"`
	Duration  time.Duration `json:"-"`
}

// timeoutWrap runs the command under coreutils `timeout` when the image has
// it, so a runaway command is killed inside the container; otherwise the
// stream is cut at the deadline.
const timeoutWrap = `if command -v timeout >/dev/null 2>&1; then exec timeout -s KILL "$LOUNGE_TIMEOUT" "$@"; else exec "$@"; fi`

// Exec runs a command in a running container and waits for it.
func (c *Client) Exec(ctx context.Context, id string, x ExecSpec) (ExecResult, error) {
	start := time.Now()
	cmd := x.Cmd
	env := x.Env
	if x.Timeout > 0 {
		secs := int(x.Timeout / time.Second)
		if secs < 1 {
			secs = 1
		}
		cmd = append([]string{"sh", "-c", timeoutWrap, "sh"}, x.Cmd...)
		env = append(append([]string{}, env...), "LOUNGE_TIMEOUT="+strconv.Itoa(secs))
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, x.Timeout+5*time.Second)
		defer cancel()
	}
	var created struct{ Id string }
	body := map[string]any{"AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": cmd, "Env": env}
	if x.User != "" {
		body["User"] = x.User
	}
	if x.WorkDir != "" {
		body["WorkingDir"] = x.WorkDir
	}
	if err := c.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/exec", nil, body, &created); err != nil {
		return ExecResult{}, err
	}
	resp, err := c.send(ctx, "POST", "/exec/"+created.Id+"/start", nil, map[string]any{"Detach": false, "Tty": false}, "")
	if err != nil {
		return ExecResult{}, err
	}
	limit := x.Limit
	if limit <= 0 {
		limit = 64 << 10
	}
	out := newCapped(limit)
	streamErr := demux(resp.Body, out)
	resp.Body.Close()
	res := ExecResult{Output: out.String(), Truncated: out.truncated, Duration: time.Since(start)}
	if ctx.Err() != nil {
		res.TimedOut, res.ExitCode = true, 137
		return res, nil
	}
	if streamErr != nil && !errors.Is(streamErr, io.EOF) {
		return res, fmt.Errorf("reading the command's output: %w", streamErr)
	}
	var st struct {
		ExitCode int
		Running  bool
	}
	if err := c.do(context.WithoutCancel(ctx), "GET", "/exec/"+created.Id+"/json", nil, nil, &st); err == nil {
		res.ExitCode = st.ExitCode
	}
	if x.Timeout > 0 && res.ExitCode == 137 && res.Duration >= x.Timeout {
		res.TimedOut = true
	}
	return res, nil
}

// demux copies Docker's multiplexed stream (8-byte header per frame:
// stream, 0, 0, 0, size) into w, both streams together.
func demux(r io.Reader, w io.Writer) error {
	br := bufio.NewReader(r)
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			if err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		n := binary.BigEndian.Uint32(hdr[4:])
		if _, err := io.CopyN(w, br, int64(n)); err != nil {
			return err
		}
	}
}

// capped keeps the first and last part of a long output.
type capped struct {
	head, tail []byte
	limit      int
	truncated  bool
	dropped    int
}

func newCapped(limit int) *capped { return &capped{limit: limit} }

func (c *capped) Write(p []byte) (int, error) {
	n := len(p)
	headMax := c.limit * 3 / 4
	if room := headMax - len(c.head); room > 0 {
		k := min(room, len(p))
		c.head = append(c.head, p[:k]...)
		p = p[k:]
	}
	if len(p) > 0 {
		c.tail = append(c.tail, p...)
		tailMax := c.limit - headMax
		if len(c.tail) > tailMax {
			cut := len(c.tail) - tailMax
			c.dropped += cut
			c.tail = append(c.tail[:0], c.tail[cut:]...)
			c.truncated = true
		}
	}
	return n, nil
}

func (c *capped) String() string {
	if !c.truncated {
		return string(c.head) + string(c.tail)
	}
	return string(c.head) + fmt.Sprintf("\n…[%d bytes not shown]…\n", c.dropped) + string(c.tail)
}

// ---------------------------------------------------------------- files

// MaxFile is the largest file ReadFile returns.
const MaxFile = 2 << 20

// ReadFile reads one file from the container.
func (c *Client) ReadFile(ctx context.Context, id, p string) ([]byte, error) {
	resp, err := c.send(ctx, "GET", "/containers/"+url.PathEscape(id)+"/archive", url.Values{"path": {p}}, nil, "")
	if err != nil {
		if NotFound(err) {
			return nil, fmt.Errorf("%s doesn't exist", p)
		}
		return nil, err
	}
	defer resp.Body.Close()
	tr := tar.NewReader(resp.Body)
	h, err := tr.Next()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", p, err)
	}
	if h.Typeflag == tar.TypeDir {
		return nil, fmt.Errorf("%s is a folder", p)
	}
	if h.Typeflag == tar.TypeSymlink {
		return nil, fmt.Errorf("%s is a link to %s; read that instead", p, h.Linkname)
	}
	if h.Size > MaxFile {
		return nil, fmt.Errorf("%s is too big to read here (%d bytes; the limit is %d)", p, h.Size, MaxFile)
	}
	return io.ReadAll(io.LimitReader(tr, MaxFile))
}

// File is one file to write.
type File struct {
	Path string // relative to dir
	Data []byte
	Mode int64
}

// WriteFiles writes files under dir (creating folders), owned by uid:gid.
func (c *Client) WriteFiles(ctx context.Context, id, dir string, files []File, uid, gid int) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	dirs := map[string]bool{}
	now := time.Now()
	for _, f := range files {
		clean := path.Clean("/" + f.Path)[1:]
		if clean == "" {
			continue
		}
		for d := path.Dir(clean); d != "." && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	for _, d := range sortedDirs(dirs) { // parents first: tar extraction needs them in order
		if err := tw.WriteHeader(&tar.Header{Name: d + "/", Typeflag: tar.TypeDir, Mode: 0o755, Uid: uid, Gid: gid, ModTime: now}); err != nil {
			return err
		}
	}
	for _, f := range files {
		clean := path.Clean("/" + f.Path)[1:]
		if clean == "" {
			continue
		}
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		if err := tw.WriteHeader(&tar.Header{Name: clean, Typeflag: tar.TypeReg, Mode: mode, Size: int64(len(f.Data)), Uid: uid, Gid: gid, ModTime: now}); err != nil {
			return err
		}
		if _, err := tw.Write(f.Data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	resp, err := c.send(ctx, "PUT", "/containers/"+url.PathEscape(id)+"/archive", url.Values{"path": {dir}}, &buf, "application/x-tar")
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func sortedDirs(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for d := range m {
		out = append(out, d)
	}
	// shorter (parent) paths first
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (strings.Count(out[j], "/") < strings.Count(out[j-1], "/") ||
			strings.Count(out[j], "/") == strings.Count(out[j-1], "/") && out[j] < out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Archive streams a folder from the container as a tar file.
func (c *Client) Archive(ctx context.Context, id, p string) (io.ReadCloser, error) {
	resp, err := c.send(ctx, "GET", "/containers/"+url.PathEscape(id)+"/archive", url.Values{"path": {p}}, nil, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}
