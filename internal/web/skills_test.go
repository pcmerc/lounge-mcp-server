package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"testing"
)

func TestSkillsRPC(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	sk := bo.must("saveSkill", map[string]any{"skill": map[string]any{"name": "lease-review", "description": "Reviewing a lease", "instructions": "Check the term."}})
	id := sk["id"].(string)
	if n := len(cy.must("skills", nil)["skills"].([]any)); n != 0 {
		t.Fatalf("cy sees bo's private skill (%d)", n)
	}
	if _, e := cy.rpc("deleteSkill", map[string]any{"id": id}); e == nil {
		t.Fatal("deleted someone else's skill")
	}
	if code, _ := cy.raw("GET", "/ui/skill-export/"+id, nil); code != 404 {
		t.Fatal("exported someone else's private skill")
	}
	bo.must("shareSkill", map[string]any{"id": id, "share": true})
	if _, e := bo.rpc("reviewSkill", map[string]any{"id": id, "approve": true}); e == nil {
		t.Fatal("a non-admin approved a share")
	}
	if p := ann.must("skills", nil)["pending"]; p != float64(1) {
		t.Fatalf("pending %v", p)
	}
	ann.must("reviewSkill", map[string]any{"id": id, "approve": true})
	if n := len(cy.must("skills", nil)["skills"].([]any)); n != 1 {
		t.Fatal("cy doesn't see the shared skill")
	}
	// Export, then import as cy's own (renamed: names are unique).
	code, data := cy.raw("GET", "/ui/skill-export/"+id, nil)
	if code != 200 {
		t.Fatal(code)
	}
	zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, _ := f.Open()
		w, _ := zw.Create(f.Name)
		b := new(bytes.Buffer)
		if _, err := b.ReadFrom(rc); err != nil {
			t.Fatalf("b.ReadFrom: %v", err)
		}
		if _, err := w.Write(bytes.Replace(b.Bytes(), []byte("name: lease-review"), []byte("name: my-lease-review"), 1)); err != nil {
			t.Fatalf("w.Write: %v", err)
		}
	}
	zw.Close()
	code, out := cy.raw("POST", "/ui/skill-import", buf.Bytes())
	var res struct {
		Skill struct{ Name, Owner, Status string }
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if code != 200 || res.Skill.Name != "my-lease-review" || res.Skill.Owner != "cy" || res.Skill.Status != "private" {
		t.Fatalf("%d %s", code, out)
	}
	if code, _ := cy.raw("POST", "/ui/skill-import", []byte("nope")); code != 400 {
		t.Fatal("bad zip accepted")
	}
	// The "/" list: skills of the bots in a conversation.
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "saul", "backend": "echo", "skills": []string{id}}})
	room := ann.must("createRoom", map[string]any{"title": "Law", "visibility": "public", "bots": []string{"saul"}})["id"].(string)
	here := cy.must("skillsHere", map[string]any{"conversation_id": room})["skills"].([]any)
	if len(here) != 1 || here[0].(map[string]any)["name"] != "lease-review" {
		t.Fatalf("%v", here)
	}
	// A bot's skills, for its profile: for those who can see the bot.
	got := bo.must("botSkills", map[string]any{"bot": "saul"})["skills"].([]any)
	if len(got) != 1 || got[0].(map[string]any)["name"] != "lease-review" {
		t.Fatalf("%v", got)
	}
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "hidden", "backend": "echo", "access": map[string]any{"restricted": true}, "skills": []string{id}}})
	if _, e := cy.rpc("botSkills", map[string]any{"bot": "hidden"}); e == nil {
		t.Fatal("cy saw the skills of a bot that isn't shown to them")
	}
}
