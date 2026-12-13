package main

import (
	_ "embed"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
)

// Versions come from git tags (vX.Y.Z), which the release workflow
// (.github/workflows/release.yml) adds for every merge to main. go build in
// a git checkout records the tag in the binary, so there's nothing to edit
// by hand. The Dockerfile passes git describe's answer instead, and without
// git (a source download) build with
//
//	go build -ldflags "-X main.versionOverride=0.70.0" ./cmd/mcp-server
//
// or, with Docker, --build-arg LOUNGE_VERSION=0.70.0.
//
// A source download from GitHub (its zip or tarball) has no .git, but
// git archive fills in archive-version.txt (export-subst in .gitattributes)
// with the version tag and commit, so it knows its version too.
var versionOverride string

//go:embed archive-version.txt
var archiveVersion string

func stampVersion() string {
	if versionOverride != "" {
		return formatDescribe(versionOverride)
	}
	v := "dev"
	if info, ok := debug.ReadBuildInfo(); ok {
		var rev string
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				rev = s.Value
			}
		}
		v = formatVersion(info.Main.Version, rev)
	}
	if v == "dev" { // no git: a source download, if GitHub made it
		if a := fromArchive(archiveVersion); a != "" {
			return a
		}
	}
	return v
}

var (
	archiveTagRe    = regexp.MustCompile(`^v\d+\.\d+\.\d+(-\d+-g[0-9a-f]{7,40})?$`)
	archiveCommitRe = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// fromArchive reads archive-version.txt as git archive filled it in: the
// tag (git describe), then the commit. In a checkout it still holds its
// placeholders, and then (or for anything unexpected) it says nothing.
func fromArchive(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\r\n "), "\n")
	if len(lines) != 2 {
		return ""
	}
	tag, commit := strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
	if archiveTagRe.MatchString(tag) {
		return formatDescribe(tag)
	}
	if archiveCommitRe.MatchString(commit) {
		return "dev+" + commit[:7]
	}
	return ""
}

// pseudoRe matches Go's pseudo-versions, which a build of a commit after the
// latest tag gets: v0.69.3-0.20261212090517-58ce08b103f7 follows v0.69.2.
// With no tag in reach (a shallow clone) it's v0.0.0-20261212090517-….
var pseudoRe = regexp.MustCompile(`^v(\d+\.\d+\.\d+)-(?:(?:[0-9A-Za-z.-]+\.)?0\.)?\d{14}-([0-9a-f]{12})(\+dirty)?$`)

// formatVersion turns what go build recorded into what people see:
//
//	v0.69.2                       → 0.69.2
//	v0.69.2+dirty                 → 0.69.2+dirty (uncommitted changes)
//	v0.69.3-0.2026…-58ce08b103f7  → 0.69.3-dev+58ce08b (on its way to 0.69.3)
//	(devel), no git               → dev, or dev+58ce08b with a revision
func formatVersion(mod, rev string) string {
	if m := pseudoRe.FindStringSubmatch(mod); m != nil {
		v := m[1] + "-dev+" + m[2][:7]
		if m[1] == "0.0.0" { // no tag in reach
			v = "dev+" + m[2][:7]
		}
		if m[3] != "" {
			v += ".dirty"
		}
		return v
	}
	if mod != "" && mod != "(devel)" {
		return strings.TrimPrefix(mod, "v")
	}
	if len(rev) >= 7 {
		return "dev+" + rev[:7]
	}
	return "dev"
}

// describeRe matches git describe for a commit after a tag:
// v0.69.2-3-g58ce08b is 3 commits on from v0.69.2.
var describeRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)-\d+-g([0-9a-f]{7,})$`)

// formatDescribe shows a version given at build time like formatVersion
// shows go build's: v0.69.2 → 0.69.2, v0.69.2-3-g58ce08b → 0.69.3-dev+58ce08b.
func formatDescribe(v string) string {
	m := describeRe.FindStringSubmatch(v)
	if m == nil {
		return strings.TrimPrefix(v, "v")
	}
	patch, _ := strconv.Atoi(m[3])
	return m[1] + "." + m[2] + "." + strconv.Itoa(patch+1) + "-dev+" + m[4][:7]
}
