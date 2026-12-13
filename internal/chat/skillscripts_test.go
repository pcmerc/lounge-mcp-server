package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/media"
	"mcpserver/internal/tools"
)

func TestSkillToolsOffered(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	sk := &Skill{Name: "calc", Files: []SkillFile{{Name: "scripts/add.py", Text: "print(1)"}, {Name: "ref.md", Text: "a\nb"}}}
	set := map[string]tools.Tool{}
	defs := svc.skillTools(Bot{Name: "b"}, &Conversation{ID: "c"}, newTurnSkills(skillUse{Skill: sk}, nil), nil, "", set, nil)
	if len(defs) != 1 || defs[0].Name != "skill_file" { // scripts are off by default
		t.Fatalf("%+v", defs)
	}
	out, err := set["skill_file"].(*skillFileTool).RunJSON(ctx, json.RawMessage(`{"name":"ref.md"}`))
	if err != nil || !strings.Contains(out.Output, "2  b") {
		t.Fatalf("%q %v", out.Output, err)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureSkillScripts: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	set = map[string]tools.Tool{}
	if defs = svc.skillTools(Bot{Name: "b"}, &Conversation{ID: "c"}, newTurnSkills(skillUse{Skill: sk}, nil), nil, "", set, nil); len(defs) != 2 {
		t.Fatalf("%+v", defs)
	}
	run := set["run_skill_script"].(*skillScriptTool)
	for _, bad := range []string{`{"script":"ref.md"}`, `{"script":"../../etc/passwd"}`, `{"script":"scripts/add.py","args":["a\u0000b"]}`} {
		if _, err := run.RunJSON(ctx, json.RawMessage(bad)); err == nil {
			t.Fatalf("ran %s", bad)
		}
	}
	for _, bad := range []string{"../x.py", "/etc/x", "a/../../b", `a\b`, "a//b", "a\x00b", "./a"} {
		if _, err := svc.SaveSkill(ctx, "bo", false, Skill{Name: "bad-files", Description: "d", Instructions: "i", Files: []SkillFile{{Name: bad, Text: "x"}}}); err == nil {
			t.Fatalf("saved a file called %q", bad)
		}
	}
	if strings.Contains(svc.skillScriptNote(newTurnSkills(skillUse{Skill: sk}, nil), nil), "code session") || !strings.Contains(svc.skillScriptNote(newTurnSkills(skillUse{Skill: sk}, nil), nil), "scripts/add.py") {
		t.Fatal(svc.skillScriptNote(newTurnSkills(skillUse{Skill: sk}, nil), nil))
	}
}

// TestSkillScriptThrowaway runs scripts in Docker (see the sandbox tests).
func TestSkillScriptThrowaway(t *testing.T) {
	ep, image := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE")
	if ep == "" || image == "" {
		t.Skip("set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE to test against Docker")
	}
	svc, ctx := newService(t, counting(false))
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureSkillScripts: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Image: image, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 20}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveSkillScriptConfig(ctx, SkillScriptConfig{TimeoutSec: 5}); err != nil {
		t.Fatalf("svc.SaveSkillScriptConfig: %v", err)
	}
	probe := `import os, socket, sys, json
print("uid", os.getuid())
print("args", json.dumps(sys.argv[1:]))
print("stdin", sys.stdin.read().strip())
print("ref", open(os.path.join(os.environ["SKILL_DIR"], "ref.md")).read().strip())
try:
    open(os.path.join(os.environ["SKILL_DIR"], "ref.md"), "w").write("changed")
    print("skill writable")
except OSError:
    print("skill read-only")
try:
    socket.create_connection(("1.1.1.1", 80), timeout=2)
    print("network: yes")
except OSError:
    print("network: none")
open("result.csv", "w").write("a,b\n1,2\n")
`
	sk := &Skill{Name: "probe", Files: []SkillFile{{Name: "scripts/probe.py", Text: probe}, {Name: "scripts/spin.sh", Text: "while :; do :; done"}, {Name: "ref.md", Text: "the reference"}}}
	set := map[string]tools.Tool{}
	svc.skillTools(Bot{Name: "b"}, &Conversation{ID: "c"}, newTurnSkills(skillUse{Skill: sk}, nil), nil, "", set, nil)
	run := set["run_skill_script"].(*skillScriptTool)
	out, err := run.RunJSON(ctx, json.RawMessage(`{"script":"scripts/probe.py","args":["x; rm -rf /","$(id)"],"stdin":"hello in"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"exit 0", "uid 1000", `args ["x; rm -rf /", "$(id)"]`, "stdin hello in", "ref the reference", "skill read-only", "network: none", "=== result.csv ===\na,b\n1,2"} {
		if !strings.Contains(out.Output, want) {
			t.Fatalf("missing %q in:\n%s", want, out.Output)
		}
	}
	out, err = run.RunJSON(ctx, json.RawMessage(`{"script":"scripts/spin.sh"}`))
	if err != nil || !strings.Contains(out.Output, "killed") {
		t.Fatalf("%q %v", out.Output, err)
	}
}

// In a chat with a code session, scripts run there, on the workspace.
func TestSkillScriptInSession(t *testing.T) {
	ep, image := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE")
	if ep == "" || image == "" {
		t.Skip("set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE to test against Docker")
	}
	svc, ctx := newService(t, counting(false))
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureCode: true, FeatureSkillScripts: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Image: image, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 20}); err != nil {
		t.Fatal(err)
	}
	b, _ := svc.SaveBot(ctx, Bot{Name: "dev", Backend: "fake", Code: true})
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}, Bots: []string{"dev"}})
	cs, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", UserName: "Ann", ConversationID: conv.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.DeleteCode(context.Background(), conv.ID); err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("svc.DeleteCode: %v", err)
		}
	})
	for deadline := time.Now().Add(90 * time.Second); cs.Status == "starting" && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		cs, _ = svc.CodeSessionOf(conv.ID)
	}
	if _, err := svc.SetCodeMode(ctx, conv.ID, CodeAuto, "Ann"); err != nil {
		t.Fatalf("svc.SetCodeMode: %v", err)
	}
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "echo 'in the workspace' > data.txt", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	turn := svc.newCodeTurn(b, &conv, nil)
	if turn == nil {
		t.Fatal("no code turn")
	}
	sk := &Skill{Name: "count", Files: []SkillFile{{Name: "scripts/count.sh", Text: `echo "dir=$SKILL_DIR pwd=$(pwd)"; cat "$1"; touch "$SKILL_DIR/x" 2>/dev/null && echo writable || echo read-only`}}}
	set := map[string]tools.Tool{}
	svc.skillTools(b, &conv, newTurnSkills(skillUse{Skill: sk}, nil), turn, "", set, nil)
	if !strings.Contains(svc.skillScriptNote(newTurnSkills(skillUse{Skill: sk}, nil), turn), "code session") {
		t.Fatal(svc.skillScriptNote(newTurnSkills(skillUse{Skill: sk}, nil), turn))
	}
	out, err := set["run_skill_script"].(*skillScriptTool).RunJSON(ctx, json.RawMessage(`{"script":"scripts/count.sh","args":["data.txt"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"exit 0", "dir=/opt/lounge-skills/count pwd=/workspace", "in the workspace", "read-only"} {
		if !strings.Contains(out.Output, want) {
			t.Fatalf("missing %q in:\n%s", want, out.Output)
		}
	}
}
