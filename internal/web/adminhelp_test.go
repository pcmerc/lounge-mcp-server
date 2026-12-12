package web

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestAdminHelpOnlyForAdmins(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // the first account: admin
	bo := r.signup(t, "bo")
	res := ann.must("adminHelp", nil)
	secs := res["sections"].([]any)
	if len(secs) < 10 || !strings.Contains(secs[0].(map[string]any)["title"].(string), "admin") {
		t.Fatalf("admin got: %v", secs)
	}
	if _, e := bo.rpc("adminHelp", nil); e == nil {
		t.Fatal("a non-admin got the admin guide")
	}
	// Nor is it in the public files, signed in or not.
	for _, c := range []*http.Client{http.DefaultClient, bo.c} {
		resp, err := c.Get(r.ts.URL + "/static/help.js")
		if err != nil {
			t.Fatal(err)
		}
		var sb strings.Builder
		buf := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(buf)
			sb.Write(buf[:n])
			if err != nil {
				break
			}
		}
		resp.Body.Close()
		body := sb.String()
		if resp.StatusCode != 200 || !strings.Contains(body, "export const HELP") {
			t.Fatalf("help.js: %d", resp.StatusCode)
		}
		for _, s := range adminHelpSections {
			if strings.Contains(body, `"`+s.ID+`"`) || strings.Contains(body, s.ID) || strings.Contains(body, "reset-password") {
				t.Fatalf("the public help.js has admin text (%q)", s.ID)
			}
		}
	}
}

// Links between help topics ([[id|words]]) and "?feature" lines must name
// topics and features that exist.
func TestHelpLinks(t *testing.T) {
	src, err := os.ReadFile("static/help.js")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`id: "([a-z0-9-]+)"`).FindAllStringSubmatch(string(src), -1) {
		ids[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`\[\[([a-z0-9-]+)\|`).FindAllStringSubmatch(string(src), -1) {
		if !ids[m[1]] {
			t.Errorf("help links to missing topic %q", m[1])
		}
	}
	known := map[string]bool{"images": true, "videos": true, "files": true, "web": true, "voice": true, "make_bots": true, "code": true, "console": true, "uploads": true, "previews": true, "semantic": true, "translation": true, "feeds": true, "memory": true, "shares": true, "doclab_on": true, "marks": true}
	for _, m := range regexp.MustCompile(`(?m)^\?([a-z_]+) |when: "([a-z_]+)"`).FindAllStringSubmatch(string(src), -1) {
		if f := m[1] + m[2]; !known[f] {
			t.Errorf("help names unknown feature %q", f)
		}
	}
	for _, s := range adminHelpSections {
		if s.Group == "" {
			t.Errorf("admin help %s has no group", s.ID)
		}
	}
}

func TestAdminHelpImagesOnlyForAdmins(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	get := func(c *http.Client, name string) int {
		resp, err := c.Get(r.ts.URL + "/ui/adminhelp/img/" + name)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(ann.c, "test-pixel.webp"); code != 200 {
		t.Fatalf("admin got %d", code)
	}
	for _, c := range []*http.Client{bo.c, http.DefaultClient} {
		if code := get(c, "test-pixel.webp"); code == 200 {
			t.Fatal("a non-admin got an admin help picture")
		}
	}
	for _, bad := range []string{"..%2Fadminhelp.json", "x.png", "%2e%2e%2fweb.go", "TEST.webp", ".keep"} {
		if code := get(ann.c, bad); code == 200 {
			t.Fatalf("served %q", bad)
		}
	}
	// Admin pictures never sit in the public files.
	resp, _ := http.Get(r.ts.URL + "/static/help/test-pixel.webp")
	if resp.StatusCode == 200 {
		t.Fatal("an admin picture is public")
	}
	resp.Body.Close()
}
