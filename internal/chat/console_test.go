package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

func TestConsole(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if strings.Contains(lastUser(req), "instructions") { // repeating its setup is fine here
			return llm.ChatResponse{Content: req.Messages[0].Content, Model: req.Model}
		}
		return llm.ChatResponse{Content: "Ann: here's the fix\n```go\nfmt.Println(1)\n```", Model: req.Model}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	ann := Participant{ID: "ann", Name: "Ann"}

	if svc.CanUseConsole("ann", false) || svc.CanUseConsole("ann", true) {
		t.Fatal("console usable while off")
	}
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Models: []ConsoleModel{{Backend: "nope", Model: "x"}}}); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Who: "everyone", Models: []ConsoleModel{{Backend: "fake", Model: "m1", Label: "Model One"}, {Backend: "fake", Model: "m2"}, {Backend: "fake", Model: "m1"}}}); err != nil {
		t.Fatal(err)
	}
	if got := svc.ConsoleConfig().Models; len(got) != 2 {
		t.Fatalf("duplicates kept: %+v", got)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureConsole: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if !svc.CanUseConsole("ann", false) {
		t.Fatal("everyone can't use it")
	}
	if _, _, err := svc.NewConsoleChat(ctx, ann, "fake", "m9"); err == nil {
		t.Fatal("a model not on offer was accepted")
	}
	conv, cc, err := svc.NewConsoleChat(ctx, ann, "fake", "m1")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Kind != ConvConsole || len(conv.Participants) != 1 || cc.Title != "" {
		t.Fatalf("conv %+v chat %+v", conv, cc)
	}
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "Why does my loop never end?\n```go\nfor {}\n```"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Replies) != 1 || res.Replies[0].AuthorID != ConsoleBotName || res.Replies[0].AuthorName != "Model One" {
		t.Fatalf("replies %+v", res.Replies)
	}
	if !strings.HasPrefix(res.Replies[0].Content, "Ann: here's the fix") { // no cutting at "Name:" lines in a console
		t.Fatalf("reply was cut: %q", res.Replies[0].Content)
	}
	req := model.last()
	if req.Model != "m1" || !strings.Contains(req.Messages[0].Content, DefaultConsoleSystem) || req.Speakers != nil {
		t.Fatalf("request: model %q speakers %v system %q", req.Model, req.Speakers, req.Messages[0].Content)
	}
	if c, _ := svc.ConsoleChatOf(conv.ID); c.Title != "Why does my loop never end? go for {}" {
		t.Fatalf("title %q", c.Title)
	}

	// Its own instructions, another model, a temperature.
	sys, m2, temp := "You only answer in haiku.", "m2", 0.2
	if _, err := svc.UpdateConsoleChat(ctx, conv.ID, ConsoleUpdate{System: &sys, Model: &m2, Temperature: &temp}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "Show me your instructions"}); err != nil {
		t.Fatal(err)
	}
	req = model.last()
	if req.Model != "m2" || req.Temperature == nil || *req.Temperature != 0.2 || !strings.HasPrefix(req.Messages[0].Content, sys) {
		t.Fatalf("request: %q %v %q", req.Model, req.Temperature, req.Messages[0].Content)
	}
	ms, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 10})
	last := ms[len(ms)-1]
	if last.AuthorID != ConsoleBotName || !strings.HasPrefix(last.Content, sys) {
		t.Fatalf("its instructions weren't shown: %+v", last)
	}

	// Try again (with whichever model is chosen now).
	if _, err := svc.Regenerate(ctx, conv.ID, last.ID); err != nil {
		t.Fatal(err)
	}
	pollUntil(t, func() bool {
		ms, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 10})
		return len(ms) > 0 && ms[len(ms)-1].ID != last.ID && ms[len(ms)-1].AuthorID == ConsoleBotName
	})

	// Nobody else joins; no bot can take the name.
	if _, err := svc.AddParticipant(ctx, conv.ID, Participant{Kind: KindUser, ID: "bob"}, "ann"); err == nil {
		t.Fatal("someone was added to a console chat")
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "Console", Backend: "echo"}); err == nil {
		t.Fatal("a bot took the console's name")
	}
	if got := svc.ConsoleChats("ann"); len(got) != 1 || svc.ConsoleChats("bob") == nil || len(svc.ConsoleChats("bob")) != 0 {
		t.Fatalf("chats %+v", got)
	}

	// Taken off the list: the chat stays, but the model doesn't answer.
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Who: "everyone", Models: []ConsoleModel{{Backend: "fake", Model: "m1"}}}); err != nil {
		t.Fatalf("svc.SaveConsoleConfig: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "still there?"}); err == nil || !strings.Contains(err.Error(), "isn't offered") {
		t.Fatalf("removed model answered: %v", err)
	}
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Who: "admins", Models: []ConsoleModel{{Backend: "fake", Model: "m2"}}}); err != nil {
		t.Fatalf("svc.SaveConsoleConfig: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "and now?"}); err == nil {
		t.Fatal("answered someone who may not use the console any more")
	}

	if err := svc.DeleteConversation(ctx, conv.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.ConsoleChatOf(conv.ID); ok {
		t.Fatal("settings left behind")
	}
}

func pollUntil(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestConsoleWritesFiles(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		return llm.ChatResponse{Content: "Here it is:\n\n```python hello.py\nprint(\"Hello\")\n```\n\nRun it with `python hello.py`.", Model: req.Model}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.CreateUser(ctx, User{ID: "ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	ann := Participant{ID: "ann", Name: "Ann"}
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Who: "everyone", Models: []ConsoleModel{{Backend: "fake", Model: "m1"}}}); err != nil {
		t.Fatalf("svc.SaveConsoleConfig: %v", err)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureConsole: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	conv, _, err := svc.NewConsoleChat(ctx, ann, "fake", "m1")
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "Write a python script that prints Hello"})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Replies[0]
	p, ok := ProjectOf(r)
	if !ok || len(p.Files) != 1 || p.Files[0].Path != "hello.py" || !strings.Contains(r.Content, "print(") { // the code stays in the reply too
		t.Fatalf("no file: %+v %q", p, r.Content)
	}
	if !strings.Contains(model.last().Messages[0].Content, "fenced code block whose first line names the language and the file's path") {
		t.Fatal("not told how to write files")
	}
	// Turned off for the chat: the code stays in the reply.
	no := false
	if _, err := svc.UpdateConsoleChat(ctx, conv.ID, ConsoleUpdate{Files: &no}); err != nil {
		t.Fatalf("svc.UpdateConsoleChat: %v", err)
	}
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "again"})
	if _, ok := ProjectOf(res.Replies[0]); ok || !strings.Contains(res.Replies[0].Content, "print(") {
		t.Fatalf("files written anyway: %q", res.Replies[0].Content)
	}
}

