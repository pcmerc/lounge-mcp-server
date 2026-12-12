package web

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"mcpserver/internal/chat"
)

func init() { chat.SpendIterations = 1000 } // keep tests fast

func TestSpendingWeb(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo")
	if st := ann.must("spendStatus", nil); st["set_up"] != false {
		t.Fatalf("%v", st)
	}
	if _, e := ann.rpc("spendData", nil); e == nil || !strings.Contains(e.Message, "locked") {
		t.Fatalf("%v", e)
	}
	ann.must("spendSetUp", map[string]any{"passphrase": "correct horse battery"})
	read := func(c *client, name, body string, fields map[string]string) (int, map[string]any) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for k, v := range fields {
			if err := mw.WriteField(k, v); err != nil {
				t.Errorf("mw.WriteField: %v", err)
			}
		}
		fw, _ := mw.CreateFormFile("file", name)
		if _, err := fw.Write([]byte(body)); err != nil {
			t.Errorf("fw.Write: %v", err)
		}
		mw.Close()
		req, _ := http.NewRequest("POST", c.ts.URL+"/ui/spend/read", &b)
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
		return resp.StatusCode, out
	}
	code, out := read(ann, "bank.csv", "Date,Description,Amount\n03/01/2026,SAFEWAY,-50.00\n03/02/2026,NETFLIX,-15.49\n", map[string]string{"account": "Checking"})
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	pv := out["preview"].(map[string]any)
	if code, _ := read(bo, "bank.csv", "x", nil); code != 400 {
		t.Fatalf("bo read a file with nothing set up: %d", code)
	}
	if _, e := bo.rpc("spendAddFile", map[string]any{"id": pv["id"]}); e == nil {
		t.Fatal("bo added ann's file")
	}
	if got := ann.must("spendAddFile", map[string]any{"id": pv["id"]}); got["added"].(float64) != 2 {
		t.Fatalf("%v", got)
	}
	rep := ann.must("spendReport", nil)
	if len(rep["months"].([]any)) != 1 {
		t.Fatalf("%v", rep)
	}
	ann.must("spendLock", nil)
	if _, e := ann.rpc("spendReport", nil); e == nil {
		t.Fatal("read while locked")
	}
	if _, e := ann.rpc("spendUnlock", map[string]any{"passphrase": "nope nope nope"}); e == nil {
		t.Fatal("wrong passphrase")
	}
	ann.must("spendUnlock", map[string]any{"passphrase": "correct horse battery"})
	// Signing out locks it.
	me := ann.must("bootstrap", nil)["me"].(map[string]any)["id"].(string)
	ann.post("/ui/auth/logout", nil)
	if r.svc.GetSpendStatus(me).Unlocked {
		t.Fatal("still open after signing out")
	}
	if _, e := bo.rpc("spendDelete", map[string]any{"confirm": "nope"}); e == nil {
		t.Fatal("deleted without confirming")
	}
}
