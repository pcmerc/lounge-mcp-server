package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// upload posts files (name → contents) to /ui/projects/upload.
func (c *client) addFiles(fields map[string]string, files map[string][]byte) (int, map[string]any) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			c.t.Fatal(err)
		}
	}
	var paths []string
	for name, data := range files {
		fw, _ := mw.CreateFormFile("files", name)
		if _, err := fw.Write(data); err != nil {
			c.t.Fatal(err)
		}
		paths = append(paths, name)
	}
	pj, _ := json.Marshal(paths)
	if err := mw.WriteField("paths", string(pj)); err != nil {
		c.t.Fatal(err)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", c.ts.URL+"/ui/projects/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Lounge", "1")
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply bytes.Buffer
	if _, err := reply.ReadFrom(resp.Body); err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, c.parseJSON(reply.Bytes())
}

func (c *client) fetch(path string) (*http.Response, []byte) {
	c.t.Helper()
	resp, err := c.c.Get(c.ts.URL + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func zipOf(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatalf("io.WriteString: %v", err)
		}
	}
	zw.Close()
	return buf.Bytes()
}

func TestProjectsInTheBrowser(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	cy := r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Site Work", "visibility": "private"})
	convID := room["id"].(string)

	status, res := ann.addFiles(map[string]string{"conversation_id": convID}, map[string][]byte{
		"index.html":    []byte(`<link rel=stylesheet href="css/site.css"><h1>Hello</h1><script>document.title=document.cookie</script>`),
		"css/site.css":  []byte("h1{color:teal}"),
		"img/logo.png":  []byte("\x89PNG\r\n\x1a\n\x00binary"),
		"../escape.txt": []byte("no"),
	})
	if status != http.StatusBadRequest {
		t.Fatalf("a path with .. was accepted: %d %v", status, res)
	}
	status, res = ann.addFiles(map[string]string{"conversation_id": convID}, map[string][]byte{
		"index.html":   []byte(`<link rel=stylesheet href="css/site.css"><h1>Hello</h1><script>document.title=document.cookie</script>`),
		"css/site.css": []byte("h1{color:teal}"),
		"img/logo.png": []byte("\x89PNG\r\n\x1a\n\x00binary"),
	})
	if status != 200 {
		t.Fatalf("upload: %d %v", status, res)
	}
	msgID := res["message"].(map[string]any)["id"].(string)
	proj := res["message"].(map[string]any)["data"].(map[string]any)["project"].(map[string]any)
	if proj["name"] != "site-work" || len(proj["files"].([]any)) != 3 {
		t.Fatalf("project: %v", proj)
	}
	// Someone else can't add files to a private room, or see them.
	if status, _ := cy.addFiles(map[string]string{"conversation_id": convID}, map[string][]byte{"x.txt": []byte("x")}); status != http.StatusNotFound {
		t.Fatalf("outsider upload: %d", status)
	}
	p := map[string]any{"conversation_id": convID, "message_id": msgID}
	if _, e := cy.rpc("project", p); e == nil {
		t.Fatal("outsider read the project")
	}
	if _, e := cy.rpc("projectFile", map[string]any{"conversation_id": convID, "message_id": msgID, "path": "index.html"}); e == nil {
		t.Fatal("outsider read a file")
	}
	if resp, _ := cy.fetch("/ui/projects/" + convID + "/" + msgID + "/zip"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("outsider downloaded the zip: %d", resp.StatusCode)
	}

	info := ann.must("project", p)
	if len(info["history"].([]any)) != 1 {
		t.Fatalf("history: %v", info["history"])
	}
	f := ann.must("projectFile", map[string]any{"conversation_id": convID, "message_id": msgID, "path": "css/site.css"})
	if f["text"] != "h1{color:teal}" {
		t.Fatalf("file: %v", f)
	}
	if f := ann.must("projectFile", map[string]any{"conversation_id": convID, "message_id": msgID, "path": "img/logo.png"}); f["binary"] != true || f["text"] != nil {
		t.Fatalf("binary file: %v", f)
	}

	// Downloads are downloads, never pages in the Lounge's origin.
	resp, body := ann.fetch("/ui/projects/" + convID + "/" + msgID + "/file?path=index.html")
	if resp.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") || !strings.Contains(string(body), "<h1>") {
		t.Fatalf("file download: %v", resp.Header)
	}
	resp, body = ann.fetch("/ui/projects/" + convID + "/" + msgID + "/zip")
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(zr.File) != 3 || !strings.HasPrefix(zr.File[0].Name, "site-work-v1/") {
		t.Fatalf("zip: %v %v", err, resp.Header)
	}

	// Preview from the same address (no separate one set up): sandboxed.
	pv := info["preview"].(map[string]any)
	path := pv["path"].(string)
	if pv["separate"] != false || !strings.HasPrefix(path, "/ui/preview/") {
		t.Fatalf("preview: %v", pv)
	}
	anon := &http.Client{} // the preview needs no session: the link is the permission
	presp, err := anon.Get(r.ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(presp.Body)
	presp.Body.Close()
	csp := presp.Header.Get("Content-Security-Policy")
	if presp.StatusCode != 200 || !strings.HasPrefix(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") ||
		presp.Header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(string(page), "<h1>Hello") {
		t.Fatalf("preview page: %d %v", presp.StatusCode, presp.Header)
	}
	if presp, _ = anon.Get(r.ts.URL + path + "css/site.css"); presp.Header.Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("css type: %v", presp.Header)
	}
	// A changed link is refused, and so is one for a version that's gone.
	tok := strings.Split(strings.TrimPrefix(path, "/ui/preview/"), "/")[0]
	payload, sig, _ := strings.Cut(tok, ".")
	if presp, _ = anon.Get(r.ts.URL + "/ui/preview/" + payload + "x." + sig + "/"); presp.StatusCode != http.StatusNotFound {
		t.Fatalf("tampered link: %d", presp.StatusCode)
	}
	gw := &Gateway{sess: &sessions{secret: bytes.Repeat([]byte("k"), 32)}}
	old := gw.previewToken(convID, msgID, "ann", time.Now().Add(-time.Minute))
	if _, _, _, ok := gw.readPreviewToken(old); ok {
		t.Fatal("expired link accepted")
	}
	ann.must("deleteMessage", map[string]any{"conversation_id": convID, "message_id": msgID})
	if presp, _ = anon.Get(r.ts.URL + path); presp.StatusCode != http.StatusNotFound {
		t.Fatalf("preview of a deleted version: %d", presp.StatusCode)
	}

	// A .zip: one folder around everything is dropped, junk left out.
	status, res = ann.addFiles(map[string]string{"conversation_id": convID, "project": "From Zip"}, map[string][]byte{
		"site.zip": zipOf(t, map[string]string{"mysite/index.html": "<p>z</p>", "mysite/js/app.js": "1", "mysite/node_modules/x/i.js": "junk", "mysite/.DS_Store": "x"}),
	})
	if status != 200 {
		t.Fatalf("zip upload: %d %v", status, res)
	}
	zp := res["message"].(map[string]any)["data"].(map[string]any)["project"].(map[string]any)
	names := []string{}
	for _, f := range zp["files"].([]any) {
		names = append(names, f.(map[string]any)["path"].(string))
	}
	if zp["name"] != "from-zip" || strings.Join(names, ",") != "index.html,js/app.js" || len(res["skipped"].([]any)) != 1 {
		t.Fatalf("zip project: %v skipped %v", names, res["skipped"])
	}
}