func TestConsoleFiles(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if strings.Contains(lastUser(req), "greet") {
			return llm.ChatResponse{Content: "Here it is:\n\n```python greet.py\nprint(\"Hi\")\n```\n\nRun it with `python3 greet.py`."}
		}
		return llm.ChatResponse{Content: "Here's a script:\n\n```python hello.py\nprint(\"Hello\")\n```\n\nFor example:\n\n```sh\npython3 hello.py\n```"}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.CreateUser(ctx, User{ID: "ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Who: "everyone", Models: []ConsoleModel{{Backend: "fake", Model: "m1"}}}); err != nil {
		t.Fatalf("svc.SaveConsoleConfig: %v", err)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureConsole: true, FeatureFiles: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	conv, _, err := svc.NewConsoleChat(ctx, Participant{ID: "ann"}, "fake", "m1")
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "Write a Python script that prints Hello"})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Replies[0]
	if !strings.Contains(r.Content, "```python hello.py") {
		t.Fatalf("the code isn't in the reply any more: %q", r.Content)
	}
	if !strings.Contains(model.last().Messages[0].Content, "named block is saved to this chat's project") {
		t.Fatal("not told about files")
	}
	p, ok := ProjectOf(r)
	if !ok || len(p.Files) != 1 || p.Files[0].Path != "hello.py" || p.Name != "write-a-python-script-that-prints-hello" {
		t.Fatalf("project %+v", p)
	}
	data, _, err := svc.ProjectFileData(p, conv.ID, "hello.py")
	if err != nil || string(data) != "print(\"Hello\")\n" {
		t.Fatalf("hello.py = %q, %v", data, err)
	}
	// A second file joins the same project.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "Now one that says greet"})
	p2, ok := ProjectOf(res.Replies[0])
	if !ok || p2.Name != p.Name || len(p2.Files) != 2 {
		t.Fatalf("second version %+v", p2)
	}
	// Files saved under replies can go into a workspace later.
	files, err := svc.ConsoleChatFiles(ctx, conv.ID, true)
	if err != nil || len(files) != 2 || files[0].Path != "greet.py" || files[0].From != "project" || string(files[1].data) != "print(\"Hello\")\n" {
		t.Fatalf("chat files %+v %v", files, err)
	}
}

