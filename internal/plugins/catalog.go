package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Catalog is what a repository offers.
type Catalog struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Plugins     []Plugin `json:"plugins"`
	Notes       []string `json:"notes,omitempty"`
}

// Plugin is a bundle: skills, commands, agents, MCP servers.
type Plugin struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Version     string      `json:"version,omitempty"`
	Category    string      `json:"category,omitempty"`
	Path        string      `json:"path"` // its folder in the repository ("" = the top)
	Skills      []SkillDir  `json:"skills"`
	Commands    []Doc       `json:"commands"`
	Agents      []Doc       `json:"agents"`
	MCP         []MCPServer `json:"mcp"`
	Hooks       bool        `json:"hooks,omitempty"`    // it has hooks (not used: they're Claude Code's)
	External    string      `json:"external,omitempty"` // lives in another repository: install that one
}

// SkillDir is a skill's folder: SKILL.md and the text files beside it.
type SkillDir struct {
	Path    string            `json:"path"`
	Files   map[string]string `json:"-"` // relative path → text, SKILL.md included
	Scripts []string          `json:"scripts,omitempty"`
	Skipped []string          `json:"skipped,omitempty"` // left out: not text, too big, or over the limits
}

// Doc is a command or an agent: one markdown file.
type Doc struct {
	Path string `json:"path"`
	Text string `json:"-"`
}

