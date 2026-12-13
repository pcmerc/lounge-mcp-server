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
	"mcpserver/internal/sandbox"
)

func TestCodeConfigNormalize(t *testing.T) {
	var c CodeConfig
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.Endpoint != "unix:///var/run/docker.sock" || c.Image != "node:22-bookworm" || c.User != "1000:1000" || c.Network != "none" ||
		c.CloneNetwork != "bridge" || c.Who != "admins" || c.CommandSec != 300 || c.MemoryMB != 2048 {
		t.Fatalf("defaults: %+v", c)
	}
	for _, bad := range []CodeConfig{
		{Endpoint: "http://x"}, {User: "0:0"}, {User: "root"}, {Network: "host"}, {CloneNetwork: "host"},
		{Image: "Bad Image"}, {Image: "x; rm -rf /"}, {Who: "anyone"}, {Runtime: "../x"},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	c = CodeConfig{User: "1001", MemoryMB: 1, CommandSec: 99999, Who: "admins", Groups: []string{"g"}}
	if err := c.Normalize(); err != nil {
		t.Fatalf("c.Normalize: %v", err)
	}
	if c.User != "1001:1001" || c.MemoryMB != 128 || c.CommandSec != 3600 || c.Groups != nil {
		t.Fatalf("clamped: %+v", c)
	}
	if p, err := workspacePath("src/../../etc/passwd"); err == nil {
		t.Fatalf("escaped the workspace: %s", p)
	}
	if p, _ := workspacePath("./src/a.go"); p != "/workspace/src/a.go" {
		t.Fatalf("path: %s", p)
	}
}

func TestCodeAccess(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if svc.CanStartCode("u1", true) {
		t.Fatal("allowed while turned off")
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureCode: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if !svc.CanStartCode("u1", true) || svc.CanStartCode("u1", false) {
		t.Fatal("default should be admins only")
	}
	if _, err := svc.CreateUser(ctx, User{ID: "u2", DisplayName: "Bo"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	g, err := svc.SaveGroup(ctx, Group{Name: "devs", Members: []string{"u2"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Who: "groups", Groups: []string{g.ID}}); err != nil {
		t.Fatalf("svc.SaveCodeConfig: %v", err)
	}
	if !svc.CanStartCode("u2", false) || svc.CanStartCode("u1", false) {
		t.Fatal("groups")
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Who: "everyone"}); err != nil {
		t.Fatalf("svc.SaveCodeConfig: %v", err)
	}
	if !svc.CanStartCode("u1", false) {
		t.Fatal("everyone")
	}
}

// TestCodeSession runs a whole session in Docker (see sandbox tests for the
// environment variables).
func TestCodeSession(t *testing.T) {
	ep, image := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE")
	if ep == "" || image == "" {
		t.Skip("set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE to test against Docker")
	}
	// The bot looks around, writes a file, runs it, and reports.
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		call := func(name, args string) llm.ChatResponse {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c" + name, Name: name, Arguments: json.RawMessage(args)}}}
		}
		var tools []string
		for _, d := range req.Tools {
			tools = append(tools, d.Name)
		}
		last := req.Messages[len(req.Messages)-1]
		switch {
		case last.Role == llm.RoleUser && strings.Contains(last.Content, "hello script"):
			if !strings.Contains(strings.Join(tools, ","), "run_command") {
				return llm.ChatResponse{Content: "no tools: " + strings.Join(tools, ",")}
			}
			return call("workspace_list", `{}`)
		case last.Role == llm.RoleTool && strings.Contains(last.Content, "notes.txt"):
			return call("workspace_write", `{"path":"hello.sh","content":"echo hello from the session\n"}`)
		case last.Role == llm.RoleTool && strings.HasPrefix(last.Content, "Wrote hello.sh"):
			return call("run_command", `{"command":"sh hello.sh && git add -A && git -c user.name=bot -c user.email=b@x commit -qm add && echo committed"}`)
		case last.Role == llm.RoleTool && strings.Contains(last.Content, "hello from the session"):
			return call("session_report", `{"title":"Hello script","markdown":"# Done\n\nAdded **hello.sh**."}`)
		case last.Role == llm.RoleTool && strings.Contains(last.Content, "session page"):
			return llm.ChatResponse{Content: "Added hello.sh and ran it."}
		}
		return llm.ChatResponse{Content: "?" + last.Content}
	}}
	svc, ctx := newService(t, model)
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureCode: true, FeatureFiles: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Image: image, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "dev", Backend: "fake", Code: true}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}, Bots: []string{"dev"}})
	// A project to start from.
	up, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "files", Async: true,
		Files: []FileInput{{Path: "notes.txt", Data: []byte("remember the milk\n")}}})
	proj, hist, err := svc.ProjectAt(ctx, conv.ID, up.Message.ID)
	if err != nil || len(hist) == 0 {
		t.Fatalf("project: %v %v", proj, err)
	}
	cs, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", UserName: "Ann", ConversationID: conv.ID,
		Source: CodeSource{Kind: "project", MessageID: hist[len(hist)-1].MessageID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // if the test stopped before its own delete at the end
		if err := svc.DeleteCode(context.Background(), conv.ID); err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("svc.DeleteCode: %v", err)
		}
	})
	if _, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", ConversationID: conv.ID}); err == nil {
		t.Fatal("a second session started")
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		cs, _ = svc.CodeSessionOf(conv.ID)
		if cs.Status != "starting" || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if cs.Status != "running" {
		evs, _ := svc.CodeEvents(cs, 0, 0)
		t.Fatalf("status %s (%s): %+v", cs.Status, cs.Error, evs)
	}
	if _, err := svc.SetCodeMode(ctx, conv.ID, CodeAuto, "Ann"); err != nil {
		t.Fatalf("svc.SetCodeMode: %v", err)
	} // this test is about the tools, not the modes (code_modes_test.go)
	// People can run commands too; the project's files were copied in.
	ev, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "cat notes.txt && git init -q && git add -A && git -c user.name=a -c user.email=a@x commit -qm start && echo ok", 0)
	if err != nil || *ev.Exit != 0 || !strings.Contains(ev.Output, "remember the milk") {
		t.Fatalf("person's command: %+v %v", ev, err)
	}
	// The bot works through its tools.
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "please write a hello script"})
	if err != nil || len(res.Replies) != 1 || res.Replies[0].Content != "Added hello.sh and ran it." {
		t.Fatalf("bot: %+v %v", res, err)
	}
	cs, _ = svc.CodeSessionOf(conv.ID)
	if cs.Report.Title != "Hello script" || cs.Report.By == "" {
		t.Fatalf("report: %+v", cs.Report)
	}
	evs, last := svc.CodeEvents(cs, 0, 0)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind)
	}
	if !strings.Contains(strings.Join(kinds, " "), "command write command report") || last != evs[len(evs)-1].N {
		t.Fatalf("log: %v", kinds)
	}
	if later, _ := svc.CodeEvents(cs, last-1, 0); len(later) != 1 {
		t.Fatalf("after: %d", len(later))
	}
	// Writes stay in the workspace, even through a link.
	if _, err := svc.CodeWriteFile(ctx, conv.ID, "Ann", false, "../etc/x", []byte("x")); err == nil {
		t.Fatal("wrote outside the workspace")
	}
	if _, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "ln -s /etc escape", 0); err != nil {
		t.Fatalf("svc.CodeRun: %v", err)
	}
	if _, err := svc.CodeWriteFile(ctx, conv.ID, "Ann", false, "escape/evil", []byte("x")); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("wrote through a link: %v", err)
	}
	// Changes: the diff shows the uncommitted edit.
	if _, err := svc.CodeWriteFile(ctx, conv.ID, "Ann", false, "notes.txt", []byte("remember the eggs\n")); err != nil {
		t.Fatalf("svc.CodeWriteFile: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	if d := svc.CodeDiff(cs); !strings.Contains(d, "-remember the milk") || !strings.Contains(d, "+remember the eggs") {
		t.Fatalf("diff: %q", d)
	}
	list, _, err := svc.CodeList(ctx, conv.ID, "", 2)
	if err != nil || len(list) < 3 {
		t.Fatalf("list: %v %v", list, err)
	}
	if data, _, err := svc.CodeReadFile(ctx, conv.ID, "hello.sh"); err != nil || string(data) != "echo hello from the session\n" {
		t.Fatalf("read: %q %v", data, err)
	}
	// Time limit.
	ev, _ = svc.CodeRun(ctx, conv.ID, "Ann", false, "sleep 60", 2*time.Second)
	if !ev.TimedOut {
		t.Fatalf("not timed out: %+v", ev)
	}
	// Stop keeps the workspace; using it starts it again.
	if err := svc.StopCode(ctx, conv.ID, "Ann"); err != nil {
		t.Fatal(err)
	}
	if cs, _ := svc.CodeSessionOf(conv.ID); cs.Status != "stopped" {
		t.Fatalf("after stop: %s", cs.Status)
	}
	ev, err = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat hello.sh", 0)
	if err != nil || !strings.Contains(ev.Output, "hello from the session") {
		t.Fatalf("after resume: %+v %v", ev, err)
	}
	// The log survives a restart of the Lounge (read back from disk).
	svc.code.live = nil
	if again, _ := svc.CodeEvents(cs, 0, 0); len(again) < len(evs) {
		t.Fatalf("log after reload: %d < %d", len(again), len(evs))
	}
	// Delete removes everything.
	cid := cs.ContainerID
	if err := svc.DeleteCode(ctx, conv.ID); err != nil {
		t.Fatal(err)
	}
	cl, _ := sandbox.Dial(ep, "")
	if exists, _, _ := cl.Running(ctx, cid); exists {
		t.Fatal("container left behind")
	}
	if _, ok := svc.CodeSessionOf(conv.ID); ok {
		t.Fatal("session left behind")
	}
}