func TestSeparatePreviewAddress(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	room := ann.must("createRoom", map[string]any{"title": "Previews", "visibility": "private"})
	status, res := ann.addFiles(map[string]string{"conversation_id": room["id"].(string)}, map[string][]byte{"index.html": []byte("<p>hi</p>")})
	if status != 200 {
		t.Fatalf("upload: %d %v", status, res)
	}
	msgID := res["message"].(map[string]any)["id"].(string)

	// A second gateway on the same service, with previews on port 8444.
	cfg := r.cfg
	cfg.Preview = PreviewConfig{Port: 8444}
	gw, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://lounge.lan:8443/", nil)
	if o := gw.previewOrigin(req); o != "http://lounge.lan:8444" {
		t.Fatalf("origin %q", o)
	}
	rec := httptest.NewRecorder()
	gw.Handler().ServeHTTP(rec, req)
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-src http://lounge.lan:8444;") {
		t.Fatalf("lounge CSP: %s", csp)
	}
	// The Lounge's own address no longer serves previews at all.
	tok := gw.previewToken(room["id"].(string), msgID, "ann", time.Now().Add(time.Hour))
	rec = httptest.NewRecorder()
	gw.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/ui/preview/"+tok+"/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("same-origin preview with a separate address: %d", rec.Code)
	}
	// The preview address serves previews and nothing else.
	ph := gw.PreviewHandler()
	rec = httptest.NewRecorder()
	ph.ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+tok+"/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<p>hi</p>") || !strings.HasPrefix(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("preview address: %d %v", rec.Code, rec.Header())
	}
	for _, p := range []string{"/", "/ui/rpc", "/ui/auth/me", "/static/app.js"} {
		rec = httptest.NewRecorder()
		ph.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("preview address served %s: %d", p, rec.Code)
		}
	}
	// A subdomain on the same listener: previews only there.
	cfg.Preview = PreviewConfig{URL: "https://preview.lounge.lan"}
	gw2, _ := New(cfg)
	tok2 := gw2.previewToken(room["id"].(string), msgID, "ann", time.Now().Add(time.Hour))
	rec = httptest.NewRecorder()
	gw2.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "https://preview.lounge.lan/p/"+tok2+"/", nil))
	if rec.Code != 200 {
		t.Fatalf("subdomain preview: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	gw2.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "https://preview.lounge.lan/", nil))
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "<html") {
		t.Fatalf("subdomain served the Lounge: %d", rec.Code)
	}
}