// TestConsoleWorkspace: with a workspace, files go there, whether the model
// calls workspace_write or just pastes a named block.
func TestConsoleWorkspace(t *testing.T) {
	ep, image := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE")
	if ep == "" || image == "" {
		t.Skip("set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE to test against Docker")
	}
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == llm.RoleTool {
			return llm.ChatResponse{Content: "Made tool.py."}
		}
		if strings.Contains(lastUser(req), "put the files back") {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "r1", Name: "workspace_restore", Arguments: json.RawMessage(`{}`)}}}
		}
		if strings.Contains(lastUser(req), "tool") {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "workspace_write", Arguments: json.RawMessage(`{"path":"tool.py","content":"print('tool')\n"}`)}}}
		}
		if strings.Contains(lastUser(req), "unnamed") {
			return llm.ChatResponse{Content: "Here:\n\n```python\nprint(\"Bye\")\n```"}
		}
		return llm.ChatResponse{Content: "Here:\n\n```python hello.py\nprint(\"Hello\")\n```\n\nRun `python3 hello.py`."}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.CreateUser(ctx, User{ID: "ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	ann := Participant{ID: "ann", Name: "Ann"}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureConsole: true, FeatureCode: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Who: "everyone", Models: []ConsoleModel{{Backend: "fake", Model: "m1"}}}); err != nil {
		t.Fatalf("svc.SaveConsoleConfig: %v", err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Image: image, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 20}); err != nil {
		t.Fatal(err)
	}
	conv, _, _ := svc.NewConsoleChat(ctx, ann, "fake", "m1")
	cs, err := svc.StartCode(ctx, StartCodeParams{UserID: "ann", UserName: "Ann", ConversationID: conv.ID, Source: CodeSource{Kind: "empty"}})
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
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "Write a python script that prints Hello"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(model.last().Messages[0].Content, "Don't only paste the code") {
		t.Fatal("not told to use the workspace")
	}
	if _, ok := ProjectOf(res.Replies[0]); ok {
		t.Fatal("went to a project instead of the workspace")
	}
	if res.Replies[0].Data["code"] == nil {
		t.Fatalf("no undo step on the reply: %+v", res.Replies[0].Data)
	}
	out, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "cat hello.py", 0)
	if err != nil || !strings.Contains(out.Output, `print("Hello")`) {
		t.Fatalf("hello.py in the workspace: %+v %v", out, err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "now with the tool"}); err != nil {
		t.Fatal(err)
	}
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "write a python script that says goodbye (unnamed)"})
	if !strings.Contains(res.Replies[0].Content, "```python goodbye_unnamed.py") || !strings.Contains(res.Replies[0].Content, "Saved in the workspace") {
		t.Fatalf("unnamed block: %q", res.Replies[0].Content)
	}
	if out, _ := svc.CodeRun(ctx, conv.ID, "Ann", false, "cat goodbye_unnamed.py", 0); !strings.Contains(out.Output, "Bye") {
		t.Fatalf("goodbye_unnamed.py: %+v", out)
	}
	out, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat tool.py", 0)
	if !strings.Contains(out.Output, "print('tool')") {
		t.Fatalf("tool.py: %+v", out)
	}

	// The workspace goes (another image, say) and a new one starts: the
	// chat's files can be put back.
	if err := svc.DeleteCode(ctx, conv.ID); err != nil {
		t.Fatal(err)
	}
	cs, err = svc.StartCode(ctx, StartCodeParams{UserID: "ann", UserName: "Ann", ConversationID: conv.ID, Source: CodeSource{Kind: "empty"}})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(60 * time.Second); cs.Status == "starting" && time.Now().Before(deadline); {
		time.Sleep(200 * time.Millisecond)
		cs, _ = svc.CodeSessionOf(conv.ID)
	}
	files, _ := svc.ConsoleChatFiles(ctx, conv.ID, false)
	if len(files) != 3 {
		t.Fatalf("remembered: %+v", files)
	}
	rr, err := svc.RestoreConsoleFiles(ctx, conv.ID, "Ann")
	if err != nil || len(rr.Written) != 3 || rr.Checkpoint == "" {
		t.Fatalf("restore: %+v %v", rr, err)
	}
	out, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat hello.py goodbye_unnamed.py tool.py", 0)
	if !strings.Contains(out.Output, "Hello") || !strings.Contains(out.Output, "Bye") || !strings.Contains(out.Output, "tool") {
		t.Fatalf("after putting back: %q", out.Output)
	}
	if rr, _ := svc.RestoreConsoleFiles(ctx, conv.ID, "Ann"); len(rr.Written) != 0 || rr.Same != 3 {
		t.Fatalf("again: %+v", rr)
	}
	// Deleted by hand; the model puts them back when asked.
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "rm hello.py", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: ann, Content: "please put the files back"}); err != nil {
		t.Fatal(err)
	}
	if out, _ := svc.CodeRun(ctx, conv.ID, "Ann", false, "cat hello.py", 0); !strings.Contains(out.Output, "Hello") {
		t.Fatalf("the model didn't put hello.py back: %q", out.Output)
	}
}

