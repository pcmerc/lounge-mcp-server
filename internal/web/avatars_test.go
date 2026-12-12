package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var (
	tinyGIF = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
	tinyMP4 = append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), bytes.Repeat([]byte{0}, 4096)...)
)

func (c *client) upload(data []byte, ctype string, lounge bool) (int, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest("POST", c.ts.URL+"/ui/avatar", bytes.NewReader(data))
	req.Header.Set("Content-Type", ctype)
	if lounge {
		req.Header.Set("X-Lounge", "1")
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestProfilePictures(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")

	// Uploads need the X-Lounge header and a real picture or clip.
	if code, _ := ann.upload(tinyGIF, "image/gif", false); code != http.StatusForbidden {
		t.Fatalf("upload without X-Lounge: %d", code)
	}
	if code, out := ann.upload([]byte("<svg onload=alert(1)>"), "image/svg+xml", true); code != http.StatusBadRequest {
		t.Fatalf("svg upload: %d %v", code, out)
	}
	code, out := ann.upload(tinyGIF, "application/octet-stream", true) // the claimed type doesn't matter
	if code != 200 || out["video"] != false {
		t.Fatalf("gif upload: %d %v", code, out)
	}
	gif := out["picture"].(string)

	// Save it to the profile; everyone signed in can see it.
	ann.must("updateMe", map[string]any{"display_name": "Ann", "picture": gif, "color": "#336699"})
	me := ann.must("bootstrap", nil)["me"].(map[string]any)
	if me["picture"] != gif {
		t.Fatalf("picture not saved: %v", me)
	}
	resp, err := bo.c.Get(bo.ts.URL + "/ui/avatars/" + gif)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/gif" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("serving gif: %d %v", resp.StatusCode, resp.Header)
	}
	if code, _ := (&client{t: t, c: http.DefaultClient, ts: r.ts}).get("/ui/avatars/" + gif); code != http.StatusUnauthorized {
		t.Fatalf("signed-out avatar fetch: %d", code)
	}

	// Made-up names are refused.
	if _, e := ann.rpc("updateMe", map[string]any{"display_name": "Ann", "picture": "../../etc/passwd"}); e == nil {
		t.Fatal("bad picture name accepted")
	}
	if _, e := ann.rpc("updateMe", map[string]any{"display_name": "Ann", "picture": "00000000-0000-0000-0000-000000000000.png"}); e == nil {
		t.Fatal("picture that was never uploaded accepted")
	}

	// A video replaces the GIF, which is deleted. Range requests work (Safari needs them).
	_, out = ann.upload(tinyMP4, "video/quicktime", true)
	if out["video"] != true {
		t.Fatalf("mp4 upload: %v", out)
	}
	clip := out["picture"].(string)
	ann.must("updateMe", map[string]any{"display_name": "Ann", "picture": clip})
	if code, _ := ann.get("/ui/avatars/" + gif); code != http.StatusNotFound {
		t.Fatalf("replaced picture still served: %d", code)
	}
	req, _ := http.NewRequest("GET", ann.ts.URL+"/ui/avatars/"+clip, nil)
	req.Header.Set("Range", "bytes=0-99")
	resp, err = ann.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("range request: %d %v", resp.StatusCode, resp.Header)
	}

	// Bots: their owner can set a picture; others can't change it.
	_, out = bo.upload(tinyGIF, "image/gif", true)
	botPic := out["picture"].(string)
	bo.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "pixel", "backend": "echo", "picture": botPic}})
	cy := r.signup(t, "cy") // not an admin (ann, the first account, is)
	if _, e := cy.rpc("saveBot", map[string]any{"bot": map[string]any{"name": "pixel", "backend": "echo", "picture": clip}}); e == nil {
		t.Fatal("non-owner changed a bot's picture")
	}
	bo.must("deleteBot", map[string]any{"name": "pixel"})
	if code, _ := bo.get("/ui/avatars/" + botPic); code != http.StatusNotFound {
		t.Fatalf("deleted bot's picture still served: %d", code)
	}
}

// After an upgrade, browsers must pick up the new script: the page links
// versioned files, and unversioned requests are always revalidated.
func TestStaticAssetsAreVersioned(t *testing.T) {
	r := newRig(t)
	c := &client{t: t, c: http.DefaultClient, ts: r.ts}
	_, page := c.get("/")
	m := regexp.MustCompile(`/static/app\.js\?v=([0-9a-f]{12})"`).FindSubmatch(page)
	if m == nil || !bytes.Contains(page, []byte("/static/style.css?v="+string(m[1]))) {
		t.Fatalf("page doesn't link versioned assets: %s", page[:min(600, len(page))])
	}
	resp, err := http.Get(r.ts.URL + "/static/app.js?v=" + string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("versioned script: %d %v", resp.StatusCode, resp.Header)
	}
	req, _ := http.NewRequest("GET", r.ts.URL+"/static/app.js", nil)
	req.Header.Set("If-None-Match", resp.Header.Get("ETag"))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("unversioned script: %d %v", resp.StatusCode, resp.Header)
	}
}

// The script's modules import each other with the page's version, so each
// is cached for good and loaded once.
func TestModuleImportsVersioned(t *testing.T) {
	r := newRig(t)
	resp, err := http.Get(r.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	m := regexp.MustCompile(`app\.js\?v=([0-9a-f]+)`).FindSubmatch(page)
	if m == nil {
		t.Fatal("no versioned app.js in the page")
	}
	v := string(m[1])
	for _, f := range []string{"app.js", "chat.js", "e2e.js"} {
		resp, err := http.Get(r.ts.URL + "/static/" + f + "?v=" + v)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
			t.Fatalf("%s: %d %s", f, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if !strings.Contains(string(b), `from "./app.js?v=`+v+`"`) && f != "app.js" {
			t.Fatalf("%s: imports aren't versioned", f)
		}
		if regexp.MustCompile(`from "\./[a-z0-9-]+\.js"`).Match(b) {
			t.Fatalf("%s: an unversioned import is left", f)
		}
	}
}
