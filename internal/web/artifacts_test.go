package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/chat"
)

func TestArtifactViews(t *testing.T) {
	proj := &chat.Project{Files: []chat.ProjectFile{
		{Path: "README.md"}, {Path: "src/Button.jsx"}, {Path: "App.jsx"}, {Path: "notes/plan.md"},
		{Path: "diagram.mmd"}, {Path: "logo.svg"}, {Path: "photo.png", Binary: true}, {Path: "util.js"},
	}}
	var got []string
	for _, v := range artifactViews(proj) {
		got = append(got, v.Path+":"+v.Kind)
	}
	want := "App.jsx:react notes/plan.md:markdown README.md:markdown diagram.mmd:mermaid logo.svg:svg"
	if strings.Join(got, " ") != want {
		t.Fatalf("views = %v", got)
	}
	// A page wins; a project of code only has none.
	proj.Files = append(proj.Files, chat.ProjectFile{Path: "site/index.html"}, chat.ProjectFile{Path: "about.html"})
	if v := artifactViews(proj); v[0].Path != "site/index.html" || v[1].Path != "about.html" {
		t.Fatalf("pages first: %v", v)
	}
	if v := artifactViews(&chat.Project{Files: []chat.ProjectFile{{Path: "main.go"}}}); len(v) != 0 {
		t.Fatalf("code only: %v", v)
	}
}

