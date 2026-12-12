package web

// Artifacts: a project's files shown as a finished thing rather than a file
// list. Web pages already preview as themselves; Markdown documents, React
// (.jsx/.tsx) apps, Mermaid diagrams and SVG pictures get a page that renders
// them. Everything runs on the preview address, in the same sandbox as other
// previews, with libraries bundled into the server (artifactlib/) so nothing
// is loaded from the internet.
//
// Under a preview link (…/p/<token>/):
//
//	_lounge/view/<path>     <path> rendered as an artifact
//	(the root)              index.html, or else the project's main artifact
//
// The libraries are open-source code, the same for everyone, so they're
// served without a link at /_lounge/lib/<version>/<name> on the preview
// address (/ui/preview/_lounge/lib/… without one), where browsers keep them.

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mcpserver/internal/chat"
)

//go:embed artifactlib/*.js artifactlib/THIRD-PARTY-LICENSES.txt
var artifactLib embed.FS

// artifactLibVersion changes whenever a library does, so cached copies are
// never stale.
var artifactLibVersion = func() string {
	h := sha256.New()
	entries, _ := artifactLib.ReadDir("artifactlib")
	for _, e := range entries {
		data, _ := artifactLib.ReadFile("artifactlib/" + e.Name())
		h.Write([]byte(e.Name()))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

// artifactLibPath is where a preview page finds the libraries, given the
// page's link prefix (…/p/<token>/ or /ui/preview/<token>/).
func artifactLibPath(prefix string) string {
	if strings.HasPrefix(prefix, "/ui/preview/") {
		return "/ui/preview/_lounge/lib/" + artifactLibVersion + "/"
	}
	return "/_lounge/lib/" + artifactLibVersion + "/"
}

const (
	kindPage     = "page"     // .html: served as itself
	kindReact    = "react"    // .jsx/.tsx: compiled in the browser
	kindMarkdown = "markdown" // .md
	kindMermaid  = "mermaid"  // .mmd/.mermaid
	kindSVG      = "svg"

	maxArtifactCode = 8 << 20 // code embedded in a React page
)

// artifactKind says how a file is shown as an artifact ("" = it isn't one).
func artifactKind(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".htm":
		return kindPage
	case ".jsx", ".tsx":
		return kindReact
	case ".md", ".markdown":
		return kindMarkdown
	case ".mmd", ".mermaid":
		return kindMermaid
	case ".svg":
		return kindSVG
	}
	return ""
}

type artifactView struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// artifactViews lists a version's renderable files, the main one first:
// index.html, then a page, then a React entry (App/index/main), then other
// React files, documents, diagrams and pictures; shallower paths first.
func artifactViews(p *chat.Project) []artifactView {
	rank := func(f string) int {
		base := strings.ToLower(path.Base(f))
		stem := strings.TrimSuffix(base, path.Ext(base))
		switch artifactKind(f) {
		case kindPage:
			if base == "index.html" || base == "index.htm" {
				return 0
			}
			return 1
		case kindReact:
			if stem == "app" || stem == "index" || stem == "main" {
				return 2
			}
			return 3
		case kindMarkdown:
			if stem == "readme" {
				return 5 // a README describes the project; a doc of its own comes first
			}
			return 4
		case kindMermaid:
			return 6
		case kindSVG:
			return 7
		}
		return -1
	}
	var out []artifactView
	for _, f := range p.Files {
		if f.Binary || rank(f.Path) < 0 {
			continue
		}
		out = append(out, artifactView{Path: f.Path, Kind: artifactKind(f.Path)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank(out[i].Path), rank(out[j].Path)
		if ri != rj {
			return ri < rj
		}
		di, dj := strings.Count(out[i].Path, "/"), strings.Count(out[j].Path, "/")
		if di != dj {
			return di < dj
		}
		return out[i].Path < out[j].Path
	})
	// A React app's own components aren't separate artifacts: only show
	// them when there's no entry file.
	if len(out) > 0 && out[0].Kind == kindReact {
		kept := out[:1]
		for _, v := range out[1:] {
			if v.Kind != kindReact {
				kept = append(kept, v)
			}
		}
		out = kept
	}
	return out
}

// serveArtifactLib serves a bundled library. They never change for a given
// server build, so browsers may keep them.
func serveArtifactLib(w http.ResponseWriter, r *http.Request, version, name string) {
	previewHeaders(w)
	data, err := artifactLib.ReadFile("artifactlib/" + name)
	if err != nil || strings.Contains(name, "/") || version != artifactLibVersion {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "No such library.")
		return
	}
	if strings.HasSuffix(name, ".txt") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// renderArtifact writes the page that shows file as an artifact. prefix is
// where the link's files start; it reports false if file can't be shown
// that way.
func (g *Gateway) renderArtifact(w http.ResponseWriter, proj *chat.Project, convID, file, prefix string) bool {
	lib := artifactLibPath(prefix)
	kind := artifactKind(file)
	if kind == "" || kind == kindPage {
		return false
	}
	data, f, err := g.chat.ProjectFileData(proj, convID, file)
	if err != nil || f.Binary {
		return false
	}
	title := html.EscapeString(path.Base(file) + " · " + proj.Name)
	// Relative links and pictures in a document resolve next to it.
	dir := path.Dir(file)
	base := ""
	if dir != "." {
		base = fmt.Sprintf(`<base href="%s/">`, html.EscapeString(prefix+escapePath(dir)))
	} else {
		base = fmt.Sprintf(`<base href="%s">`, html.EscapeString(prefix))
	}
	script := func(name string) string {
		return fmt.Sprintf(`<script src="%s%s"></script>`, html.EscapeString(lib), name)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	switch kind {
	case kindSVG:
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">%s<title>%s</title>
<style>html,body{height:100%%;margin:0}body{display:grid;place-items:center;background:#fff}img{max-width:100%%;max-height:100vh}</style></head>
<body><img src="%s" alt="%s"></body></html>`, base, title, html.EscapeString(escapePath(path.Base(file))), html.EscapeString(path.Base(file)))
	case kindMermaid:
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title>
<style>body{margin:0;padding:24px;font:15px/1.5 system-ui,sans-serif;background:#fff;color:#1d2433}@media (prefers-color-scheme:dark){body{background:#14181f;color:#e6e9ef}}.mermaid{display:flex;justify-content:center}.err{color:#b3261e;white-space:pre-wrap;font-family:ui-monospace,monospace}</style></head>
<body><pre class="mermaid">%s</pre>%s
<script>(function(){var d=matchMedia("(prefers-color-scheme: dark)").matches;mermaid.initialize({startOnLoad:false,securityLevel:"strict",theme:d?"dark":"default"});
mermaid.run().catch(function(e){var p=document.createElement("p");p.className="err";p.textContent="This diagram couldn't be drawn: "+(e&&e.message?e.message:e);document.body.appendChild(p)})})();</script></body></html>`,
			title, html.EscapeString(string(data)), script("mermaid.min.js"))
	case kindMarkdown:
		doc, _ := json.Marshal(map[string]string{"text": string(data)}) // json.Marshal escapes <, > and &
		mermaid := ""
		if regexp.MustCompile("(?m)^\\s*(```|~~~)\\s*mermaid").Match(data) {
			mermaid = script("mermaid.min.js")
		}
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">%s<title>%s</title><style>%s</style></head>
<body><main id="doc" class="doc"></main><script type="application/json" id="lounge-doc">%s</script>%s%s%s%s</body></html>`,
			base, title, markdownCSS, doc, script("marked.min.js"), script("hljs.min.js"), mermaid, script("markdown.js"))
	case kindReact:
		code := g.reactSources(proj, convID)
		blob, _ := json.Marshal(map[string]any{"entry": f.Path, "files": code})
		libs := script("react.min.js") + script("typescript.min.js")
		if usesTailwind(code) {
			libs += script("tailwind.min.js")
		}
		if usesD3(code) {
			libs += script("d3.min.js")
		}
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title>
%s<style>body{margin:0;font-family:system-ui,-apple-system,"Segoe UI",sans-serif}</style></head>
<body><div id="root"></div><script type="application/json" id="lounge-files">%s</script>%s%s</body></html>`,
			title, base, blob, libs, script("runner.js"))
	}
	return true
}

var codeExt = map[string]bool{".jsx": true, ".tsx": true, ".js": true, ".mjs": true, ".ts": true, ".css": true, ".json": true}

// reactSources: the project's code files, for the React runner to import.
func (g *Gateway) reactSources(proj *chat.Project, convID string) map[string]string {
	out := map[string]string{}
	total := 0
	for _, f := range proj.Files {
		if f.Binary || !codeExt[strings.ToLower(path.Ext(f.Path))] || strings.HasPrefix(f.Path, "node_modules/") {
			continue
		}
		if total+int(f.Size) > maxArtifactCode {
			break
		}
		data, _, err := g.chat.ProjectFileData(proj, convID, f.Path)
		if err != nil {
			continue
		}
		out[f.Path] = string(data)
		total += len(data)
	}
	return out
}

var (
	tailwindRe = regexp.MustCompile(`(?:className|class)\s*=\s*[{"'\x60][^"'\x60]*\b(?:flex|grid|p[xytrbl]?-\d|m[xytrbl]?-\d|bg-[a-z]|text-(?:[a-z]+-\d|xs|sm|lg|xl|\dxl)|rounded|shadow|gap-\d|w-\d|h-\d|items-center|justify-)`)
	d3Re       = regexp.MustCompile(`(?m)(?:from\s+["']d3["']|require\(\s*["']d3["']\s*\))`)
)

// usesTailwind: load Tailwind only for code that uses its classes (its
// reset would restyle plain pages) or imports it.
func usesTailwind(code map[string]string) bool {
	for p, src := range code {
		if strings.HasSuffix(p, ".css") && strings.Contains(src, "tailwind") || tailwindRe.MatchString(src) {
			return true
		}
	}
	return false
}

func usesD3(code map[string]string) bool {
	for _, src := range code {
		if d3Re.MatchString(src) {
			return true
		}
	}
	return false
}

const markdownCSS = `:root{color-scheme:light dark;--ink:#1d2433;--muted:#5d6577;--line:#e3e6ec;--code:#f5f6f8;--link:#2e5c8a}
@media (prefers-color-scheme:dark){:root{--ink:#e6e9ef;--muted:#9aa3b2;--line:#2c323d;--code:#1c212a;--link:#8ab4e8}body{background:#14181f}}
body{margin:0;color:var(--ink);font:16px/1.65 system-ui,-apple-system,"Segoe UI",sans-serif}
.doc{max-width:46rem;margin:0 auto;padding:32px 24px 64px}
h1,h2,h3,h4{line-height:1.25;margin:1.6em 0 .5em}h1{font-size:2rem;margin-top:.4em}h2{font-size:1.45rem;padding-bottom:.25em;border-bottom:1px solid var(--line)}h3{font-size:1.15rem}
p,ul,ol,blockquote,table,pre{margin:0 0 1em}a{color:var(--link)}img{max-width:100%}hr{border:0;border-top:1px solid var(--line);margin:2em 0}
blockquote{margin-left:0;padding:.2em 1em;border-left:3px solid var(--line);color:var(--muted)}
code{font:.9em/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;background:var(--code);padding:.1em .35em;border-radius:4px}
pre{background:var(--code);padding:14px 16px;border-radius:8px;overflow:auto}pre code{background:none;padding:0;font-size:.88em}
table{border-collapse:collapse;display:block;overflow:auto}th,td{border:1px solid var(--line);padding:6px 10px;text-align:left}th{background:var(--code)}
li>input[type=checkbox]{margin-right:.4em}.mermaid{display:flex;justify-content:center;margin:1em 0}.err{color:#b3261e}
.hljs-keyword,.hljs-selector-tag,.hljs-built_in{color:#8b3fbf}.hljs-string,.hljs-attr{color:#2a7d4f}.hljs-number,.hljs-literal{color:#b35c00}.hljs-comment{color:var(--muted);font-style:italic}.hljs-title,.hljs-function .hljs-title{color:#2e5c8a}
@media (prefers-color-scheme:dark){.hljs-keyword,.hljs-selector-tag,.hljs-built_in{color:#d19cf5}.hljs-string,.hljs-attr{color:#8fd19e}.hljs-number,.hljs-literal{color:#f0b46a}.hljs-title,.hljs-function .hljs-title{color:#8ab4e8}}`
