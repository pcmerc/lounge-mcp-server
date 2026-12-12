package web

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

func b64rand(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

func pubKey() string {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

func (c *client) raw(method, path string, body []byte) (int, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.ts.URL+path, bytes.NewReader(body))
	req.Header.Set("X-Lounge", "1")
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestSealedFiles(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	keys := map[string]string{}
	for name, c := range map[string]*client{"ann": ann, "bo": bo} {
		k := c.must("setE2EKey", map[string]any{"public": pubKey(), "wrapped": map[string]any{"salt": b64rand(16), "iter": 600000, "iv": b64rand(12), "ct": b64rand(154)}})
		keys[name] = k["key_id"].(string)
	}
	dm := ann.must("openDirect", map[string]any{"kind": "user", "id": "bo"})["id"].(string)
	blob := bytes.Repeat([]byte{7}, 5000)
	if code, _ := ann.raw("POST", "/ui/e2e-file?conversation_id="+dm, blob); code != 400 {
		t.Fatalf("upload to a plain chat: %d", code)
	}
	env := func(u string) map[string]any {
		return map[string]any{"key_id": keys[u], "epk": pubKey(), "salt": b64rand(16), "iv": b64rand(12), "ct": b64rand(48)}
	}
	ann.must("enableE2E", map[string]any{"conversation_id": dm, "envelopes": map[string]any{"ann": env("ann"), "bo": env("bo")}})

	if code, _ := cy.raw("POST", "/ui/e2e-file?conversation_id="+dm, blob); code != 404 {
		t.Fatalf("outsider uploaded: %d", code)
	}
	code, out := ann.raw("POST", "/ui/e2e-file?conversation_id="+dm, blob)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	var up struct{ ID string }
	if err := json.Unmarshal(out, &up); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if code, _ := bo.raw("GET", "/ui/e2e-file/"+dm+"/"+up.ID, nil); code != 404 {
		t.Fatal("an unsent upload could be downloaded")
	}
	payload := map[string]any{"v": 1, "iv": b64rand(12), "ct": b64rand(64)}
	if _, e := ann.rpc("sendEncrypted", map[string]any{"conversation_id": dm, "payload": payload, "files": []string{"00000000-0000-4000-8000-000000000000"}}); e == nil {
		t.Fatal("sent a file that was never uploaded")
	}
	msg := ann.must("sendEncrypted", map[string]any{"conversation_id": dm, "payload": payload, "files": []string{up.ID}})["message"].(map[string]any)
	code, got := bo.raw("GET", "/ui/e2e-file/"+dm+"/"+up.ID, nil)
	if code != 200 || !bytes.Equal(got, blob) {
		t.Fatalf("bo's download: %d (%d bytes)", code, len(got))
	}
	if code, _ := cy.raw("GET", "/ui/e2e-file/"+dm+"/"+up.ID, nil); code != 404 {
		t.Fatal("outsider downloaded")
	}
	// Used once: sending it again fails.
	if _, e := ann.rpc("sendEncrypted", map[string]any{"conversation_id": dm, "payload": payload, "files": []string{up.ID}}); e == nil {
		t.Fatal("the same upload sent twice")
	}
	ann.must("deleteMessage", map[string]any{"conversation_id": dm, "message_id": msg["id"]})
	if code, _ := bo.raw("GET", "/ui/e2e-file/"+dm+"/"+up.ID, nil); code != 404 {
		t.Fatal("the file outlived its message")
	}
}
