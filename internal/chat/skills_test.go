package chat

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"mcpserver/internal/llm"
)

func TestSkillsSharing(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	sk, err := svc.SaveSkill(ctx, "bo", false, Skill{Name: "lease-review", Description: "Reviewing a commercial lease", Instructions: "Check the term, rent and renewal clauses."})
	if err != nil || sk.Status != SkillPrivate || sk.Owner != "bo" || sk.Title != "Lease review" {
		t.Fatalf("%v %+v", err, sk)
	}
	for _, bad := range []Skill{
		{Name: "Lease Review", Description: "x", Instructions: "y"},
		{Name: "research", Description: "x", Instructions: "y"},
		{Name: "ok-name", Description: "", Instructions: "y"},
		{Name: "lease-review", Description: "dup", Instructions: "y"},
	} {
		if _, err := svc.SaveSkill(ctx, "bo", false, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	// Someone else can't change it; private skills work only on the owner's bots.
	if _, err := svc.SaveSkill(ctx, "cy", false, sk); err == nil {
		t.Fatal("changed someone else's skill")
	}
	if SkillUsableBy(sk, Bot{Owner: "cy"}) || !SkillUsableBy(sk, Bot{Owner: "bo"}) || SkillUsableBy(sk, Bot{}) {
		t.Fatal("private skill usable by the wrong bots")
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "cybot", Backend: "fake", Owner: "cy", Skills: []string{sk.ID}}); err == nil {
		t.Fatal("put someone's private skill on another's bot")
	}
	// Sharing: asked for, then approved by an admin.
	sk, _ = svc.ShareSkill(ctx, sk.ID, "bo", false, true)
	if sk.Status != SkillPending {
		t.Fatal(sk.Status)
	}
	if _, err := svc.ReviewSkill(ctx, sk.ID, "ann", false, "too vague"); err != nil {
		t.Fatal(err)
	}
	sk, _ = svc.SkillByID(sk.ID)
	if sk.Status != SkillPrivate || sk.ReviewNote != "too vague" {
		t.Fatalf("%+v", sk)
	}
	if _, err := svc.ShareSkill(ctx, sk.ID, "bo", false, true); err != nil {
		t.Fatalf("svc.ShareSkill: %v", err)
	}
	sk, _ = svc.ReviewSkill(ctx, sk.ID, "ann", true, "")
	if sk.Status != SkillShared || !SkillUsableBy(sk, Bot{Owner: "cy"}) || !SkillUsableBy(sk, Bot{}) {
		t.Fatalf("%+v", sk)
	}
	// The owner changes it: back to an admin; an admin's change stays shared.
	sk.Instructions = "Check everything."
	sk, _ = svc.SaveSkill(ctx, "bo", false, sk)
	if sk.Status != SkillPending {
		t.Fatal("a changed shared skill skipped approval")
	}
	ad, _ := svc.SaveSkill(ctx, "ann", true, Skill{Name: "memo", Description: "Client memos", Instructions: "Short."})
	ad, _ = svc.ShareSkill(ctx, ad.ID, "ann", true, true)
	if ad.Status != SkillShared {
		t.Fatal("an admin's share needed approval")
	}
	if err := svc.DeleteSkill(ctx, ad.ID, "bo", false); err == nil {
		t.Fatal("deleted someone else's skill")
	}
	svc.forgetUserSkills(ctx, "bo") // bo's pending skill goes with him
	if _, ok := svc.SkillByID(sk.ID); ok {
		t.Fatal("a deleted person's unshared skill stayed")
	}
}

func TestSkillZip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("demand-letter/SKILL.md")
	if _, err := w.Write([]byte("---\nname: Demand Letter\ndescription: >\n  Drafting a demand letter\n  for unpaid rent\n---\n\n# Demand letters\n\nUse the template.\n")); err != nil {
		t.Fatalf("w.Write: %v", err)
	}
	w, _ = zw.Create("demand-letter/template.md")
	if _, err := w.Write([]byte("Dear {{tenant}},")); err != nil {
		t.Fatalf("w.Write: %v", err)
	}
	w, _ = zw.Create("demand-letter/logo.png")
	if _, err := w.Write([]byte{0x89, 'P', 'N', 'G'}); err != nil {
		t.Fatalf("w.Write: %v", err)
	}
	w, _ = zw.Create("demand-letter/../evil.md")
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatalf("w.Write: %v", err)
	}
	zw.Close()
	sk, skipped, err := ParseSkillZip(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if sk.Name != "demand-letter" || sk.Description != "Drafting a demand letter for unpaid rent" || sk.Title != "Demand letters" ||
		len(sk.Files) != 1 || sk.Files[0].Name != "template.md" || len(skipped) != 1 {
		t.Fatalf("%+v %v", sk, skipped)
	}
	again, _, err := ParseSkillZip(SkillZip(sk))
	if err != nil || again.Name != sk.Name || again.Description != sk.Description || again.Instructions != sk.Instructions || len(again.Files) != 1 {
		t.Fatalf("round trip: %v %+v", err, again)
	}
	if _, _, err := ParseSkillZip([]byte("not a zip")); err == nil {
		t.Fatal("not a zip accepted")
	}
}

