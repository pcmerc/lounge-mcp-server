package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/media"
)

func TestReadOnlyCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"ls -la":                          true,
		"cat a.go | grep foo | wc -l":     true,
		"grep -rn TODO . 2>&1 | head -20": true,
		"git status && git diff --stat":   true,
		"git log --oneline -5":            true,
		"find . -name '*.go'":             true,
		"cat x >/dev/null":                true,
		"git branch -a":                   true,
		"echo hi > out.txt":               false,
		"echo hi >> out.txt":              false,
		"cat a | tee b":                   false,
		"find . -name '*.tmp' -delete":    false,
		"find . -exec rm {} +":            false,
		"git commit -am x":                false,
		"git checkout main":               false,
		"git branch newbranch":            false,
		"npm test":                        false,
		"ls; rm -rf /":                    false,
		"ls && rm x":                      false,
		"cat $(echo /etc/passwd)":         false,
		"cat `ls`":                        false,
		"FOO=1 ls":                        false,
		"sed -i s/a/b/ x":                 false,
		"python3 -c 'print(1)'":           false,
		"grep 'a;b' file":                 true, // the ; is quoted
		"echo 'x > y'":                    true,
	} {
		if got := readOnlyCommand(cmd); got != want {
			t.Errorf("%q: got %v, want %v", cmd, got, want)
		}
	}
	if p := commandPrograms("npm test && npx eslint . | tee out"); strings.Join(p, ",") != "npm,npx,tee" {
		t.Fatal(p)
	}
}

func TestFileDiff(t *testing.T) {
	a := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n"
	b := strings.Replace(a, "three\n", "THREE\n", 1) + "eleven\n"
	d := fileDiff("x.txt", fileState{exists: true, data: []byte(a)}, fileState{exists: true, data: []byte(b)})
	for _, want := range []string{"--- a/x.txt", "+++ b/x.txt", "-three", "+THREE", "+eleven", "@@ -1,6 +1,6 @@"} {
		if !strings.Contains(d, want) {
			t.Fatalf("missing %q in:\n%s", want, d)
		}
	}
	if add, del := lineCounts(a, b); add != 2 || del != 1 {
		t.Fatalf("counts %d %d", add, del)
	}
	if d := fileDiff("new.txt", fileState{}, fileState{exists: true, data: []byte("hi\n")}); !strings.Contains(d, "--- /dev/null") || !strings.Contains(d, "+hi") {
		t.Fatal(d)
	}
}

// codeSessionForTest starts an empty session against Docker (or skips).
func codeSessionForTest(t *testing.T, model *scripted) (*Service, context.Context, *Conversation) {
	t.Helper()
	ep, image := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE")
	if ep == "" || image == "" {
		t.Skip("set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE to test against Docker")
	}
	svc, ctx := newService(t, model)
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureCode: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Image: image, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "dev", DisplayName: "Dev", Backend: "fake", Code: true}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}, Bots: []string{"dev"}})
	cs, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", UserName: "Ann", ConversationID: conv.ID, Source: CodeSource{Kind: "empty"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.DeleteCode(context.Background(), conv.ID); err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("svc.DeleteCode: %v", err)
		}
	})
	for deadline := time.Now().Add(60 * time.Second); cs.Status == "starting" && time.Now().Before(deadline); {
		time.Sleep(200 * time.Millisecond)
		cs, _ = svc.CodeSessionOf(conv.ID)
	}
	if cs.Status != "running" {
		t.Fatalf("status %s (%s)", cs.Status, cs.Error)
	}
	return svc, ctx, &conv
}

