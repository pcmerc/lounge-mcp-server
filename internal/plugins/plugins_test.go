package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestParseSource(t *testing.T) {
	ok := map[string]Source{
		"alirezarezvani/claude-skills":                      {Kind: "github", Host: "github.com", Repo: "alirezarezvani/claude-skills"},
		"https://github.com/o/r":                            {Kind: "github", Host: "github.com", Repo: "o/r"},
		"https://github.com/o/r.git":                        {Kind: "github", Host: "github.com", Repo: "o/r"},
		"https://github.com/o/r/tree/v2/engineering/skills": {Kind: "github", Host: "github.com", Repo: "o/r", Ref: "v2", Subdir: "engineering/skills"},
		"https://gitlab.com/group/sub/proj/-/tree/main/x":   {Kind: "gitlab", Host: "gitlab.com", Repo: "group/sub/proj", Ref: "main", Subdir: "x"},
		"https://codeberg.org/o/r/src/branch/main/skills":   {Kind: "gitea", Host: "codeberg.org", Repo: "o/r", Ref: "main", Subdir: "skills"},
		"https://git.example.org/team/skills":               {Kind: "git", Host: "git.example.org", Repo: "team/skills"},
		"https://example.com/downloads/skills-1.2.zip":      {Kind: "zip", Host: "example.com", URL: "https://example.com/downloads/skills-1.2.zip"},
		"https://bitbucket.org/o/r":                         {Kind: "bitbucket", Host: "bitbucket.org", Repo: "o/r"},
	}
	for in, want := range ok {
		got, err := ParseSource(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		got.Input = ""
		if got != want {
			t.Errorf("%s: %+v, want %+v", in, got, want)
		}
	}
	for _, in := range []string{"", "http://github.com/o/r", "git@github.com:o/r.git", "file:///etc", "https://user:pw@github.com/o/r",
		"https://github.com/o", "https://github.com/o/r/tree/main/../../etc", "ssh://github.com/o/r", "https://github.com/o/r/issues"} {
		if _, err := ParseSource(in); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range files {
		f, _ := w.Create(n)
		if _, err := f.Write([]byte(c)); err != nil {
			t.Fatalf("f.Write: %v", err)
		}
	}
	w.Close()
	return b.Bytes()
}

func archiveOf(t *testing.T, files map[string]string, subdir string) *Archive {
	data := zipOf(t, files)
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	a, err := openArchive(zr, subdir)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

const skillMD = "---\nname: ab-test\ndescription: \"Size an A/B test\"\n---\n\n# A/B test\n\nRun scripts/size.py.\n"

func TestReadMarketplace(t *testing.T) {
	a := archiveOf(t, map[string]string{
		"repo-abc/.claude-plugin/marketplace.json": `{"name":"m","plugins":[{"name":"marketing","source":"./marketing","description":"Marketing"},
			{"name":"ext","source":{"source":"github","repo":"x/y"}},{"name":"bad","source":"../outside"}]}`,
		"repo-abc/marketing/.claude-plugin/plugin.json":     `{"name":"marketing","version":"1.2","skills":["./skills"]}`,
		"repo-abc/marketing/skills/ab-test/SKILL.md":        skillMD,
		"repo-abc/marketing/skills/ab-test/scripts/size.py": "print(1)\n",
		"repo-abc/marketing/skills/ab-test/logo.png":        "\x89PNG",
		"repo-abc/marketing/skills/ab-test/assets/sample.c": "int main(void) { return 0; }\n", // text, whatever the extension
		"repo-abc/marketing/skills/ab-test/assets/blob.dat": "\x00\x01\x02",                   // not text
		"repo-abc/marketing/skills/ab-test/.secret":         "x",
		"repo-abc/marketing/commands/launch.md":             "---\ndescription: Plan a launch\n---\nPlan it: $ARGUMENTS\n",
		"repo-abc/marketing/agents/cmo.md":                  "---\nname: cmo\ndescription: A CMO\ntools: [Read, Bash]\n---\nYou are a CMO.\n",
		"repo-abc/marketing/.mcp.json":                      `{"mcpServers":{"docs":{"type":"http","url":"https://mcp.example.com/mcp"},"local":{"command":"npx","args":["thing"],"env":{"TOKEN":"secret"}}}}`,
		"repo-abc/marketing/hooks/hooks.json":               `{}`,
		"repo-abc/.codex/marketing/skills/ab-test/SKILL.md": skillMD, // another tool's mirror: ignored
	}, "")
	cat := Read(a)
	if len(cat.Plugins) != 2 || len(cat.Notes) != 1 {
		t.Fatalf("plugins %+v notes %v", cat.Plugins, cat.Notes)
	}
	p := cat.Plugins[0]
	if p.Name != "marketing" || p.Version != "1.2" || len(p.Skills) != 1 || len(p.Commands) != 1 || len(p.Agents) != 1 || len(p.MCP) != 2 || !p.Hooks {
		t.Fatalf("plugin %+v", p)
	}
	sk := p.Skills[0]
	if sk.Path != "marketing/skills/ab-test" || sk.Files["SKILL.md"] == "" || sk.Files["scripts/size.py"] != "print(1)\n" ||
		len(sk.Scripts) != 1 || sk.Files["assets/sample.c"] == "" || strings.Join(sk.Skipped, ",") != "assets/blob.dat (not text),logo.png (not text)" {
		t.Fatalf("skill %+v", sk)
	}
	if m := p.MCP[1]; m.Name != "local" || m.Transport != "stdio" || len(m.EnvKeys) != 1 {
		t.Fatalf("mcp %+v", m)
	}
	if cat.Plugins[1].External != "x/y" {
		t.Fatalf("external %+v", cat.Plugins[1])
	}
	fm, body := Front(p.Agents[0].Text)
	if fm["name"] != "cmo" || fm["tools"] != "[Read, Bash]" || body != "You are a CMO." {
		t.Fatalf("front %v %q", fm, body)
	}
}

func TestReadFolders(t *testing.T) {
	a := archiveOf(t, map[string]string{
		"x/engineering/one/SKILL.md": skillMD, "x/engineering/two/SKILL.md": skillMD, "x/research/three/SKILL.md": skillMD,
		"x/README.md": "hi",
	}, "")
	cat := Read(a)
	if len(cat.Plugins) != 2 || cat.Plugins[0].Name != "engineering" || len(cat.Plugins[0].Skills) != 2 {
		t.Fatalf("%+v", cat.Plugins)
	}
	// One folder of the repository.
	a = archiveOf(t, map[string]string{"x/engineering/one/SKILL.md": skillMD, "x/research/three/SKILL.md": skillMD}, "research")
	if cat := Read(a); len(cat.Plugins) != 1 || cat.Plugins[0].Skills[0].Path != "three" {
		t.Fatalf("subdir %+v", cat.Plugins)
	}
}

func TestArchiveSafety(t *testing.T) {
	a := archiveOf(t, map[string]string{"r/../../evil/SKILL.md": skillMD, "r//abs": "x", "r/ok/SKILL.md": skillMD, "r/ok/bin.dat": "\x00\x01"}, "")
	for _, n := range a.Names() {
		if strings.Contains(n, "..") || strings.HasPrefix(n, "/") {
			t.Fatalf("unsafe name kept: %q", n)
		}
	}
	if _, err := a.Text("ok/bin.dat"); err == nil {
		t.Fatal("binary read as text")
	}
}

// A fake GitHub over TLS: the commit is resolved, then the zip at that commit.
func TestFetchGitHub(t *testing.T) {
	data := zipOf(t, map[string]string{"r-sha/skills/one/SKILL.md": skillMD})
	sha := strings.Repeat("a", 40)
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch {
		case r.URL.Path == "/repos/o/r/commits/HEAD" && r.Header.Get("Accept") == "application/vnd.github.sha":
			if _, err := w.Write([]byte(sha)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		case r.URL.Path == "/o/r/zip/"+sha:
			if _, err := w.Write(data); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &Fetcher{AllowPrivate: true, TestTransport: srv.Client().Transport.(*http.Transport), Rewrite: func(u string) string {
		u = strings.Replace(u, "https://api.github.com", srv.URL, 1)
		return strings.Replace(u, "https://codeload.github.com", srv.URL, 1)
	}}
	src, _ := ParseSource("o/r")
	commit, err := f.Resolve(context.Background(), &src)
	if err != nil || commit != sha {
		t.Fatalf("resolve %q %v", commit, err)
	}
	a, got, err := f.Download(context.Background(), src, commit, "")
	if err != nil || got != sha {
		t.Fatalf("download %v", err)
	}
	defer a.Close()
	if cat := Read(a); len(cat.Plugins) != 1 || len(cat.Plugins[0].Skills) != 1 {
		t.Fatalf("%+v", cat)
	}
}

// .zip links are pinned by their hash.
func TestFetchZipPinned(t *testing.T) {
	data := zipOf(t, map[string]string{"one/SKILL.md": skillMD})
	sum := sha256.Sum256(data)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write(data); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer srv.Close()
	f := &Fetcher{AllowPrivate: true, TestTransport: srv.Client().Transport.(*http.Transport)}
	src, _ := ParseSource(srv.URL + "/skills.zip")
	a, pin, err := f.Download(context.Background(), src, "", "")
	if err != nil || pin != hex.EncodeToString(sum[:]) {
		t.Fatalf("%q %v", pin, err)
	}
	a.Close()
	if _, _, err := f.Download(context.Background(), src, "", strings.Repeat("0", 64)); err == nil {
		t.Fatal("a changed zip was accepted")
	}
}

// Local-network addresses are refused unless allowed.
func TestFetchRefusesPrivate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write([]byte("x")); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer srv.Close()
	f := &Fetcher{TestTransport: srv.Client().Transport.(*http.Transport)}
	src, _ := ParseSource(srv.URL + "/x.zip")
	if _, _, err := f.Download(context.Background(), src, "", ""); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("loopback allowed: %v", err)
	}
}

// The real repository, when a copy is at hand (LOUNGE_TEST_SKILLS_ZIP).
func TestReadRealRepo(t *testing.T) {
	p := os.Getenv("LOUNGE_TEST_SKILLS_ZIP")
	if p == "" {
		t.Skip("set LOUNGE_TEST_SKILLS_ZIP to a zip of a skills repository")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	a, err := openArchive(zr, "")
	if err != nil {
		t.Fatal(err)
	}
	cat := Read(a)
	skills, cmds, agents, mcp, ext := 0, 0, 0, 0, 0
	for _, p := range cat.Plugins {
		skills += len(p.Skills)
		cmds += len(p.Commands)
		agents += len(p.Agents)
		mcp += len(p.MCP)
		if p.External != "" {
			ext++
		}
	}
	t.Logf("%s: %d plugins, %d skills, %d commands, %d agents, %d MCP, %d external; notes %v", cat.Name, len(cat.Plugins), skills, cmds, agents, mcp, ext, cat.Notes)
}