func TestSkillInReplies(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		if strings.HasPrefix(req.Messages[0].Content, "You choose which skill") {
			_, request, _ := strings.Cut(lastUser(req), "Request:")
			if strings.Contains(request, "lease") {
				return llm.ChatResponse{Content: "lease-review"}
			}
			return llm.ChatResponse{Content: "NONE"}
		}
		return llm.ChatResponse{Content: "ok"}
	}}
	svc, ctx := newService(t, model)
	lease, _ := svc.SaveSkill(ctx, "ann", true, Skill{Name: "lease-review", Description: "Reviewing a commercial lease", Instructions: "LEASE CHECKLIST: term, rent, renewal.",
		Files: []SkillFile{{Name: "red-flags.md", Text: "Watch for personal guarantees."}}})
	memo, _ := svc.SaveSkill(ctx, "ann", true, Skill{Name: "memo", Description: "Writing a client memo", Instructions: "MEMO FORMAT: summary first."})
	if _, err := svc.ShareSkill(ctx, lease.ID, "ann", true, true); err != nil {
		t.Fatalf("svc.ShareSkill: %v", err)
	}
	if _, err := svc.ShareSkill(ctx, memo.ID, "ann", true, true); err != nil {
		t.Fatalf("svc.ShareSkill: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "saul", Backend: "fake", Skills: []string{lease.ID, memo.ID}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "saul"})

	// Asked for by name.
	res, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "/memo about the Smith matter"})
	sys := model.last().Messages[0].Content
	if !strings.Contains(sys, "MEMO FORMAT") || strings.Contains(sys, "LEASE CHECKLIST") || res.Replies[0].Data["skill"].(map[string]any)["how"] != "asked" {
		t.Fatalf("/memo: %s %v", sys, res.Replies[0].Data["skill"])
	}
	// Picked because it fits, with its files.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "Can you look over this lease for me?"})
	sys = model.last().Messages[0].Content
	if !strings.Contains(sys, "LEASE CHECKLIST") || !strings.Contains(sys, "personal guarantees") || res.Replies[0].Data["skill"].(map[string]any)["name"] != "lease-review" {
		t.Fatalf("matched: %s", sys)
	}
	// Nothing fits: no skill, but the bot knows which it has.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "Good morning!"})
	sys = model.last().Messages[0].Content
	if strings.Contains(sys, "MEMO FORMAT") || strings.Contains(sys, "LEASE CHECKLIST") || res.Replies[0].Data["skill"] != nil || !strings.Contains(sys, "/lease-review (Reviewing a commercial lease)") {
		t.Fatalf("small talk: %s", sys)
	}
}
