package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestShareDocuments(t *testing.T) {
	r := newRig(t)
	ann, cy := r.signup(t, "ann"), r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Docs", "visibility": "private"})
	id := room["id"].(string)
	pdf, _ := os.ReadFile("../docs/testdata/simple.pdf")
	html := []byte("<html><script>alert(1)</script><p>Hours: 9 to 5</p></html>")
	code, out := ann.share(id, "Our policies", map[string][]byte{"policy.pdf": pdf, "page.html": html})
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	msg := out["message"].(map[string]any)
	docs := msg["data"].(map[string]any)["docs"].([]any)
	if len(docs) != 2 {
		t.Fatalf("%v", msg)
	}
	for _, d := range docs {
		d := d.(map[string]any)
		url := "/ui/doc/" + id + "/" + d["id"].(string)
		// The name is the one it was shared with, whatever the link says.
		resp, err := ann.c.Get(ann.ts.URL + url + "?name=run.bat")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		cd, csp := resp.Header.Get("Content-Disposition"), resp.Header.Get("Content-Security-Policy")
		if resp.StatusCode != 200 || cd != "attachment; filename="+d["name"].(string) || !strings.Contains(csp, "sandbox") || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: %d %q %q", d["name"], resp.StatusCode, cd, csp)
		}
		if status, _ := cy.get(url); status != 404 {
			t.Fatalf("outsider downloaded: %d", status)
		}
	}
	// A reply to it.
	res := ann.must("send", map[string]any{"conversation_id": id, "content": "see above", "reply_to": msg["id"]})
	_ = res
	hist := ann.must("getMessages", map[string]any{"conversation_id": id})
	msgs := hist["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	rt, _ := last["data"].(map[string]any)["reply_to"].(map[string]any)
	if rt == nil || rt["id"] != msg["id"] || rt["excerpt"] != "Our policies" {
		t.Fatalf("reply: %v", last)
	}
}

func TestBotLibrary(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "helper", "backend": "echo"}})
	upload := func(c *client, bot string, files map[string][]byte) (int, string) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		if err := mw.WriteField("bot", bot); err != nil {
			t.Errorf("mw.WriteField: %v", err)
		}
		for name, data := range files {
			fw, _ := mw.CreateFormFile("files", name)
			if _, err := fw.Write(data); err != nil {
				t.Errorf("fw.Write: %v", err)
			}
		}
		mw.Close()
		req, _ := http.NewRequest("POST", c.ts.URL+"/ui/library/upload", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-Lounge", "1")
		resp, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(resp.Body); err != nil {
			t.Errorf("buf.ReadFrom: %v", err)
		}
		return resp.StatusCode, buf.String()
	}
	if code, out := upload(ann, "helper", map[string][]byte{"faq.md": []byte("# FAQ\nReturns: 30 days."), "pic.png": testPNG(t, 4, 4)}); code != 200 ||
		!strings.Contains(out, "faq.md") || !strings.Contains(out, "not a document") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _ := upload(bo, "helper", map[string][]byte{"x.txt": []byte("hi")}); code != 403 {
		t.Fatalf("someone else's bot: %d", code)
	}
	lib := ann.must("botLibrary", map[string]any{"bot": "helper"})["library"].([]any)
	if len(lib) != 1 {
		t.Fatalf("%v", lib)
	}
	if _, e := bo.rpc("botLibrary", map[string]any{"bot": "helper"}); e == nil {
		t.Fatal("bo listed ann's library")
	}
	d := lib[0].(map[string]any)
	if status, _ := bo.get("/ui/library/helper/" + d["id"].(string)); status != 404 {
		t.Fatalf("bo downloaded: %d", status)
	}
	if status, body := ann.get("/ui/library/helper/" + d["id"].(string)); status != 200 || !strings.Contains(string(body), "Returns: 30 days") {
		t.Fatalf("%d %s", status, body)
	}
	if status, head, _ := ann.download("/ui/library/helper/" + d["id"].(string) + "?name=run.bat"); status != 200 || !strings.Contains(head, "attachment; filename="+d["name"].(string)) {
		t.Fatalf("library download name: %d %q", status, head)
	}
	ann.must("deleteBot", map[string]any{"name": "helper"})
	if len(r.svc.Library("helper")) != 0 {
		t.Fatal("library kept after the bot was deleted")
	}

	// Document readers: admins only; then an RTF reaches the library through Tika.
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "helper", "backend": "echo"}})
	tika := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			if _, err := w.Write([]byte("Apache Tika 3")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		if _, err := w.Write([]byte("Minutes: the budget was approved.")); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer tika.Close()
	reader := map[string]any{"readers": []any{map[string]any{"name": "tika", "kind": "tika", "url": tika.URL}}}
	if _, e := bo.rpc("adminSaveDocReaders", reader); e == nil {
		t.Fatal("a person set document readers")
	}
	if _, e := bo.rpc("adminDocReaders", nil); e == nil {
		t.Fatal("a person listed document readers")
	}
	if code, out := upload(ann, "helper", map[string][]byte{"minutes.rtf": []byte(`{\rtf1 Minutes}`)}); code != 200 || !strings.Contains(out, "need a document reader") {
		t.Fatalf("rtf with no reader: %d %s", code, out)
	}
	ann.must("adminSaveDocReaders", reader)
	if p := ann.must("adminProbeDocReader", map[string]any{"name": "tika", "kind": "tika", "url": tika.URL}); p["ok"] != true {
		t.Fatalf("probe: %v", p)
	}
	if b := ann.must("bootstrap", nil); b["docreaders"] != true {
		t.Fatal("the page isn't told there's a document reader")
	}
	if code, out := upload(ann, "helper", map[string][]byte{"minutes.rtf": []byte(`{\rtf1 Minutes}`)}); code != 200 || !strings.Contains(out, `"reader":"tika"`) {
		t.Fatalf("rtf: %d %s", code, out)
	}
}

func TestSchedulesRPC(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo"}})
	room := ann.must("createRoom", map[string]any{"title": "Team", "visibility": "private", "users": []string{"bo"}, "bots": []string{"parrot"}})
	id := room["id"].(string)
	sc := map[string]any{"conversation_id": id, "bot": "parrot", "task": "Say good morning", "repeat": "weekdays", "time": "08:00", "tz": "America/Los_Angeles", "enabled": true}
	out := bo.must("saveSchedule", sc)
	s := out["schedule"].(map[string]any)
	if s["created_by"] != "bo" || out["when"] != "Weekdays at 08:00" {
		t.Fatalf("%v", out)
	}
	if _, e := cy.rpc("saveSchedule", sc); e == nil {
		t.Fatal("outsider scheduled")
	}
	list := ann.must("listSchedules", map[string]any{"conversation_id": id})["schedules"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["can_edit"] != true { // ann is the first user: an admin
		t.Fatalf("%v", list)
	}
	sc["id"], sc["task"] = s["id"], "Say hi"
	if _, e := cy.rpc("deleteSchedule", map[string]any{"id": s["id"]}); e == nil {
		t.Fatal("outsider deleted")
	}
	// The admin edits it: it still runs as bo.
	out = ann.must("saveSchedule", sc)
	if out["schedule"].(map[string]any)["created_by"] != "bo" {
		t.Fatalf("%v", out)
	}
	bo.must("deleteSchedule", map[string]any{"id": s["id"]})
}