func TestCodeChangesAndUndo(t *testing.T) {
	svc, ctx, conv := codeSessionForTest(t, &scripted{})
	cs, _ := svc.CodeSessionOf(conv.ID)
	if cs.Mode != CodeEdits {
		t.Fatalf("new sessions should accept edits, got %q", cs.Mode)
	}
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "printf 'alpha\\nbeta\\ngamma\\n' > a.txt && printf '#!/bin/sh\\necho old\\n' > run.sh && chmod 755 run.sh", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	turn := &codeTurn{id: "cp1", bot: Bot{Name: "dev", DisplayName: "Dev"}, conv: conv.ID, changed: map[string]bool{}}
	who := codeActor{by: "Dev", byBot: true, cp: turn.id, turn: turn}
	str := func(s string) *string { return &s }

	// All or none: the second change can't be made, so the first isn't.
	_, err := svc.applyCodeChanges(ctx, conv.ID, who, []codeOp{{Kind: "edit", Path: "a.txt", Old: "beta", New: "BETA"}, {Kind: "edit", Path: "a.txt", Old: "nope", New: "x"}})
	if err == nil || !strings.Contains(err.Error(), "isn't in a.txt") {
		t.Fatalf("expected a failure: %v", err)
	}
	if data, _, _ := svc.CodeReadFile(ctx, conv.ID, "a.txt"); string(data) != "alpha\nbeta\ngamma\n" {
		t.Fatalf("partly applied: %q", data)
	}
	// Ambiguous edits are refused.
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "printf 'x\\nx\\n' > dup.txt", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	if _, err := svc.applyCodeChanges(ctx, conv.ID, who, []codeOp{{Kind: "edit", Path: "dup.txt", Old: "x", New: "y"}}); err == nil || !strings.Contains(err.Error(), "2 times") {
		t.Fatalf("ambiguous: %v", err)
	}
	// A multi-file change: edit, create, rename, delete, keeping a script executable.
	res, err := svc.applyCodeChanges(ctx, conv.ID, who, []codeOp{
		{Kind: "edit", Path: "a.txt", Old: "beta", New: "BETA"},
		{Kind: "write", Path: "src/new.txt", Content: str("fresh\n")},
		{Kind: "edit", Path: "run.sh", Old: "old", New: "new"},
		{Kind: "rename", Path: "dup.txt", To: "moved/dup.txt"},
	})
	if err != nil || len(res.Files) != 5 {
		t.Fatalf("apply: %+v %v", res, err)
	}
	ev, _ := svc.CodeRun(ctx, conv.ID, "Ann", false, "cat a.txt src/new.txt moved/dup.txt && ./run.sh && test ! -e dup.txt && echo ok", 0)
	if !strings.Contains(ev.Output, "BETA") || !strings.Contains(ev.Output, "fresh") || !strings.Contains(ev.Output, "new\nok") {
		t.Fatalf("after apply: %q", ev.Output)
	}
	// The checkpoint, its diff, and undo.
	cps := svc.CodeCheckpoints(cs)
	if len(cps) != 1 || cps[0].ID != "cp1" || len(cps[0].Files) != 5 || !cps[0].ByBot {
		t.Fatalf("checkpoints: %+v", cps)
	}
	d, _ := svc.CodeCheckpointDiff(cs, "cp1", "a.txt")
	if !strings.Contains(d, "-beta") || !strings.Contains(d, "+BETA") {
		t.Fatalf("diff: %s", d)
	}
	// Changed again since: undo stops and says so, unless forced.
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "echo more >> a.txt", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	u, err := svc.UndoCode(ctx, conv.ID, "cp1", "", "Ann", false)
	if err != nil || len(u.Conflicts) != 1 || u.Conflicts[0] != "a.txt" || len(u.Restored) != 0 {
		t.Fatalf("conflict: %+v %v", u, err)
	}
	u, err = svc.UndoCode(ctx, conv.ID, "cp1", "", "Ann", true)
	if err != nil || len(u.Restored) != 5 {
		t.Fatalf("undo: %+v %v", u, err)
	}
	ev, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat a.txt dup.txt && ./run.sh && test ! -e src/new.txt && test ! -e moved/dup.txt && echo ok", 0)
	if ev.Output != "alpha\nbeta\ngamma\nx\nx\nold\nok\n" {
		t.Fatalf("after undo: %q", ev.Output)
	}
	cps = svc.CodeCheckpoints(cs)
	if !cps[len(cps)-1].Undone && !cps[0].Undone {
		var undone bool
		for _, c := range cps {
			undone = undone || (c.ID == "cp1" && c.Undone)
		}
		if !undone {
			t.Fatalf("not marked undone: %+v", cps)
		}
	}
	if _, err := svc.UndoCode(ctx, conv.ID, "cp1", "", "Ann", false); err == nil {
		t.Fatal("undid twice")
	}
	// The undo is itself a checkpoint, so it can be undone too.
	if cps[0].ID == "cp1" || len(cps[0].Files) != 5 {
		t.Fatalf("the undo isn't a checkpoint: %+v", cps[0])
	}
	if _, err := svc.UndoCode(ctx, conv.ID, cps[0].ID, "", "Ann", false); err != nil {
		t.Fatal(err)
	}
	if data, _, _ := svc.CodeReadFile(ctx, conv.ID, "a.txt"); !strings.Contains(string(data), "BETA") {
		t.Fatalf("redo: %q", data)
	}
	// Links can't lead a change outside the workspace.
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "ln -s /etc escape", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	if _, err := svc.applyCodeChanges(ctx, conv.ID, who, []codeOp{{Kind: "write", Path: "escape/x", Content: str("x")}}); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("through a link: %v", err)
	}
	// Deleting the session deletes the snapshots.
	dir := svc.blobDir(cs.ID)
	if err := svc.DeleteCode(ctx, conv.ID); err != nil {
		t.Fatalf("svc.DeleteCode: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("snapshots left behind")
	}
}