func TestArtifactPreviews(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	var convID string
	rooms := 0
	add := func(files map[string]string) (string, map[string]any) { // each in its own room, so its own project
		rooms++
		room := ann.must("createRoom", map[string]any{"title": "Artifacts " + string(rune('A'+rooms)), "visibility": "private"})
		convID = room["id"].(string)
		b := map[string][]byte{}
		for k, v := range files {
			b[k] = []byte(v)
		}
		status, res := ann.addFiles(map[string]string{"conversation_id": convID}, b)
		if status != 200 {
			t.Fatalf("upload: %d %v", status, res)
		}
		msgID := res["message"].(map[string]any)["id"].(string)
		return msgID, ann.must("project", map[string]any{"conversation_id": convID, "message_id": msgID})
	}
	anon := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(u string) (*http.Response, string) {
		resp, err := anon.Get(r.ts.URL + u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var sb strings.Builder
		buf := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(buf)
			sb.Write(buf[:n])
			if err != nil {
				break
			}
		}
		return resp, sb.String()
	}

	// A React app with a component in another file and Tailwind classes.
	_, info := add(map[string]string{
		"App.jsx":               `import { useState } from "react"; import Button from "./components/Button"; import "./app.css"; export default function App(){ const [n,setN]=useState(0); return <div className="p-4 flex gap-2"><Button onClick={()=>setN(n+1)}>Clicked {n}</Button></div>; }`,
		"components/Button.tsx": `export default function Button(props: {children: any, onClick: () => void}) { return <button onClick={props.onClick}>{props.children}</button>; }`,
		"app.css":               "button{font-weight:bold}",
		"data.json":             `{"x":"</script><script>alert(1)</script>"}`,
	})
	views := info["artifacts"].([]any)
	if v := views[0].(map[string]any); v["path"] != "App.jsx" || v["kind"] != "react" {
		t.Fatalf("artifacts: %v", views)
	}
	path := info["preview"].(map[string]any)["path"].(string)
	resp, page := get(path)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("react page: %d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{"react.min.js", "typescript.min.js", "tailwind.min.js", "runner.js", `"entry":"App.jsx"`, "components/Button.tsx"} {
		if !strings.Contains(page, want) {
			t.Fatalf("react page lacks %q:\n%s", want, page[:min(len(page), 2000)])
		}
	}
	if strings.Contains(page, "d3.min.js") {
		t.Fatal("d3 loaded without being imported")
	}
	// Code can't break out of the embedded JSON.
	if strings.Count(page, "</script>") != 5 { // the JSON block and four libraries/runner
		t.Fatalf("embedded code closed a script tag: %d", strings.Count(page, "</script>"))
	}
	var blob struct {
		Files map[string]string `json:"files"`
	}
	m := regexp.MustCompile(`(?s)<script type="application/json" id="lounge-files">(.*?)</script>`).FindStringSubmatch(page)
	if m == nil || json.Unmarshal([]byte(m[1]), &blob) != nil || blob.Files["app.css"] != "button{font-weight:bold}" {
		t.Fatalf("embedded files: %v", m)
	}
	// Libraries: a fixed, cacheable address, no link needed, only known names.
	lib := regexp.MustCompile(`src="(/ui/preview/_lounge/lib/[0-9a-f]+/)react\.min\.js"`).FindStringSubmatch(page)
	if lib == nil {
		t.Fatal("no library path")
	}
	resp, body := get(lib[1] + "react.min.js")
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") || len(body) < 100000 || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("library: %d %v %d", resp.StatusCode, resp.Header, len(body))
	}
	for _, bad := range []string{lib[1] + "nope.js", lib[1] + "..%2Fartifacts.go", "/ui/preview/_lounge/lib/000000000000/react.min.js"} {
		if resp, _ := get(bad); resp.StatusCode != 404 {
			t.Fatalf("%s: %d", bad, resp.StatusCode)
		}
	}
	if resp, body := get(lib[1] + "THIRD-PARTY-LICENSES.txt"); resp.StatusCode != 200 || !strings.Contains(body, "MIT") {
		t.Fatalf("licences: %d", resp.StatusCode)
	}

	// A Markdown document with a diagram, and a plain one.
	_, info = add(map[string]string{"report.md": "# Q3\n\n```mermaid\ngraph TD; A-->B\n```\n\n<script>bad()</script>", "zz-notes.md": "# Notes"})
	path = info["preview"].(map[string]any)["path"].(string)
	_, page = get(path)
	if !strings.Contains(page, "marked.min.js") || !strings.Contains(page, "mermaid.min.js") || strings.Contains(page, "<script>bad()") || !strings.Contains(page, `<base href="/ui/preview/`) {
		t.Fatalf("markdown page:\n%s", page[:min(len(page), 1500)])
	}
	_, page = get(path + "_lounge/view/zz-notes.md")
	if strings.Contains(page, "mermaid.min.js") || !strings.Contains(page, "# Notes") {
		t.Fatalf("plain markdown:\n%s", page)
	}
	// A diagram and a picture; a page redirects to itself; other files aren't views.
	_, info = add(map[string]string{"flow.mmd": "graph LR; a-->b<script>", "pic.svg": "<svg xmlns='http://www.w3.org/2000/svg'/>", "site.html": "<p>hi", "x.txt": "x"})
	path = info["preview"].(map[string]any)["path"].(string)
	if resp, _ := get(path); resp.StatusCode != http.StatusFound || !strings.HasSuffix(resp.Header.Get("Location"), "/site.html") {
		t.Fatalf("page project root: %d %v", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, page := get(path + "_lounge/view/flow.mmd"); !strings.Contains(page, "graph LR; a--&gt;b&lt;script&gt;") {
		t.Fatalf("mermaid page:\n%s", page)
	}
	if _, page := get(path + "_lounge/view/pic.svg"); !strings.Contains(page, `<img src="pic.svg"`) {
		t.Fatalf("svg page:\n%s", page)
	}
	if resp, _ := get(path + "_lounge/view/x.txt"); resp.StatusCode != 404 {
		t.Fatalf("txt view: %d", resp.StatusCode)
	}
	// Code with nothing to show gets no preview link.
	_, info = add(map[string]string{"main.go": "package main"})
	if info["preview"] != nil || info["artifacts"] != nil {
		t.Fatalf("code-only project: %v", info)
	}

	// Separate preview address: libraries at its root.
	cfg := r.cfg
	cfg.Preview = PreviewConfig{Port: 8444}
	gw, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := gw.PreviewHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_lounge/lib/"+artifactLibVersion+"/marked.min.js", nil))
	if rec.Code != 200 {
		t.Fatalf("separate address library: %d", rec.Code)
	}
	msgID, _ := add(map[string]string{"doc.md": "# Hi"})
	tok := gw.previewToken(convID, msgID, "ann", time.Now().Add(time.Hour))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+tok+"/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `src="/_lounge/lib/`+artifactLibVersion+`/marked.min.js"`) {
		t.Fatalf("separate address page: %d\n%s", rec.Code, rec.Body.String())
	}
}
