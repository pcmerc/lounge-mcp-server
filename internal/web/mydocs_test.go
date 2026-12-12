package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

// upload posts files to a document upload address.
func (c *client) uploadDocs(path string, cloud bool, files map[string]string) (int, map[string]any) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, data := range files {
		fw, _ := mw.CreateFormFile("files", name)
		if _, err := fw.Write([]byte(data)); err != nil {
			c.t.Fatal(err)
		}
	}
	if cloud {
		if err := mw.WriteField("cloud", "1"); err != nil {
			c.t.Fatal(err)
		}
	}
	mw.Close()
	req, _ := http.NewRequest("POST", c.ts.URL+path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Lounge", "1")
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, c.parseJSON(buf.Bytes())
}

func TestMyDocumentsAndCollections(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy") // ann: admin

	// My documents: one OK for cloud models; only mine to see and download.
	st, out := bo.uploadDocs("/ui/mydocs/upload", true, map[string]string{"plan.md": "# Plan\nShip in May."})
	if st != 200 || len(out["added"].([]any)) != 1 {
		t.Fatalf("%d %v", st, out)
	}
	id := out["added"].([]any)[0].(map[string]any)["id"].(string)
	if d := bo.must("myDocs", nil)["docs"].([]any)[0].(map[string]any); d["cloud"] != true {
		t.Fatalf("not marked: %v", d)
	}
	if st, _ := bo.get("/ui/mydocs/" + id); st != 200 {
		t.Fatalf("download: %d", st)
	}
	if st, _ := cy.get("/ui/mydocs/" + id); st != 404 {
		t.Fatalf("cy downloaded bo's document: %d", st)
	}
	if len(cy.must("myDocs", nil)["docs"].([]any)) != 0 {
		t.Fatal("cy sees bo's documents")
	}
	if _, e := cy.rpc("deleteMyDoc", map[string]any{"doc": id}); e == nil {
		t.Fatal("cy deleted bo's document")
	}
	bo.must("setMyDocCloud", map[string]any{"doc": id, "on": false})
	if st, out := bo.uploadDocs("/ui/mydocs/upload", false, map[string]string{"tool.exe": "MZ"}); st != 200 || len(out["problems"].([]any)) != 1 {
		t.Fatalf("an .exe: %v", out)
	}

	// Kinds: admins only.
	if _, e := bo.rpc("adminIngestTypes", nil); e == nil {
		t.Fatal("bo read the admin list")
	}
	types := ann.must("adminIngestTypes", nil)["types"].([]any)
	for _, x := range types {
		if m := x.(map[string]any); m["key"] == "text" {
			m["on"] = false
		}
	}
	ann.must("adminSaveIngestTypes", map[string]any{"types": types})
	if _, out := bo.uploadDocs("/ui/mydocs/upload", false, map[string]string{"x.txt": "hello"}); len(out["problems"].([]any)) != 1 || !strings.Contains(out["problems"].([]any)[0].(string), "accepted") {
		t.Fatalf("text off: %v", out)
	}
	for _, x := range types {
		x.(map[string]any)["on"] = true
	}
	ann.must("adminSaveIngestTypes", map[string]any{"types": types})

	// Collections: admins make them; bo owns it, cy may read.
	if _, e := bo.rpc("adminSaveCollection", map[string]any{"name": "Mine"}); e == nil {
		t.Fatal("bo made a collection")
	}
	c := ann.must("adminSaveCollection", map[string]any{"name": "Policies", "owners": []string{"bo"}, "people": []string{"cy"}})["collection"].(map[string]any)
	cid := c["id"].(string)
	if st, out := cy.uploadDocs("/ui/collections/"+cid+"/upload", false, map[string]string{"a.txt": "x"}); st != 403 {
		t.Fatalf("cy (a reader) added: %d %v", st, out)
	}
	st, out = bo.uploadDocs("/ui/collections/"+cid+"/upload", false, map[string]string{"leave.txt": "20 days of leave"})
	if st != 200 || len(out["added"].([]any)) != 1 {
		t.Fatalf("owner upload: %d %v", st, out)
	}
	doc := out["added"].([]any)[0].(map[string]any)["id"].(string)
	list := cy.must("collections", nil)["collections"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["can_edit"] != false || list[0].(map[string]any)["people"] != nil {
		t.Fatalf("cy's view: %v", list)
	}
	if st, _ := cy.get("/ui/collections/" + cid + "/" + doc); st != 200 {
		t.Fatalf("reader download: %d", st)
	}
	outsider := r.signup(t, "dee")
	if st, _ := outsider.get("/ui/collections/" + cid + "/" + doc); st != 404 {
		t.Fatalf("an outsider downloaded: %d", st)
	}
	if _, e := outsider.rpc("collectionDocs", map[string]any{"collection": cid}); e == nil {
		t.Fatal("an outsider listed the collection")
	}
	if _, e := cy.rpc("setCollectionDocCloud", map[string]any{"collection": cid, "doc": doc, "on": true}); e == nil {
		t.Fatal("a reader marked a document")
	}
	bo.must("setCollectionDocCloud", map[string]any{"collection": cid, "doc": doc, "on": true})
	if _, e := cy.rpc("deleteCollectionDoc", map[string]any{"collection": cid, "doc": doc}); e == nil {
		t.Fatal("a reader deleted a document")
	}
	ann.must("adminDeleteCollection", map[string]any{"collection": cid})
	if len(cy.must("collections", nil)["collections"].([]any)) != 0 {
		t.Fatal("deleted collection listed")
	}
}
