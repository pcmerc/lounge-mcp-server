package web

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDocumentLabWeb(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "helper", "backend": "echo"}})
	scan, _ := os.ReadFile("../docs/testdata/scanned.pdf")
	up := func(c *client, name string, data []byte) map[string]any {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("files", name)
		if _, err := fw.Write(data); err != nil {
			t.Errorf("fw.Write: %v", err)
		}
		mw.Close()
		req, _ := http.NewRequest("POST", c.ts.URL+"/ui/lab/upload", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-Lounge", "1")
		resp, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Errorf("json.NewDecoder(resp.Body).Decode: %v", err)
		}
		return out
	}
	out := up(ann, "scan.pdf", scan)
	added, _ := out["added"].([]any)
	if len(added) != 1 {
		t.Fatalf("%v", out)
	}
	if out := up(ann, "x.exe", []byte("MZ")); len(out["problems"].([]any)) != 1 {
		t.Fatalf("%v", out)
	}
	doc := added[0].(map[string]any)["id"].(string)
	if ov := bo.must("labOverview", nil); len(ov["docs"].([]any)) != 0 {
		t.Fatal("bo sees ann's test files")
	}
	if _, e := bo.rpc("startComparison", map[string]any{"doc": doc}); e == nil {
		t.Fatal("bo compared ann's file")
	}
	c := ann.must("startComparison", map[string]any{"doc": doc})["comparison"].(map[string]any)
	id := c["id"].(string)
	for i := 0; i < 200; i++ {
		c = ann.must("getComparison", map[string]any{"id": id})["comparison"].(map[string]any)
		if c["status"] == "ready" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if c["status"] != "ready" {
		t.Fatalf("%v", c)
	}
	if _, e := bo.rpc("getComparison", map[string]any{"id": id}); e == nil {
		t.Fatal("bo saw ann's comparison")
	}
	if status, _ := bo.get("/ui/lab/" + id + "/page/1"); status != 404 {
		t.Fatalf("bo saw a page: %d", status)
	}
	pg := ann.must("labPage", map[string]any{"id": id, "page": 1})
	if !strings.Contains(pg["texts"].(map[string]any)["lounge"].(string), "thirty days") {
		t.Fatalf("%v", pg)
	}
	// A library document: only for those who can change the bot.
	if _, e := bo.rpc("startComparison", map[string]any{"bot": "helper", "doc": "x"}); e == nil {
		t.Fatal("bo compared ann's bot's document")
	}
	// Into a bot's library: only one you can change.
	if _, e := ann.rpc("useLabMethod", map[string]any{"id": id, "method": "lounge", "bot": "nobody"}); e == nil {
		t.Fatal("used for a bot that doesn't exist")
	}
	used := ann.must("useLabMethod", map[string]any{"id": id, "method": "lounge", "bot": "helper"})
	if used["bot"] != "helper" || len(r.svc.Library("helper")) != 1 {
		t.Fatalf("%v", used)
	}
	// Switched off: gone.
	ann.must("adminSaveSettings", map[string]any{"values": map[string]any{"doc_lab": false}})
	if _, e := ann.rpc("labOverview", nil); e == nil {
		t.Fatal("the lab is still on")
	}
}
