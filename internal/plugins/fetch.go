package plugins

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpserver/internal/netproxy"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	MaxDownload = 200 << 20 // a repository's zip
	maxAPIBody  = 1 << 20
)

// Fetcher downloads repositories.
type Fetcher struct {
	// AllowPrivate lets an admin install from servers on the local network
	// (a self-hosted Gitea, say). Off: only addresses on the internet.
	AllowPrivate bool
	// Rewrite, for tests only, sends requests elsewhere.
	Rewrite func(u string) string
	client  *http.Client
	// TLS, for tests only: the test server's client transport settings.
	TestTransport *http.Transport
}

var errPrivate = errors.New("that address is on a private network (an admin can allow the local network in the plugin settings)")

func blockedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, p := range []string{"100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "64:ff9b::/96", "fd00:ec2::254/128"} {
		if netip.MustParsePrefix(p).Contains(ip) {
			return true
		}
	}
	return false
}

// alwaysBlocked: never, local network or not (cloud metadata).
func alwaysBlocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() || ip == netip.MustParseAddr("100.100.100.200") ||
		netip.MustParsePrefix("fd00:ec2::254/128").Contains(ip)
}

func (f *Fetcher) http() *http.Client {
	if f.client != nil {
		return f.client
	}
	// Through the outbound proxy when there is one (netproxy), with the
	// destination's addresses checked either way.
	g := netproxy.Guard{Timeout: 15 * time.Second, Check: func(ip netip.Addr) error {
		if alwaysBlocked(ip) || (!f.AllowPrivate && blockedIP(ip)) {
			return errPrivate
		}
		return nil
	}}
	tr := &http.Transport{
		Proxy:                  g.Proxy,
		DialContext:            g.Dial,
		TLSHandshakeTimeout:    15 * time.Second,
		ResponseHeaderTimeout:  60 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		ForceAttemptHTTP2:      true,
	}
	if f.TestTransport != nil {
		tr.TLSClientConfig = f.TestTransport.TLSClientConfig
	}
	f.client = &http.Client{Transport: tr, Timeout: 5 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" {
			return errors.New("redirected to an address that isn't https")
		}
		return nil
	}}
	return f.client
}

func (f *Fetcher) get(ctx context.Context, u string, accept string) (*http.Response, error) {
	if f.Rewrite != nil {
		u = f.Rewrite(u)
	} else if !strings.HasPrefix(u, "https://") {
		return nil, errors.New("only https addresses")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mcp-server-lounge (plugin installer)")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := f.http().Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) && errors.Is(ue.Err, errPrivate) {
			return nil, errPrivate
		}
		if strings.Contains(err.Error(), errPrivate.Error()) {
			return nil, errPrivate
		}
		return nil, fmt.Errorf("couldn't reach %s: %w", hostOf(u), err)
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		switch resp.StatusCode {
		case 404:
			return nil, fmt.Errorf("%s says there's nothing there (404): check the address, and that the repository is public", hostOf(u))
		case 401, 403:
			return nil, fmt.Errorf("%s refused (%d): the repository may be private, or its rate limit was reached", hostOf(u), resp.StatusCode)
		}
		return nil, fmt.Errorf("%s answered %s", hostOf(u), resp.Status)
	}
	return resp, nil
}

func hostOf(u string) string {
	if p, err := url.Parse(u); err == nil && p.Host != "" {
		return p.Host
	}
	return "the server"
}

func (f *Fetcher) getJSON(ctx context.Context, u string, out any) error {
	resp, err := f.get(ctx, u, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, maxAPIBody)).Decode(out)
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// Resolve finds the commit a source points at now (for a .zip link: "" —
// the zip's own hash pins it once downloaded).
func (f *Fetcher) Resolve(ctx context.Context, src *Source) (string, error) {
	esc := url.PathEscape
	switch src.Kind {
	case "zip":
		return "", nil
	case "github":
		ref := src.Ref
		if ref == "" {
			ref = "HEAD"
		}
		resp, err := f.get(ctx, "https://api.github.com/repos/"+src.Repo+"/commits/"+esc(ref), "application/vnd.github.sha")
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		sha := strings.TrimSpace(string(b))
		if !shaRe.MatchString(sha) {
			return "", errors.New("GitHub didn't say which commit that is")
		}
		return sha, nil
	case "gitlab":
		return f.gitlabCommit(ctx, src)
	case "gitea":
		return f.giteaCommit(ctx, src)
	case "bitbucket":
		ref := src.Ref
		if ref == "" {
			var repo struct {
				MainBranch struct{ Name string } `json:"mainbranch"`
			}
			if err := f.getJSON(ctx, "https://api.bitbucket.org/2.0/repositories/"+src.Repo, &repo); err != nil {
				return "", err
			}
			ref = repo.MainBranch.Name
		}
		var c struct{ Hash string }
		if err := f.getJSON(ctx, "https://api.bitbucket.org/2.0/repositories/"+src.Repo+"/commit/"+esc(ref), &c); err != nil {
			return "", err
		}
		if !shaRe.MatchString(c.Hash) {
			return "", errors.New("Bitbucket didn't say which commit that is") //nolint:staticcheck // ST1005: a name
		}
		return c.Hash, nil
	case "git": // which kind of host is it?
		if sha, err := f.gitlabCommit(ctx, src); err == nil {
			src.Kind = "gitlab"
			return sha, nil
		} else if errors.Is(err, errPrivate) {
			return "", err
		}
		if sha, err := f.giteaCommit(ctx, src); err == nil {
			src.Kind = "gitea"
			return sha, nil
		}
		return "", fmt.Errorf("couldn't tell what kind of Git host %s is (GitHub, GitLab, Gitea/Forgejo and Bitbucket are known): give the repository's .zip download link instead", src.Host)
	}
	return "", fmt.Errorf("unknown source kind %q", src.Kind)
}