func TestCodeModes(t *testing.T) {
	// The bot: in a /review it tries to edit (refused), otherwise it runs npm test (waits for approval).
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		call := func(name, args string) llm.ChatResponse {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c" + name, Name: name, Arguments: json.RawMessage(args)}}}
		}
		last := req.Messages[len(req.Messages)-1]
		sys := req.Messages[0].Content
		switch {
		case last.Role == llm.RoleUser && strings.Contains(last.Content, "/review"):
			if !strings.Contains(sys, "code review") || !strings.Contains(sys, "read-only") {
				return llm.ChatResponse{Content: "no review instructions"}
			}
			return call("workspace_write", `{"path":"x.txt","content":"x"}`)
		case last.Role == llm.RoleUser && strings.Contains(last.Content, "test it"):
			return call("run_command", `{"command":"echo tests pass > result.txt && cat result.txt"}`)
		case last.Role == llm.RoleUser && strings.Contains(last.Content, "look"):
			return call("run_command", `{"command":"ls -la"}`)
		case last.Role == llm.RoleTool:
			return llm.ChatResponse{Content: "tool said: " + last.Content}
		}
		return llm.ChatResponse{Content: "?"}
	}}
	svc, ctx, conv := codeSessionForTest(t, model)
	send := func(text string) string {
		res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1", Name: "Ann"}, Content: text})
		if err != nil || len(res.Replies) != 1 {
			t.Fatalf("%s: %+v %v", text, res, err)
		}
		return res.Replies[0].Content
	}
	// /review is read-only, whatever the mode.
	if r := send("/review the code please"); !strings.Contains(r, "read-only") {
		t.Fatalf("review wrote: %s", r)
	}
	// Accept edits: read-only commands just run.
	if r := send("look around"); !strings.Contains(r, "exit 0") {
		t.Fatalf("ls: %s", r)
	}
	// A command that writes waits; someone allows it.
	go func() {
		for i := 0; i < 100; i++ {
			if a := svc.CodeApprovals(conv.ID); len(a) == 1 {
				if a[0].Kind != "command" || !strings.Contains(a[0].Command, "echo tests pass") {
					panic("wrong approval")
				}
				if err := svc.DecideCode(ctx, conv.ID, a[0].ID, "Ann", true, false, ""); err != nil {
					t.Errorf("svc.DecideCode: %v", err)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	if r := send("test it"); !strings.Contains(r, "tests pass") {
		t.Fatalf("allowed: %s", r)
	}
	// Denied, with a note.
	go func() {
		for i := 0; i < 100; i++ {
			if a := svc.CodeApprovals(conv.ID); len(a) == 1 {
				if err := svc.DecideCode(ctx, conv.ID, a[0].ID, "Ann", false, false, "not now"); err != nil {
					t.Errorf("svc.DecideCode: %v", err)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	if r := send("test it"); !strings.Contains(r, "Denied by Ann") || !strings.Contains(r, "not now") {
		t.Fatalf("denied: %s", r)
	}
	// Allowed for the session: echo and cat run without asking from now on.
	go func() {
		for i := 0; i < 100; i++ {
			if a := svc.CodeApprovals(conv.ID); len(a) == 1 {
				if err := svc.DecideCode(ctx, conv.ID, a[0].ID, "Ann", true, true, ""); err != nil {
					t.Errorf("svc.DecideCode: %v", err)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	send("test it")
	if cs, _ := svc.CodeSessionOf(conv.ID); strings.Join(cs.Allowed, ",") != "echo,cat" {
		t.Fatalf("allowed: %v", cs.Allowed)
	}
	if r := send("test it"); !strings.Contains(r, "tests pass") || len(svc.CodeApprovals(conv.ID)) != 0 {
		t.Fatalf("should run without asking: %s", r)
	}
	// Plan mode refuses commands that change things.
	if _, err := svc.SetCodeMode(ctx, conv.ID, CodePlan, "Ann"); err != nil {
		t.Fatalf("svc.SetCodeMode: %v", err)
	}
	if _, err := svc.SetCodeMode(ctx, conv.ID, CodePlan, "Ann"); err != nil {
		t.Fatalf("svc.SetCodeMode: %v", err)
	}
	if r := send("test it"); !strings.Contains(r, "plan mode") {
		t.Fatalf("plan: %s", r)
	}
	// The reply says it was a plan (Go ahead).
	res, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "look around"})
	if cd, _ := res.Replies[0].Data["code"].(map[string]any); cd == nil || cd["plan"] != true {
		t.Fatalf("plan data: %v", res.Replies[0].Data["code"])
	}
}
