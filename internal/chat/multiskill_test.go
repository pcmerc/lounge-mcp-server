package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

func TestLeadingSlashes(t *testing.T) {
	for in, want := range map[string]string{
		"/lease-review /client-memo sum this up": "lease-review client-memo",
		"  /a-b\n/c-d please":                    "a-b c-d",
		"/one-x /one-x /two-y":                   "one-x two-y",
		"sum this /lease-review":                 "",
		"/research /memo-x go":                   "research memo-x",
	} {
		if got := strings.Join(leadingSlashes(in), " "); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Several /names at the start: up to three of the bot's skills, in order;
// others' skills and unknown names don't count.
func TestPickSeveralSkills(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	var ids []string
	for _, n := range []string{"lease-review", "client-memo", "tone-check", "extra-one"} {
		sk, err := svc.SaveSkill(ctx, "ann", false, Skill{Name: n, Description: "About " + n, Instructions: "Do " + n + "."})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sk.ID)
	}
	cys, _ := svc.SaveSkill(ctx, "cy", false, Skill{Name: "cys-skill", Description: "d", Instructions: "Cy's secret instructions."})
	b := Bot{Name: "saul", Owner: "ann", Backend: "fake", Skills: append(ids, cys.ID)}
	msg := func(text string) []Message {
		return []Message{{Kind: MsgMessage, AuthorKind: KindUser, AuthorID: "ann", Content: text}}
	}

	use := svc.pickSkill(ctx, b, nil, msg("/client-memo /cys-skill /lease-review /tone-check /extra-one summarise"))
	var got []string
	for _, sk := range use.all() {
		got = append(got, sk.Name)
	}
	if strings.Join(got, " ") != "client-memo lease-review tone-check" {
		t.Fatalf("%v", got)
	}
	p := skillPrompt(use)
	if !strings.Contains(p, "/client-memo /lease-review /tone-check") || strings.Contains(p, "Cy's secret") || !strings.Contains(p, "Do tone-check.") {
		t.Fatal(p)
	}
	// Three is as many as a reply may use: no load_skill then.
	set := map[string]tools.Tool{}
	svc.skillTools(b, &Conversation{ID: "c"}, newTurnSkills(use, svc.botSkills(b)), nil, "", set, nil)
	if set["load_skill"] != nil {
		t.Fatal("load_skill offered with three in use")
	}
}

// load_skill: only the bot's own usable skills, up to three per reply, and
// not at all when it's switched off for the bot.
func TestLoadSkill(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	var ids []string
	for _, n := range []string{"lease-review", "client-memo", "tone-check", "extra-one"} {
		sk, _ := svc.SaveSkill(ctx, "ann", false, Skill{Name: n, Description: "About " + n, Instructions: "Do " + n + ".",
			Files: []SkillFile{{Name: "ref.md", Text: n + " reference"}}})
		ids = append(ids, sk.ID)
	}
	cys, _ := svc.SaveSkill(ctx, "cy", false, Skill{Name: "cys-skill", Description: "d", Instructions: "Cy's secret instructions."})
	b := Bot{Name: "saul", Owner: "ann", Backend: "fake", Skills: append(ids, cys.ID)}
	own := svc.botSkills(b)
	first := own[0]
	ts := newTurnSkills(skillUse{Skill: &first, How: "matched"}, own)
	set := map[string]tools.Tool{}
	svc.skillTools(b, &Conversation{ID: "c"}, ts, nil, "write a memo", set, nil)
	load, ok := set["load_skill"].(*loadSkillTool)
	if !ok {
		t.Fatal("no load_skill")
	}
	if d := load.Description(); strings.Contains(d, "cys-skill") || !strings.Contains(d, "client-memo") {
		t.Fatal(d)
	}
	run := func(name string) (string, error) {
		r, err := load.RunJSON(ctx, json.RawMessage(`{"name":"`+name+`"}`))
		return r.Output, err
	}
	if _, err := run("cys-skill"); err == nil {
		t.Fatal("loaded someone else's private skill")
	}
	if _, err := run("../etc"); err == nil {
		t.Fatal("loaded nonsense")
	}
	out, err := run("/client-memo")
	if err != nil || !strings.Contains(out, "Do client-memo.") {
		t.Fatalf("%q %v", out, err)
	}
	// Its files can be read now, and SKILL.md is its instructions.
	f := set["skill_file"].(*skillFileTool)
	if r, err := f.RunJSON(ctx, json.RawMessage(`{"skill":"client-memo","name":"ref.md"}`)); err != nil || !strings.Contains(r.Output, "client-memo reference") {
		t.Fatalf("%v %v", r, err)
	}
	if r, err := f.RunJSON(ctx, json.RawMessage(`{"skill":"client-memo","name":"SKILL.md"}`)); err != nil || !strings.Contains(r.Output, "Do client-memo.") {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := f.RunJSON(ctx, json.RawMessage(`{"skill":"tone-check","name":"ref.md"}`)); err == nil || !strings.Contains(err.Error(), "load it first") {
		t.Fatalf("read a skill not in use: %v", err)
	}
	if _, err := run("tone-check"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("extra-one"); err == nil {
		t.Fatal("a fourth skill in one reply")
	}
	first2, all := ts.data()
	if first2["name"] != first.Name || len(all) != 3 || all[1]["how"] != "loaded" {
		t.Fatalf("%v %v", first2, all)
	}
	// Switched off for the bot: no load_skill.
	b.NoSkillLoading = true
	set = map[string]tools.Tool{}
	svc.skillTools(b, &Conversation{ID: "c"}, newTurnSkills(skillUse{}, own), nil, "", set, nil)
	if set["load_skill"] != nil {
		t.Fatal("load_skill offered when switched off")
	}
}

// A whole reply: the person asks for two skills; the bot loads a third
// itself; the message says all three were used.
func TestSeveralSkillsInAReply(t *testing.T) {
	var sawTwo, offered bool
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		sys := req.Messages[0].Content
		sawTwo = sawTwo || (strings.Contains(sys, "Do lease-review.") && strings.Contains(sys, "Do client-memo."))
		for _, tl := range req.Tools {
			offered = offered || (tl.Name == "load_skill" && strings.Contains(tl.Description, "tone-check"))
		}
		if req.Messages[len(req.Messages)-1].Role == llm.RoleTool {
			return llm.ChatResponse{Content: "Here's the memo."}
		}
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "l1", Name: "load_skill", Arguments: json.RawMessage(`{"name":"tone-check"}`)}}}
	}}
	svc, ctx := newService(t, model)
	var ids []string
	for _, n := range []string{"lease-review", "client-memo", "tone-check"} {
		sk, _ := svc.SaveSkill(ctx, "ann", false, Skill{Name: n, Description: "About " + n, Instructions: "Do " + n + "."})
		ids = append(ids, sk.ID)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "saul", Owner: "ann", Backend: "fake", Skills: ids}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"saul"}})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "/lease-review /client-memo sum up the lease"})
	if err != nil || len(res.Replies) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	if !sawTwo || !offered {
		t.Fatalf("both in the prompt: %v; load_skill offered: %v", sawTwo, offered)
	}
	b, _ := json.Marshal(res.Replies[0].Data["skills"])
	var all []map[string]any
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if len(all) != 3 || all[2]["name"] != "tone-check" || all[2]["how"] != "loaded" {
		t.Fatalf("%#v", res.Replies[0].Data["skills"])
	}
}
