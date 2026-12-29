package web

import (
	"bytes"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return b.Bytes()
}

// share posts pictures to a conversation like the browser does.
func (c *client) share(convID, caption string, files map[string][]byte) (int, map[string]any) {
	c.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("conversation_id", convID); err != nil {
		c.t.Fatal(err)
	}
	if err := mw.WriteField("content", caption); err != nil {
		c.t.Fatal(err)
	}
	for name, data := range files {
		fw, _ := mw.CreateFormFile("files", name)
		if _, err := fw.Write(data); err != nil {
			c.t.Fatal(err)
		}
	}
	mw.Close()
	req, _ := http.NewRequest("POST", c.ts.URL+"/ui/upload", &body)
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

func TestSharePictures(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Trip", "visibility": "private", "users": []string{"bo"}})
	id := room["id"].(string)

	// Two pictures and a caption: one message.
	code, out := bo.share(id, "From the hike!", map[string][]byte{"a.png": testPNG(t, 30, 20), "b.png": testPNG(t, 10, 10)})
	if code != 200 {
		t.Fatalf("share: %d %v", code, out)
	}
	msg := out["message"].(map[string]any)
	imgs := msg["data"].(map[string]any)["images"].([]any)
	first := imgs[0].(map[string]any)
	if msg["content"] != "From the hike!" || len(imgs) != 2 || first["source"] != "upload" || first["format"] != "png" || first["width"] == nil {
		t.Fatalf("message: %v", msg)
	}
	// Members can see it, with the right type; outsiders can't.
	url := "/ui/media/" + id + "/" + first["id"].(string) + ".png"
	resp, err := ann.c.Get(ann.ts.URL + url)
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("member fetch: %v %v", resp.StatusCode, err)
	}
	resp.Body.Close()
	if status, _ := cy.get(url); status != 404 {
		t.Fatalf("outsider fetched: %d", status)
	}
	// No caption is fine. Outsiders and wrong files are refused, and nothing is left behind.
	if code, out := ann.share(id, "", map[string][]byte{"c.png": testPNG(t, 8, 8)}); code != 200 {
		t.Fatalf("no caption: %d %v", code, out)
	}
	if code, _ := cy.share(id, "hi", map[string][]byte{"x.png": testPNG(t, 5, 5)}); code != 404 {
		t.Fatalf("outsider shared into a private room: %d", code)
	}
	code, out = bo.share(id, "", map[string][]byte{"ok.png": testPNG(t, 5, 5), "broken.png": []byte("\x00\x01binary, not a picture")})
	if code != 400 || !strings.Contains(out["error"].(string), "broken.png") {
		t.Fatalf("bad file: %d %v", code, out)
	}
	if code, out := bo.share(id, "", map[string][]byte{"IMG_1234.HEIC": []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00")}); code != 400 || !strings.Contains(out["error"].(string), "HEIC") {
		t.Fatalf("heic: %d %v", code, out)
	}
	shared := ann.must("listImages", map[string]any{"conversation_id": id})["images"].([]any)
	if len(shared) != 3 {
		t.Fatalf("slideshow should have 3 pictures (none from the failed upload): %d", len(shared))
	}
	if shared[0].(map[string]any)["caption"] != "From the hike!" {
		t.Fatalf("slideshow caption: %v", shared[0])
	}

	// Bots are told a photo was shared.
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "echoey", "backend": "echo"}})
	dm := ann.must("openDirect", map[string]any{"kind": "bot", "id": "echoey"})
	if code, out := ann.share(dm["id"].(string), "what do you think?", map[string][]byte{"d.png": testPNG(t, 6, 6)}); code != 200 {
		t.Fatalf("share to bot: %d %v", code, out)
	}
	var reply string
	for deadline := time.Now().Add(3 * time.Second); reply == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for _, m := range ann.must("getMessages", map[string]any{"conversation_id": dm["id"]})["messages"].([]any) {
			if mm := m.(map[string]any); mm["author_id"] == "echoey" {
				reply = mm["content"].(string)
			}
		}
	}
	if !strings.Contains(reply, "[shared a photo]") || !strings.Contains(reply, "what do you think?") {
		t.Fatalf("bot saw: %q", reply)
	}
}

func TestBotsSeePhotos(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	waitReply := func(convID, bot string, n int) string {
		t.Helper()
		var got []string
		for deadline := time.Now().Add(3 * time.Second); len(got) < n && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			got = nil
			for _, m := range ann.must("getMessages", map[string]any{"conversation_id": convID})["messages"].([]any) {
				if mm := m.(map[string]any); mm["author_id"] == bot && mm["kind"] == "message" {
					got = append(got, mm["content"].(string))
				}
			}
		}
		if len(got) < n {
			t.Fatalf("%s didn't reply", bot)
		}
		return got[n-1]
	}

	// Its own model sees the photo.
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "eyes", "backend": "echo", "vision": "direct"}})
	dm := ann.must("openDirect", map[string]any{"kind": "bot", "id": "eyes"})["id"].(string)
	ann.share(dm, "what is it?", map[string][]byte{"p.png": testPNG(t, 20, 20)})
	if got := waitReply(dm, "eyes", 1); !strings.Contains(got, "(saw 1 picture(s))") {
		t.Fatalf("direct: %q", got)
	}

	// A text-only bot gets a description from a vision model (echo plays both parts here).
	if _, e := ann.rpc("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "words", "backend": "echo", "vision": "describe"}}); e == nil {
		t.Fatal("describe without a vision model accepted")
	}
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "words", "backend": "echo", "vision": "describe", "vision_model": "gemma3:4b"}})
	dm2 := ann.must("openDirect", map[string]any{"kind": "bot", "id": "words"})["id"].(string)
	_, out := ann.share(dm2, "look!", map[string][]byte{"q.png": testPNG(t, 20, 20)})
	got := waitReply(dm2, "words", 1)
	if !strings.Contains(got, "[shared a photo: echo: Describe this photo") || strings.HasSuffix(got, "(saw 1 picture(s))") { // the bot itself got text only
		t.Fatalf("describe: %q", got)
	}
	img := out["message"].(map[string]any)["data"].(map[string]any)["images"].([]any)[0].(map[string]any)
	d := ann.must("photoDescription", map[string]any{"conversation_id": dm2, "image_id": img["id"]})
	if !strings.HasPrefix(d["description"].(string), "echo: Describe this photo") {
		t.Fatalf("saved description: %v", d)
	}
	// Later turns reuse the description instead of describing again.
	ann.must("send", map[string]any{"conversation_id": dm2, "content": "and now?"})
	waitReply(dm2, "words", 2)
}
