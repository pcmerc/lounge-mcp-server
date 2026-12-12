// Package plugins fetches skill and plugin repositories (the layout Claude
// Code uses: a .claude-plugin/marketplace.json listing plugins, each with
// skills/, commands/, agents/ and .mcp.json; or just folders of SKILL.md)
// and reads what they hold. It never runs anything from them: the Lounge
// turns what it reads into skills, bot templates and (switched off) MCP
// connections, and an admin decides what's used.
//
// Security:
//   - HTTPS only, to addresses on the internet: private, loopback,
//     link-local and metadata addresses are refused at connect time (every
//     redirect too), unless an admin allows the local network.
//   - Each install is pinned to a commit (or, for a .zip link, the zip's
//     SHA-256), so what was reviewed is what's installed; updates show what
//     changed before they're applied.
//   - Downloads are capped (size, files, each file's size), read from a
//     temporary file that's removed afterwards, and only text files are
//     kept. Links, paths that climb out (..), and absolute paths are skipped.
package plugins

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Source is where a repository is.
type Source struct {
	Input  string `json:"input"`            // as given
	Kind   string `json:"kind"`             // github, gitlab, gitea, bitbucket, git (a host to ask), zip
	Host   string `json:"host"`             // e.g. github.com
	Repo   string `json:"repo,omitempty"`   // owner/name (GitLab: group/sub/name)
	Ref    string `json:"ref,omitempty"`    // branch, tag or commit ("" = the default branch)
	Subdir string `json:"subdir,omitempty"` // a folder inside the repository
	URL    string `json:"url,omitempty"`    // for a .zip link
}

// Label is how a source is shown.
func (s Source) Label() string {
	if s.Kind == "zip" {
		return s.URL
	}
	l := s.Host + "/" + s.Repo
	if s.Ref != "" {
		l += "@" + s.Ref
	}
	if s.Subdir != "" {
		l += "/" + s.Subdir
	}
	return l
}

var (
	shortRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	segRe   = regexp.MustCompile(`^[A-Za-z0-9_.~-]+$`)
	refRe   = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,200}$`)
)

var knownHosts = map[string]string{"github.com": "github", "gitlab.com": "gitlab", "codeberg.org": "gitea", "bitbucket.org": "bitbucket"}

// ParseSource reads "owner/repo", a repository's web address (with
// /tree/<ref>/<folder> and the like), or an https link to a .zip.
func ParseSource(raw string) (Source, error) {
	in := strings.TrimSpace(raw)
	src := Source{Input: in}
	if in == "" || len(in) > 500 {
		return src, errors.New("give a repository (owner/name, or its https address) or an https link to a .zip")
	}
	if shortRe.MatchString(in) && !strings.HasSuffix(in, ".zip") {
		src.Kind, src.Host, src.Repo = "github", "github.com", strings.TrimSuffix(in, ".git")
		return src, nil
	}
	u, err := url.Parse(in)
	if err != nil || u.Host == "" {
		return src, errors.New("that isn't a repository address or a .zip link")
	}
	if u.Scheme != "https" {
		return src, errors.New("only https addresses (no http, ssh or file)")
	}
	if u.User != nil {
		return src, errors.New("leave names and passwords out of the address")
	}
	src.Host = strings.ToLower(u.Host)
	if strings.HasSuffix(strings.ToLower(u.Path), ".zip") {
		u.Fragment = ""
		src.Kind, src.URL = "zip", u.String()
		return src, nil
	}
	parts := []string{}
	for _, p := range strings.Split(strings.Trim(u.Path, "/"), "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) < 2 {
		return src, errors.New("that address doesn't name a repository (it needs an owner and a name)")
	}
	kind := knownHosts[strings.TrimPrefix(src.Host, "www.")]
	if kind == "" {
		kind = "git" // asked at fetch time: GitLab or Gitea/Forgejo
	}
	src.Kind = kind
	// Where the repository's own path ends and "tree/<ref>/<folder>" starts.
	repo, rest := parts, []string(nil)
	for i, p := range parts {
		if i >= 2 && (p == "-" || p == "tree" || p == "src" || p == "blob") {
			repo, rest = parts[:i], parts[i:]
			break
		}
	}
	if kind == "github" || kind == "bitbucket" || kind == "gitea" {
		if len(repo) > 2 {
			repo, rest = parts[:2], parts[2:]
		}
	}
	for _, p := range repo {
		if !segRe.MatchString(p) || p == "." || p == ".." {
			return src, fmt.Errorf("%q isn't a usable repository name", p)
		}
	}
	src.Repo = strings.TrimSuffix(strings.Join(repo, "/"), ".git")
	if len(rest) > 0 && rest[0] == "-" {
		rest = rest[1:]
	}
	if len(rest) > 0 {
		switch rest[0] {
		case "tree", "src", "blob":
			rest = rest[1:]
			if len(rest) > 0 && (rest[0] == "branch" || rest[0] == "tag" || rest[0] == "commit") { // Gitea's /src/branch/<ref>
				rest = rest[1:]
			}
			if len(rest) > 0 {
				src.Ref, rest = rest[0], rest[1:]
			}
		default:
			if src.Kind == "github" {
				return src, fmt.Errorf("that's a page of the repository, not the repository: give %s/%s", "https://github.com", src.Repo)
			}
		}
	}
	if src.Ref != "" && !refRe.MatchString(src.Ref) {
		return src, errors.New("that branch or tag name has characters it can't have")
	}
	if len(rest) > 0 {
		sub := path.Clean(strings.Join(rest, "/"))
		if sub == "." || strings.HasPrefix(sub, "..") || path.IsAbs(sub) {
			return src, errors.New("that folder isn't inside the repository")
		}
		src.Subdir = sub
	}
	return src, nil
}