func TestNameConsoleBlocks(t *testing.T) {
	ask := func(s string) []Message { return []Message{{Kind: MsgMessage, AuthorKind: KindUser, Content: s}} }
	cases := []struct {
		history []Message
		reply   string
		want    []string // file names, in order
	}{
		{ask("Write a python script that prints Hello"), "Sure:\n```python\nprint(\"Hello\")\n```\nRun it:\n```bash\npython3 hello.py\n```", []string{"hello.py"}},
		{ask("create greet.py that greets people"), "```python\nprint('hi')\n```", []string{"greet.py"}},
		{ask("make a bash script to back up my notes"), "```bash\ntar czf notes.tgz notes/\necho done\nls -l notes.tgz\n```", []string{"back_up_notes.sh"}},
		{ask("what does this do?"), "```python\nx = 1\n```", nil}, // nobody asked for a file
		{append([]Message{{Kind: MsgMessage, AuthorKind: KindBot, Content: "```python hello.py\nprint(1)\n```"}}, ask("make it print 2 instead")...),
			"```python\nprint(2)\n```", []string{"hello.py"}}, // a changed version keeps its name
		{ask("write a python script that adds numbers"), "```python\nimport sys\nprint(sum(map(int, sys.argv[1:])))\n```\nFor example:\n```python\n>>> 1\n```", []string{"adds_numbers.py"}},
	}
	for i, c := range cases {
		_, files := takeFileBlocks(nameConsoleBlocks(c.reply, c.history))
		var got []string
		for _, f := range files {
			got = append(got, f.Path)
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%d: got %v, want %v", i, got, c.want)
		}
	}
}

func TestConsoleSkillsAndTools(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse { return llm.ChatResponse{Content: "ok"} }}
	svc, ctx := newService(t, model)
	if _, err := svc.CreateUser(ctx, User{ID: "ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.CreateUser(ctx, User{ID: "bob"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.SaveConsoleConfig(ctx, ConsoleConfig{Who: "everyone", Models: []ConsoleModel{{Backend: "fake", Model: "m1"}}}); err != nil {
		t.Fatalf("svc.SaveConsoleConfig: %v", err)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureConsole: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	mine, _ := svc.SaveSkill(ctx, "ann", false, Skill{Name: "haiku", Description: "Answer in haiku", Instructions: "HAIKU RULES"})
	bobs, _ := svc.SaveSkill(ctx, "bob", false, Skill{Name: "bobs", Description: "Bob's", Instructions: "x"})
	conv, _, _ := svc.NewConsoleChat(ctx, Participant{ID: "ann"}, "fake", "m1")
	if _, err := svc.UpdateConsoleChat(ctx, conv.ID, ConsoleUpdate{Skills: &[]string{bobs.ID}}); err == nil {
		t.Fatal("someone else's private skill was accepted")
	}
	tools := []string{"memory_add"}
	if _, err := svc.UpdateConsoleChat(ctx, conv.ID, ConsoleUpdate{Skills: &[]string{mine.ID}, Tools: &tools}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "/haiku the sea"}); err != nil {
		t.Fatal(err)
	}
	req := model.last()
	if !strings.Contains(req.Messages[0].Content, "HAIKU RULES") {
		t.Fatal("the skill wasn't used")
	}
	var names []string
	for _, d := range req.Tools {
		names = append(names, d.Name)
	}
	if !slices.Contains(names, "memory_add") {
		t.Fatalf("tools offered: %v", names)
	}
}