// MCPServer is an MCP server a plugin declares.
type MCPServer struct {
	Name      string            `json:"name"`
	Transport string            `json:"transport"` // http, sse, stdio
	URL       string            `json:"url,omitempty"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Headers   map[string]string `json:"-"`
	EnvKeys   []string          `json:"env_keys,omitempty"` // names only: values are never kept
}

const (
	MaxSkillFiles   = 150
	MaxSkillText    = 4 << 20 // all of a skill's files together
	maxPlugins      = 500
	maxDocsPerKind  = 300
	maxSkillsPerPlg = 500
	maxSearchDepth  = 6
)

// BinaryExt is left out without reading (everything else is kept if it
// turns out to be text).
var BinaryExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true, ".bmp": true,
	".pdf": true, ".zip": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true, ".7z": true, ".tar": true, ".jar": true,
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true, ".o": true, ".a": true, ".class": true, ".pyc": true, ".whl": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true, ".mp3": true, ".mp4": true, ".mov": true, ".wav": true,
	".ogg": true, ".webm": true, ".docx": true, ".xlsx": true, ".pptx": true, ".sqlite": true, ".db": true, ".psd": true}

// ScriptExt can be run as a skill's scripts.
var ScriptExt = map[string]bool{".py": true, ".sh": true}

// hidden: dot folders (other tools' mirrors, .git, .github) and caches.
func hidden(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(seg, ".") && seg != ".claude-plugin" || seg == "node_modules" || seg == "__pycache__" {
			return true
		}
	}
	return false
}

func within(dir, p string) (string, bool) {
	if dir == "" || dir == "." {
		return p, true
	}
	if strings.HasPrefix(p, dir+"/") {
		return strings.TrimPrefix(p, dir+"/"), true
	}
	return "", false
}

func join(dir, p string) string {
	if dir == "" || dir == "." {
		return path.Clean(p)
	}
	return path.Clean(dir + "/" + p)
}

// relPath resolves a manifest's "./x" inside base; "" if it leaves the repository.
func relPath(base, p string) string {
	p = strings.TrimSpace(p)
	if p == "" || path.IsAbs(p) || strings.Contains(p, "\\") || strings.Contains(p, "${") {
		return ""
	}
	j := join(base, p)
	if j == ".." || strings.HasPrefix(j, "../") {
		return ""
	}
	if j == "." {
		return ""
	}
	return j
}

// strOrList reads a manifest field that may be a string or a list of them.
func strOrList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}

type manifest struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Version     string          `json:"version"`
	Category    string          `json:"category"`
	Source      json.RawMessage `json:"source"`
	Skills      json.RawMessage `json:"skills"`
	Commands    json.RawMessage `json:"commands"`
	Agents      json.RawMessage `json:"agents"`
	MCPServers  json.RawMessage `json:"mcpServers"`
	Hooks       json.RawMessage `json:"hooks"`
}

func (a *Archive) json(p string, out any) bool {
	t, err := a.Text(p)
	return err == nil && json.Unmarshal([]byte(t), out) == nil
}

// Read lists what the repository offers: the plugins its marketplace.json
// lists; or the plugin it is; or, with neither, its SKILL.md folders, one
// plugin per top-level folder.
func Read(a *Archive) Catalog {
	var cat Catalog
	var mk struct {
		Name        string     `json:"name"`
		Description string     `json:"description"`
		Plugins     []manifest `json:"plugins"`
	}
	switch {
	case a.json(".claude-plugin/marketplace.json", &mk) && len(mk.Plugins) > 0:
		cat.Name, cat.Description = mk.Name, mk.Description
		for i, m := range mk.Plugins {
			if i >= maxPlugins {
				cat.Notes = append(cat.Notes, "only the first 500 plugins are listed")
				break
			}
			var src string
			if json.Unmarshal(m.Source, &src) != nil { // {source: github, repo: …}: in another repository
				var ext struct {
					Source, Repo, URL string
				}
				_ = json.Unmarshal(m.Source, &ext) // unreadable: shown as "another repository"
				cat.Plugins = append(cat.Plugins, Plugin{Name: m.Name, Description: m.Description, Version: m.Version, Category: m.Category,
					External: firstNonEmpty(ext.Repo, ext.URL, "another repository")})
				continue
			}
			dir := relPath("", src)
			if src == "./" || src == "." {
				dir = ""
			} else if dir == "" {
				cat.Notes = append(cat.Notes, "skipped "+m.Name+": its folder isn't inside the repository")
				continue
			}
			cat.Plugins = append(cat.Plugins, a.plugin(dir, m))
		}
	case a.Has(".claude-plugin/plugin.json"):
		var m manifest
		a.json(".claude-plugin/plugin.json", &m)
		p := a.plugin("", m)
		cat.Name, cat.Description = p.Name, p.Description
		cat.Plugins = []Plugin{p}
	default:
		groups := map[string][]string{} // top folder → skill folders
		for _, n := range a.names {
			if path.Base(n) != "SKILL.md" || hidden(n) || strings.Count(n, "/") > maxSearchDepth {
				continue
			}
			dir := path.Dir(n)
			top, _, _ := strings.Cut(dir, "/")
			if dir == "." {
				top = ""
			}
			groups[top] = append(groups[top], dir)
		}
		tops := make([]string, 0, len(groups))
		for t := range groups {
			tops = append(tops, t)
		}
		sort.Strings(tops)
		for _, t := range tops {
			p := Plugin{Name: orStr(t, "skills"), Path: t}
			for _, d := range groups[t] {
				if len(p.Skills) < maxSkillsPerPlg {
					p.Skills = append(p.Skills, a.skillDir(d))
				}
			}
			cat.Plugins = append(cat.Plugins, p)
		}
	}
	if a.full {
		cat.Notes = append(cat.Notes, fmt.Sprintf("the repository has over %d MB of text: some files were left out (point at one of its folders instead)", MaxReadText>>20))
	}
	return cat
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// plugin reads a plugin's folder; m is its marketplace entry (may be empty).
func (a *Archive) plugin(dir string, m manifest) Plugin {
	var own manifest // the plugin's own plugin.json
	a.json(join(dir, ".claude-plugin/plugin.json"), &own)
	p := Plugin{Name: firstNonEmpty(m.Name, own.Name, path.Base(orStr(dir, "plugin"))), Description: firstNonEmpty(m.Description, own.Description),
		Version: firstNonEmpty(m.Version, own.Version), Category: m.Category, Path: dir}
	pick := func(field func(manifest) json.RawMessage) []string {
		if v := strOrList(field(m)); v != nil {
			return v
		}
		return strOrList(field(own))
	}
	// Skills: the folders the manifest names (each a skill, or a folder of
	// them), else skills/, else any SKILL.md in the plugin's folder.
	seen := map[string]bool{}
	addSkills := func(root string) {
		for _, n := range a.names {
			rel, ok := within(root, n)
			if !ok || path.Base(n) != "SKILL.md" || hidden(rel) || strings.Count(rel, "/") > maxSearchDepth {
				continue
			}
			d := path.Dir(n)
			if !seen[d] && len(p.Skills) < maxSkillsPerPlg {
				seen[d] = true
				p.Skills = append(p.Skills, a.skillDir(d))
			}
		}
	}
	if paths := pick(func(x manifest) json.RawMessage { return x.Skills }); len(paths) > 0 {
		for _, sp := range paths {
			if r := relPath(dir, sp); r != "" {
				addSkills(r)
			}
		}
	} else if a.anyUnder(join(dir, "skills")) {
		addSkills(join(dir, "skills"))
	} else {
		addSkills(dir)
	}
	// Commands and agents: markdown files in commands/ and agents/ (or what
	// the manifest names).
	docs := func(field func(manifest) json.RawMessage, def string) []Doc {
		roots := []string{join(dir, def)}
		if v := pick(field); len(v) > 0 {
			roots = nil
			for _, r := range v {
				if rp := relPath(dir, r); rp != "" {
					roots = append(roots, rp)
				}
			}
		}
		var out []Doc
		for _, root := range roots {
			for _, n := range a.names {
				rel, ok := within(root, n)
				if (!ok && n != root) || !strings.HasSuffix(n, ".md") || hidden(rel) || strings.Count(rel, "/") > 2 || strings.EqualFold(path.Base(n), "README.md") {
					continue
				}
				if t, err := a.Text(n); err == nil && len(out) < maxDocsPerKind {
					out = append(out, Doc{Path: n, Text: t})
				}
			}
		}
		return out
	}
	p.Commands = docs(func(x manifest) json.RawMessage { return x.Commands }, "commands")
	p.Agents = docs(func(x manifest) json.RawMessage { return x.Agents }, "agents")
	// MCP servers: .mcp.json, or mcpServers in a manifest (inline or a path).
	var mcp map[string]json.RawMessage
	for _, raw := range []json.RawMessage{m.MCPServers, own.MCPServers} {
		if len(raw) == 0 || mcp != nil {
			continue
		}
		if p := strOrList(raw); len(p) == 1 {
			var f struct {
				MCPServers map[string]json.RawMessage `json:"mcpServers"`
			}
			if r := relPath(dir, p[0]); r != "" && a.json(r, &f) {
				mcp = f.MCPServers
			}
		} else {
			_ = json.Unmarshal(raw, &mcp) // unreadable: looked for below
		}
	}
	if mcp == nil {
		var f struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if a.json(join(dir, ".mcp.json"), &f) {
			mcp = f.MCPServers
		}
	}
	names := make([]string, 0, len(mcp))
	for n := range mcp {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		var s struct {
			Type, URL, Command string
			Args               []string
			Env                map[string]string
			Headers            map[string]string
		}
		if json.Unmarshal(mcp[n], &s) != nil {
			continue
		}
		t := strings.ToLower(s.Type)
		switch {
		case t == "http" || t == "streamable-http" || (t == "" && s.URL != "" && s.Command == ""):
			t = "http"
		case t == "sse":
		default:
			t = "stdio"
		}
		srv := MCPServer{Name: n, Transport: t, URL: s.URL, Command: s.Command, Args: s.Args, Headers: s.Headers}
		for k := range s.Env {
			srv.EnvKeys = append(srv.EnvKeys, k)
		}
		sort.Strings(srv.EnvKeys)
		p.MCP = append(p.MCP, srv)
	}
	p.Hooks = len(m.Hooks) > 0 || len(own.Hooks) > 0 || a.Has(join(dir, "hooks/hooks.json"))
	return p
}

func (a *Archive) anyUnder(dir string) bool {
	i := sort.SearchStrings(a.names, dir+"/")
	return i < len(a.names) && strings.HasPrefix(a.names[i], dir+"/")
}

// skillDir reads a skill's folder: its text files, up to the limits.
func (a *Archive) skillDir(dir string) SkillDir {
	sd := SkillDir{Path: dir, Files: map[string]string{}}
	total := 0
	md := join(dir, "SKILL.md")
	if t, err := a.Text(md); err == nil {
		sd.Files["SKILL.md"] = t
		total += len(t)
	}
	for _, n := range a.names {
		rel, ok := within(dir, n)
		if !ok || n == md || hidden(rel) {
			continue
		}
		// A skill folder inside this one is its own skill.
		if strings.Contains(rel, "/") && a.Has(join(dir, path.Dir(rel))+"/SKILL.md") {
			continue
		}
		// Any text file is kept, whatever its extension (sample .c or .java
		// files, .lcov reports…); what isn't text is left out, with why.
		switch {
		case BinaryExt[strings.ToLower(path.Ext(n))]:
			sd.Skipped = append(sd.Skipped, rel+" (not text)")
			continue
		case len(sd.Files) >= MaxSkillFiles:
			sd.Skipped = append(sd.Skipped, fmt.Sprintf("%s (over %d files)", rel, MaxSkillFiles))
			continue
		}
		t, err := a.Text(n)
		switch {
		case errors.Is(err, errNotText):
			sd.Skipped = append(sd.Skipped, rel+" (not text)")
			continue
		case err != nil:
			sd.Skipped = append(sd.Skipped, fmt.Sprintf("%s (%v)", rel, strings.TrimPrefix(err.Error(), n+" ")))
			continue
		case total+len(t) > MaxSkillText:
			sd.Skipped = append(sd.Skipped, fmt.Sprintf("%s (the skill would be over %d MB)", rel, MaxSkillText>>20))
			continue
		}
		total += len(t)
		sd.Files[rel] = t
		if ScriptExt[strings.ToLower(path.Ext(n))] {
			sd.Scripts = append(sd.Scripts, rel)
		}
	}
	sort.Strings(sd.Scripts)
	return sd
}

var frontRe = regexp.MustCompile(`(?s)^\s*---\s*\n(.*?)\n---\s*\n?(.*)$`)

// Front splits a markdown file's front matter (simple "key: value" lines,
// with lists as [a, b]) from its body.
func Front(text string) (map[string]string, string) {
	m := frontRe.FindStringSubmatch(strings.ReplaceAll(text, "\r\n", "\n"))
	if m == nil {
		return map[string]string{}, strings.TrimSpace(text)
	}
	out := map[string]string{}
	key := ""
	for _, line := range strings.Split(m[1], "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			key = strings.ToLower(strings.TrimSpace(k))
			out[key] = strings.Trim(strings.TrimSpace(v), `"'`)
			continue
		}
		if key != "" && strings.TrimSpace(line) != "" {
			out[key] = strings.TrimSpace(out[key] + " " + strings.Trim(strings.TrimSpace(line), `"'- `))
		}
	}
	for k, v := range out {
		out[k] = strings.TrimSpace(strings.TrimLeft(v, ">|"))
	}
	return out, strings.TrimSpace(m[2])
}
