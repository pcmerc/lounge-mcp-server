package web

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/imagegen/sdfake"
	"mcpserver/internal/videogen/comfyfake"
)

func waitVideo(t *testing.T, c *client, conv any, after string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		msgs := c.must("getMessages", map[string]any{"conversation_id": conv})["messages"].([]any)
		for i := len(msgs) - 1; i >= 0; i-- {
			if d, ok := msgs[i].(map[string]any)["data"].(map[string]any); ok && d["images"] != nil {
				img := d["images"].([]any)[0].(map[string]any)
				if img["media"] == "video" && img["id"] != after {
					return img
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no video posted")
	return nil
}

func TestVideos(t *testing.T) {
	r := newRig(t)
	cf := comfyfake.New(t)
	cf.APIKey = "k3y"
	sd := sdfake.New(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy") // ann is admin

	gen := map[string]any{"name": "gpu", "url": cf.URL, "preset": "wan22_5b", "api_key": "k3y"}
	if _, e := bo.rpc("saveVideoBackend", gen); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin saved a video generator: %+v", e)
	}
	saved := ann.must("saveVideoBackend", gen)
	if saved["has_api_key"] != true || saved["api_key"] != nil || saved["frames"] != 121.0 {
		t.Fatalf("saved: %v", saved)
	}
	// Probing without retyping the key uses the saved one.
	probe := ann.must("probeVideoBackend", map[string]any{"name": "gpu", "url": cf.URL, "preset": "wan22_5b"})
	res := probe["result"].(map[string]any)
	if probe["ok"] != true || res["gpu"] == nil || len(res["models"].([]any)) == 0 {
		t.Fatalf("probe: %v", probe)
	}
	if _, e := bo.rpc("probeVideoBackend", gen); e == nil {
		t.Fatal("non-admin probed")
	}
	admin := ann.must("listVideoBackends", nil)
	user := bo.must("listVideoBackends", nil)["backends"].([]any)[0].(map[string]any)
	if admin["backends"].([]any)[0].(map[string]any)["url"] != cf.URL || user["url"] != nil || user["can_animate"] != true || len(admin["presets"].([]any)) != 2 {
		t.Fatalf("views: admin=%v user=%v", admin, user)
	}
	if boot := bo.must("bootstrap", nil)["videos"].(map[string]any); boot["enabled"] != true || len(boot["generators"].([]any)) != 1 {
		t.Fatalf("bootstrap: %v", boot)
	}

	room := ann.must("createRoom", map[string]any{"title": "Cinema", "visibility": "private", "users": []string{"bo"}})
	job := bo.must("generateVideo", map[string]any{"conversation_id": room["id"], "prompt": "a lighthouse in a storm"})
	if job["queued"] != true {
		t.Fatalf("job: %v", job)
	}
	clip := waitVideo(t, ann, room["id"], "")
	if clip["prompt"] != "a lighthouse in a storm" || clip["format"] != "mp4" {
		t.Fatalf("clip: %v", clip)
	}
	path := "/ui/media/" + room["id"].(string) + "/" + clip["id"].(string) + ".mp4"
	req, _ := http.NewRequest(http.MethodGet, r.ts.URL+path, nil)
	req.Header.Set("Range", "bytes=0-11")
	for _, c := range bo.c.Jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("range request: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if status, body := bo.get(path); status != 200 || !bytes.Equal(body, comfyfake.Clip) {
		t.Fatalf("fetch: %d", status)
	}
	if status, _ := cy.get(path); status != 404 {
		t.Fatalf("outsider fetched a private clip: %d", status)
	}
	if _, e := cy.rpc("generateVideo", map[string]any{"conversation_id": room["id"], "prompt": "x"}); e == nil {
		t.Fatal("outsider made a video in a private room")
	}

	// Animate a picture from the room.
	ann.must("saveImageBackend", map[string]any{"name": "studio", "url": sd.URL})
	bo.must("generateImage", map[string]any{"conversation_id": room["id"], "prompt": "a cat on a sofa"})
	var picID string
	deadline := time.Now().Add(3 * time.Second)
	for picID == "" && time.Now().Before(deadline) {
		for _, m := range bo.must("listImages", map[string]any{"conversation_id": room["id"]})["images"].([]any) {
			img := m.(map[string]any)["image"].(map[string]any)
			if img["media"] == nil {
				picID = img["id"].(string)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	bo.must("generateVideo", map[string]any{"conversation_id": room["id"], "from_image": picID, "prompt": "the cat yawns"})
	clip = waitVideo(t, ann, room["id"], clip["id"].(string))
	if clip["from"] != picID || clip["prompt"] != "the cat yawns" {
		t.Fatalf("animated: %v", clip)
	}

	// Jobs: listed while running; only the owner or an admin can stop them.
	cf.Configure(func(s *comfyfake.Server) { s.Gate = make(chan struct{}) })
	defer close(cf.Gate)
	job = bo.must("generateVideo", map[string]any{"conversation_id": room["id"], "prompt": "slow"})["job"].(map[string]any)
	jobs := ann.must("videoJobs", map[string]any{"conversation_id": room["id"]})["jobs"].([]any)
	if len(jobs) != 1 || jobs[0].(map[string]any)["author_id"] != bo.must("bootstrap", nil)["me"].(map[string]any)["id"] {
		t.Fatalf("jobs: %v", jobs)
	}
	if _, e := cy.rpc("videoJobs", map[string]any{"conversation_id": room["id"]}); e == nil {
		t.Fatal("outsider listed jobs")
	}
	ann.must("cancelVideo", map[string]any{"conversation_id": room["id"], "job_id": job["id"]}) // admin
	deadline = time.Now().Add(3 * time.Second)
	for len(ann.must("videoJobs", map[string]any{"conversation_id": room["id"]})["jobs"].([]any)) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("job not stopped")
		}
		time.Sleep(20 * time.Millisecond)
	}
	msgs := ann.must("getMessages", map[string]any{"conversation_id": room["id"]})["messages"].([]any)
	if last := msgs[len(msgs)-1].(map[string]any)["content"].(string); !strings.Contains(last, "was stopped") {
		t.Fatalf("last message %q", last)
	}
}
