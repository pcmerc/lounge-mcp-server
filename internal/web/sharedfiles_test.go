package web

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// download gets a path as c, with its headers.
func (c *client) download(path string) (int, string, []byte) {
	c.t.Helper()
	resp, err := c.c.Get(c.ts.URL + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type") + "|" + resp.Header.Get("Content-Disposition") + "|" + resp.Header.Get("X-Content-Type-Options"), b
}

func setFileKind(t *testing.T, admin *client, key string, on bool) {
	t.Helper()
	types := admin.must("adminIngestTypes", nil)["types"].([]any)
	for _, x := range types {
		if m := x.(map[string]any); m["key"] == key {
			m["on"] = on
		}
	}
	admin.must("adminSaveIngestTypes", map[string]any{"types": types})
}

func TestShareFiles(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Project", "visibility": "private", "users": []string{"bo"}})
	id := room["id"].(string)
	filesDir := filepath.Join(r.cfg.Media.Dir(), id, "files")
	kept := func() int { n, _ := filepath.Glob(filepath.Join(filesDir, "*.bin")); return len(n) }

	// A compressed file and some other file: one message, kept as they came.
	zip := append([]byte("PK\x03\x04"), bytes.Repeat([]byte{7}, 2000)...)
	data := []byte("\x00\x01\x02 some data file")
	code, out := bo.share(id, "The drawings", map[string][]byte{"drawings.zip": zip, "survey.dat": data})
	if code != 200 {
		t.Fatalf("share: %d %v", code, out)
	}
	msg := out["message"].(map[string]any)
	files := msg["data"].(map[string]any)["files"].([]any)
	if len(files) != 2 || msg["data"].(map[string]any)["images"] != nil || msg["data"].(map[string]any)["docs"] != nil {
		t.Fatalf("message: %v", msg)
	}
	byName := map[string]map[string]any{}
	for _, f := range files {
		byName[f.(map[string]any)["name"].(string)] = f.(map[string]any)
	}
	if byName["drawings.zip"]["kind"] != "archives" || byName["survey.dat"]["kind"] != "other" || byName["drawings.zip"]["bytes"] != float64(len(zip)) {
		t.Fatalf("kinds: %v", files)
	}

	// Members download it as plain bytes under its own name, whatever the link says; outsiders can't.
	url := "/ui/file/" + id + "/" + byName["drawings.zip"]["id"].(string)
	status, head, body := ann.download(url + "?name=setup.exe")
	if status != 200 || !bytes.Equal(body, zip) || head != `application/octet-stream|attachment; filename=drawings.zip|nosniff` {
		t.Fatalf("download: %d %q", status, head)
	}
	if status, _, _ := cy.download(url); status != 404 {
		t.Fatalf("outsider downloaded: %d", status)
	}
	if status, _, _ := ann.download("/ui/file/" + id + "/../../secret-key"); status != 404 {
		t.Fatalf("path: %d", status)
	}

	// Programs are off until an admin allows them: by name, and by contents whatever the name.
	before := kept()
	for name, b := range map[string][]byte{"setup.exe": []byte("MZ\x90\x00"), "photos.zip": []byte("MZ\x90\x00 really a program"), "tool": []byte("\x7fELF\x02\x01")} {
		code, out := bo.share(id, "", map[string][]byte{"fine.zip": zip, name: b})
		if e := strings.ToLower(out["error"].(string)); code != 400 || !strings.Contains(e, strings.ToLower(name)) || !strings.Contains(e, "programs") {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	if kept() != before {
		t.Fatalf("a refused upload left files behind: %d, was %d", kept(), before)
	}
	setFileKind(t, ann, "programs", true)
	if code, out := bo.share(id, "", map[string][]byte{"setup.exe": []byte("MZ\x90\x00")}); code != 200 || out["message"].(map[string]any)["data"].(map[string]any)["files"].([]any)[0].(map[string]any)["kind"] != "programs" {
		t.Fatalf("programs allowed: %d %v", code, out)
	}
	setFileKind(t, ann, "other", false)
	if code, out := bo.share(id, "", map[string][]byte{"survey.dat": data}); code != 400 || !strings.Contains(out["error"].(string), "accepted") {
		t.Fatalf("other files off: %d %v", code, out)
	}
	// Pictures and documents are still what they were.
	if code, out := bo.share(id, "", map[string][]byte{"notes.txt": []byte("plain notes")}); code != 200 || out["message"].(map[string]any)["data"].(map[string]any)["docs"] == nil {
		t.Fatalf("a text file: %d %v", code, out)
	}
	if code, _ := bo.share(id, "", map[string][]byte{"broken.jpg": data}); code != 400 {
		t.Fatalf("a broken picture was kept as a file: %d", code)
	}

	// The page knows the kinds (for encrypted chats).
	kinds := bo.must("bootstrap", nil)["documents"].(map[string]any)["files"].([]any)
	if len(kinds) != 3 || kinds[1].(map[string]any)["key"] != "programs" || kinds[1].(map[string]any)["on"] != true {
		t.Fatalf("bootstrap kinds: %v", kinds)
	}

	// Deleting the message deletes its files.
	bo.must("deleteMessage", map[string]any{"conversation_id": id, "message_id": msg["id"]})
	if status, _, _ := ann.download(url); status != 404 {
		t.Fatalf("deleted file still served: %d", status)
	}
	if _, err := os.Stat(filepath.Join(filesDir, byName["survey.dat"]["id"].(string)+".name")); !os.IsNotExist(err) {
		t.Fatalf("deleted file's name kept: %v", err)
	}

	// Bots are told a file is there and that they can't open it; a file alone doesn't ask them to reply.
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "echoey", "backend": "echo"}})
	dm := ann.must("openDirect", map[string]any{"kind": "bot", "id": "echoey"})["id"].(string)
	if code, out := ann.share(dm, "", map[string][]byte{"quiet.zip": zip}); code != 200 {
		t.Fatalf("share to bot: %d %v", code, out)
	}
	if code, out := ann.share(dm, "what's in it?", map[string][]byte{"plans.zip": zip}); code != 200 {
		t.Fatalf("share to bot: %d %v", code, out)
	}
	var replies []string
	for deadline := time.Now().Add(3 * time.Second); len(replies) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		replies = nil
		for _, m := range ann.must("getMessages", map[string]any{"conversation_id": dm})["messages"].([]any) {
			if mm := m.(map[string]any); mm["author_id"] == "echoey" {
				replies = append(replies, mm["content"].(string))
			}
		}
	}
	time.Sleep(100 * time.Millisecond)
	if len(replies) != 1 || !strings.Contains(replies[0], "plans.zip (compressed file, 2 KB)") || !strings.Contains(replies[0], "can't open") {
		t.Fatalf("bot saw: %q", replies)
	}
}
