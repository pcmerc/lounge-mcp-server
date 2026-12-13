package web

import (
	"strings"
	"testing"
)

// TestCodeImages: people see only the images offered to them, can start
// only in those, and only a session's starter (or an admin) changes its image.
func TestCodeImages(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")
	cy := r.signup(t, "cy")
	ds := ann.must("adminSaveGroup", map[string]any{"name": "Data", "members": []string{"cy"}})
	cfg := map[string]any{"endpoint": "tcp://127.0.0.1:1", "who": "everyone", "image": "python:3.12", "images": []map[string]any{
		{"name": "Go 1.20", "image": "golang:1.20"},
		{"name": "Python 3.12", "image": "python:3.12"},
		{"name": "Jupyter", "image": "jupyter/scipy:1", "groups": []string{ds["id"].(string)}},
	}}
	if _, e := bo.rpc("adminSaveCodeConfig", map[string]any{"config": cfg, "enabled": true}); e == nil {
		t.Fatal("non-admin saved the settings")
	}
	saved := ann.must("adminSaveCodeConfig", map[string]any{"config": cfg, "enabled": true})["config"].(map[string]any)
	if saved["image"] != "python:3.12" || len(saved["images"].([]any)) != 3 {
		t.Fatalf("saved: %v", saved)
	}
	bad := map[string]any{"who": "everyone", "images": []map[string]any{{"image": "x; rm -rf /"}}}
	if _, e := ann.rpc("adminSaveCodeConfig", map[string]any{"config": bad}); e == nil {
		t.Fatal("a bad image name was saved")
	}
	room := ann.must("createRoom", map[string]any{"title": "Code", "visibility": "public", "users": []string{"bo", "cy"}})["id"].(string)
	imagesOf := func(c *client) (string, string) {
		st := c.must("codeStatus", map[string]any{"conversation_id": room})
		var l []string
		for _, im := range st["images"].([]any) {
			m := im.(map[string]any)
			if m["groups"] != nil {
				t.Fatalf("who else may use an image is shown: %v", m)
			}
			l = append(l, m["name"].(string)+"="+m["image"].(string))
		}
		return strings.Join(l, ","), st["image"].(string)
	}
	if l, def := imagesOf(bo); l != "Go 1.20=golang:1.20,Python 3.12=python:3.12" || def != "python:3.12" {
		t.Fatalf("bo: %s (%s)", l, def)
	}
	if l, _ := imagesOf(cy); !strings.Contains(l, "jupyter/scipy:1") {
		t.Fatalf("cy: %s", l)
	}
	if l, _ := imagesOf(ann); !strings.Contains(l, "jupyter/scipy:1") {
		t.Fatalf("ann: %s", l)
	}
	for _, img := range []string{"jupyter/scipy:1", "alpine:latest"} {
		if _, e := bo.rpc("startCode", map[string]any{"conversation_id": room, "source": map[string]any{"kind": "empty"}, "image": img}); e == nil {
			t.Fatalf("bo started in %s", img)
		}
	}
	st := cy.must("startCode", map[string]any{"conversation_id": room, "source": map[string]any{"kind": "empty"}, "image": "jupyter/scipy:1"})
	if s := st["session"].(map[string]any); s["image"] != "jupyter/scipy:1" {
		t.Fatalf("session: %v", s)
	}
	// Bo didn't start it: no changing its image.
	if _, e := bo.rpc("codeChangeImage", map[string]any{"conversation_id": room, "image": "golang:1.20"}); e == nil || !strings.Contains(e.Message, "Only whoever started") {
		t.Fatalf("bo changed the image: %v", e)
	}
	// Admins may pull only listed images.
	if res := ann.must("adminPullCodeImage", map[string]any{"image": "evil/miner:latest"}); res["ok"] != false || !strings.Contains(res["error"].(string), "listed") {
		t.Fatalf("pulled an unlisted image: %v", res)
	}
	if _, e := bo.rpc("adminPullCodeImage", map[string]any{"image": "golang:1.20"}); e == nil {
		t.Fatal("non-admin pulled an image")
	}
}
