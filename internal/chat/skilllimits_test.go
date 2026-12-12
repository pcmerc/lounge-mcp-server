package chat

import (
	"fmt"
	"testing"
)

func TestShortlistSkills(t *testing.T) {
	var have []Skill
	for i := 0; i < 40; i++ {
		have = append(have, Skill{ID: fmt.Sprint(i), Name: fmt.Sprintf("filler-%d", i), Description: "Something about gardening and plants"})
	}
	have = append(have,
		Skill{ID: "a", Name: "pr-review", Description: "Reviewing pull requests for bugs and style"},
		Skill{ID: "b", Name: "release-notes", Description: "Writing release notes from merged pull requests"})
	got := shortlistSkills(have, "Can you review this pull request?", 5)
	if len(got) != 2 || got[0].ID != "a" {
		t.Fatalf("%+v", got)
	}
	if got := shortlistSkills(have, "What's the weather like?", 5); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if got := shortlistSkills(have[:3], "anything", 5); len(got) != 3 { // few skills: all of them
		t.Fatalf("%+v", got)
	}
}

func TestSkillLimits(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	if l := svc.SkillLimits(); l.PerBot != 200 || l.Shortlist != 15 {
		t.Fatalf("%+v", l)
	}
	for _, bad := range []SkillLimits{{PerBot: 1001}, {PerBot: -1}, {Shortlist: 2}, {Shortlist: 51}} {
		if err := svc.SaveSkillLimits(ctx, bad); err == nil {
			t.Fatalf("saved %+v", bad)
		}
	}
	var ids []string
	for i := 0; i < 4; i++ {
		sk, err := svc.SaveSkill(ctx, "ad", true, Skill{Name: fmt.Sprintf("s-%d", i), Description: "d", Instructions: "i"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sk.ID)
	}
	if err := svc.SaveSkillLimits(ctx, SkillLimits{PerBot: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "many", Backend: "fake", Owner: "ad", Skills: ids}); err == nil {
		t.Fatal("a bot got more skills than the limit")
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "few", Backend: "fake", Owner: "ad", Skills: ids[:3]}); err != nil {
		t.Fatal(err)
	}
}