func (f *Fetcher) gitlabCommit(ctx context.Context, src *Source) (string, error) {
	base := "https://" + src.Host + "/api/v4/projects/" + url.PathEscape(src.Repo)
	ref := src.Ref
	if ref == "" {
		var p struct {
			DefaultBranch string `json:"default_branch"`
		}
		if err := f.getJSON(ctx, base, &p); err != nil {
			return "", err
		}
		if ref = p.DefaultBranch; ref == "" {
			return "", errors.New("that GitLab project has no default branch")
		}
	}
	var c struct{ ID string }
	if err := f.getJSON(ctx, base+"/repository/commits/"+url.PathEscape(ref), &c); err != nil {
		return "", err
	}
	if !shaRe.MatchString(c.ID) {
		return "", errors.New("GitLab didn't say which commit that is")
	}
	return c.ID, nil
}

func (f *Fetcher) giteaCommit(ctx context.Context, src *Source) (string, error) {
	base := "https://" + src.Host + "/api/v1/repos/" + src.Repo
	ref := src.Ref
	if ref == "" {
		var p struct {
			DefaultBranch string `json:"default_branch"`
		}
		if err := f.getJSON(ctx, base, &p); err != nil {
			return "", err
		}
		ref = p.DefaultBranch
	}
	var cs []struct{ SHA string }
	if err := f.getJSON(ctx, base+"/commits?limit=1&stat=false&sha="+url.QueryEscape(ref), &cs); err != nil {
		return "", err
	}
	if len(cs) == 0 || !shaRe.MatchString(cs[0].SHA) {
		return "", errors.New("the server didn't say which commit that is")
	}
	return cs[0].SHA, nil
}

func archiveURL(src Source, commit string) string {
	switch src.Kind {
	case "github":
		return "https://codeload.github.com/" + src.Repo + "/zip/" + commit
	case "gitlab":
		return "https://" + src.Host + "/api/v4/projects/" + url.PathEscape(src.Repo) + "/repository/archive.zip?sha=" + commit
	case "gitea":
		return "https://" + src.Host + "/" + src.Repo + "/archive/" + commit + ".zip"
	case "bitbucket":
		return "https://bitbucket.org/" + src.Repo + "/get/" + commit + ".zip"
	}
	return src.URL
}

// Download fetches the source at a commit (from Resolve) into a temporary
// file and opens it. For a .zip link, pin (if set) must match its SHA-256.
// Close the archive when done: that removes the file.
func (f *Fetcher) Download(ctx context.Context, src Source, commit, pin string) (*Archive, string, error) {
	resp, err := f.get(ctx, archiveURL(src, commit), "")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.ContentLength > MaxDownload {
		return nil, "", fmt.Errorf("that repository is %d MB as a zip; the limit is %d MB", resp.ContentLength>>20, MaxDownload>>20)
	}
	tmp, err := os.CreateTemp("", "lounge-plugin-*.zip")
	if err != nil {
		return nil, "", err
	}
	cleanup := func() { tmp.Close(); os.Remove(tmp.Name()) }
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, MaxDownload+1))
	if err != nil {
		cleanup()
		return nil, "", fmt.Errorf("download cut short: %w", err)
	}
	if n > MaxDownload {
		cleanup()
		return nil, "", fmt.Errorf("that repository is over %d MB as a zip", MaxDownload>>20)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if src.Kind == "zip" {
		if pin != "" && pin != sum {
			cleanup()
			return nil, "", errors.New("the zip at that link changed since it was looked at; look again")
		}
		commit = sum
	}
	zr, err := zip.NewReader(tmp, n)
	if err != nil {
		cleanup()
		return nil, "", errors.New("the download isn't a zip file")
	}
	a, err := openArchive(zr, src.Subdir)
	if err != nil {
		cleanup()
		return nil, "", err
	}
	a.close = cleanup
	return a, commit, nil
}
