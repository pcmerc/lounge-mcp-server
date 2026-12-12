package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"

	"mcpserver/internal/docreader"
)

func TestLibraryReportAndPages(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "helper", "backend": "echo"}})
	scan, _ := os.ReadFile("../docs/testdata/scanned.pdf")
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("bot", "helper"); err != nil {
		t.Fatalf("mw.WriteField: %v", err)
	}
	fw, _ := mw.CreateFormFile("files", "scan.pdf")
	if _, err := fw.Write(scan); err != nil {
		t.Fatalf("fw.Write: %v", err)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", ann.ts.URL+"/ui/library/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Lounge", "1")
	resp, err := ann.c.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%v %v", resp, err)
	}
	resp.Body.Close()

	rep := ann.must("libraryReport", map[string]any{"bot": "helper"})
	lib := rep["library"].([]any)
	d := lib[0].(map[string]any)
	q := d["quality"].(map[string]any)
	if len(lib) != 1 || q["grade"] == "good" || !strings.Contains(q["issues"].([]any)[0].(string), "1 of 2 pages") {
		t.Fatalf("%v", rep)
	}
	id := d["id"].(string)
	if _, e := bo.rpc("libraryReport", map[string]any{"bot": "helper"}); e == nil {
		t.Fatal("bo saw ann's report card")
	}
	pg := ann.must("libraryPage", map[string]any{"bot": "helper", "id": id, "page": 1})
	if pg["pages"].(float64) != 2 || !strings.Contains(pg["text"].(string), "thirty days") {
		t.Fatalf("%v", pg)
	}
	if _, e := bo.rpc("libraryPage", map[string]any{"bot": "helper", "id": id, "page": 1}); e == nil {
		t.Fatal("bo read a page")
	}
	if status, _ := bo.get("/ui/library/helper/" + id + "/page/1"); status != 404 {
		t.Fatalf("bo saw a page: %d", status)
	}
	if status, _ := ann.get("/ui/library/helper/" + id + "/page/0"); status != 404 {
		t.Fatalf("page 0: %d", status)
	}
	if docreader.CanRender() {
		resp, err := ann.c.Get(ann.ts.URL + "/ui/library/helper/" + id + "/page/2")
		if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" ||
			resp.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("%v %v", resp, err)
		}
		resp.Body.Close()
	}
	// Read again: no readers, so the same, in the same place.
	again := ann.must("rereadLibraryDoc", map[string]any{"bot": "helper", "id": id})
	if lib := again["library"].([]any); len(lib) != 1 || lib[0].(map[string]any)["id"] == id {
		t.Fatalf("%v", again)
	}
}
