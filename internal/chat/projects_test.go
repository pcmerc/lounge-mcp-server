package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/media"
)

func TestCleanProjectPath(t *testing.T) {
	good := map[string]string{"index.html": "index.html", "./css/style.css": "css/style.css", `src\app.js`: "src/app.js", "My Page (1).html": "My Page (1).html"}
	for in, want := range good {
		if got, err := CleanProjectPath(in); err != nil || got != want {
			t.Errorf("%q → %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "../x", "a/../../b", "a//b", "dir/", "a/./b", "x\x00y", "a\nb", "con<>.txt", strings.Repeat("a/", 11) + "x", "a/ lead.txt"} {
		if got, err := CleanProjectPath(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestTakeFileBlocks(t *testing.T) {
	text := "Here's the site.\n\n```html index.html\n<h1>Hi</h1>\n```\n\nAnd styles:\n\n```css title=\"css/style.css\"\nh1{color:red}\n```\n\n" +
		"Run it with:\n\n```bash\npython -m http.server\n```\n\n```js\n// file: app.js\nconsole.log(1)\n```"
	out, files := takeFileBlocks(text)
	if len(files) != 3 || files[0].Path != "index.html" || files[1].Path != "css/style.css" || files[2].Path != "app.js" ||
		string(files[2].Data) != "console.log(1)\n" {
		t.Fatalf("files: %+v", files)
	}
	if !strings.Contains(out, "python -m http.server") || strings.Contains(out, "<h1>") || !strings.Contains(out, "📄 `index.html`") {
		t.Fatalf("text: %s", out)
	}
	// A bold file name on the line before a block (a habit of some models).
	out, files = takeFileBlocks("Sure:\n\n**main.py**\n```python\nprint('hi')\n```\nDone.")
	if len(files) != 1 || files[0].Path != "main.py" || strings.Contains(out, "print") || !strings.Contains(out, "Done.") {
		t.Fatalf("heading form: %q %+v", out, files)
	}
	// Paths are checked like any other.
	if _, files = takeFileBlocks("```html ../../evil.html\nx\n```"); len(files) != 0 {
		t.Fatalf("unsafe path taken: %+v", files)
	}
}

func filesService(t *testing.T, model llm.Model) (*Service, *media.Store) {
	t.Helper()
	svc, _ := newService(t, model)
	m, err := media.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc.EnableImages(m)
	return svc, m
}

func TestBotWritesFilesWithTool(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == llm.RoleTool {
			return llm.ChatResponse{Content: "Made you a page."}
		}
		if strings.Contains(lastUser(req), "blue") {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c2", Name: writeFilesToolName, Arguments: json.RawMessage(
				`{"files":[{"path":"style.css","content":"h1{color:blue}"}],"delete":["notes.txt"]}`)}}}
		}
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c1", Name: writeFilesToolName, Arguments: json.RawMessage(
			`{"project":"My Site","files":[{"path":"index.html","content":"<link rel=stylesheet href=style.css><h1>Hi</h1>"},{"path":"style.css","content":"h1{color:red}"},{"path":"notes.txt","content":"todo"}]}`)}}}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.SaveBot(ctx, Bot{Name: "dev", Backend: "fake", Files: FilesTool}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "bad", Backend: "fake", Files: "sometimes"}); err == nil {
		t.Fatal("bad files mode accepted")
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "dev"})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "make me a page"})
	if err != nil {
		t.Fatal(err)
	}
	p1, ok := ProjectOf(res.Replies[0])
	if !ok || p1.Name != "my-site" || p1.Version != 1 || len(p1.Files) != 3 || len(p1.Added) != 3 {
		t.Fatalf("first version: %+v", p1)
	}
	if model.reqs[0].MaxTokens != 8192 || !strings.Contains(model.reqs[0].Messages[0].Content, "write_files") {
		t.Fatalf("first request: max tokens %d, prompt %q", model.reqs[0].MaxTokens, model.reqs[0].Messages[0].Content)
	}
	// The history keeps paths and sizes, not the contents.
	all, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{IncludeTools: true})
	for _, m := range all {
		if m.Kind == MsgToolCall && strings.Contains(m.Content, "<h1>") {
			t.Fatalf("file contents kept in the tool call: %s", m.Content)
		}
	}

	res, err = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "make the title blue"})
	if err != nil {
		t.Fatal(err)
	}
	// The bot was shown the current files.
	sys := model.reqs[len(model.reqs)-2].Messages[0].Content
	if !strings.Contains(sys, `Current project "my-site", version 1`) || !strings.Contains(sys, "h1{color:red}") {
		t.Fatalf("context: %s", sys)
	}
	p2, _ := ProjectOf(res.Replies[0])
	if p2.Version != 2 || len(p2.Files) != 2 || strings.Join(p2.Changed, ",") != "style.css" || strings.Join(p2.Removed, ",") != "notes.txt" {
		t.Fatalf("second version: %+v", p2)
	}
	data, _, err := svc.ProjectFileData(p2, conv.ID, "style.css")
	if err != nil || string(data) != "h1{color:blue}" {
		t.Fatalf("file: %q %v", data, err)
	}
	same, _, _ := svc.ProjectFileData(p2, conv.ID, "index.html")
	old, _, _ := svc.ProjectFileData(p1, conv.ID, "index.html")
	if string(same) != string(old) {
		t.Fatal("unchanged file differs between versions")
	}
	_, hist, err := svc.ProjectAt(ctx, conv.ID, res.Replies[0].ID)
	if err != nil || len(hist) != 2 || hist[1].Version != 2 {
		t.Fatalf("history: %+v %v", hist, err)
	}
	// Deleting the newest version makes the one before it current.
	if _, err := svc.DeleteMessage(ctx, conv.ID, res.Replies[0].ID); err != nil {
		t.Fatal(err)
	}
	if cur, _, ok := svc.latestProject(ctx, conv.ID, "my-site"); !ok || cur.Version != 1 {
		t.Fatalf("current after deleting v2: %+v", cur)
	}
}

func TestBotWritesFilesWithBlocks(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		return llm.ChatResponse{Content: "Here you go:\n\n```python main.py\nprint('hello')\n```\n\nRun `python main.py`."}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.SaveBot(ctx, Bot{Name: "py", Backend: "fake", Files: FilesBlocks}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	room, err := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "Script Lab", CreatedBy: "ann", Users: []Participant{{Kind: KindUser, ID: "ann"}}, Bots: []string{"py"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Send(ctx, SendParams{ConversationID: room.ID, User: Participant{ID: "ann"}, Content: "a hello script please"})
	if err != nil {
		t.Fatal(err)
	}
	reply := res.Replies[0]
	p, ok := ProjectOf(reply)
	if !ok || p.Name != "script-lab" || len(p.Files) != 1 || p.Files[0].Path != "main.py" {
		t.Fatalf("project: %+v", p)
	}
	if strings.Contains(reply.Content, "print(") || !strings.Contains(reply.Content, "main.py") {
		t.Fatalf("reply text: %s", reply.Content)
	}
	if !strings.Contains(model.reqs[0].Messages[0].Content, "fenced code block") {
		t.Fatal("blocks instructions missing")
	}
	// Switched off: no instructions, nothing captured.
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureFiles: false}); err != nil {
		t.Fatal(err)
	}
	res, _ = svc.Send(ctx, SendParams{ConversationID: room.ID, User: Participant{ID: "ann"}, Content: "again"})
	if _, ok := ProjectOf(res.Replies[0]); ok || strings.Contains(model.last().Messages[0].Content, "fenced code block") {
		t.Fatal("files still on after switching off")
	}
}

func TestUploadFilesToProject(t *testing.T) {
	svc, _ := filesService(t, &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{Content: "ok"} }})
	ctx := t.Context()
	if _, err := svc.SaveBot(ctx, Bot{Name: "dev", Backend: "fake", Files: FilesTool}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "dev"})
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00binary")
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Project: "site",
		Files: []FileInput{{Path: "index.html", Data: []byte("<p>hi</p>")}, {Path: "img/logo.png", Data: png, Binary: true}}})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := ProjectOf(res.Message)
	if !ok || p.Name != "site" || len(p.Files) != 2 || len(res.Replies) != 0 {
		t.Fatalf("upload: %+v, replies %d", p, len(res.Replies))
	}
	if f, _ := p.file("img/logo.png"); !f.Binary {
		t.Fatal("binary file not marked")
	}
	// Same files again: refused, nothing changed.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Project: "site",
		Files: []FileInput{{Path: "index.html", Data: []byte("<p>hi</p>")}}}); err == nil {
		t.Fatal("unchanged upload accepted")
	}
	// Bots can't write binary files.
	if _, err := svc.buildVersion(conv.ID, "site", p, []FileInput{{Path: "x.bin", Data: png}}); err == nil {
		t.Fatal("bot wrote a binary file")
	}
}

// Small talk after files were made: the bot isn't handed the project, and
// its own turns don't carry "[project …]" notes it would copy.
func TestFilesStayOutOfSmallTalk(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if n == 0 {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c1", Name: writeFilesToolName, Arguments: json.RawMessage(
				`{"project":"site","files":[{"path":"index.html","content":"<h1>SECRET-MARKER</h1>"}]}`)}}}
		}
		if req.Messages[len(req.Messages)-1].Role == llm.RoleTool {
			return llm.ChatResponse{Content: "Made it."}
		}
		return llm.ChatResponse{Content: "Sure."}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.SaveBot(ctx, Bot{Name: "dev", Backend: "fake", Files: FilesTool}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "dev"})
	send := func(text string) {
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: text}); err != nil {
			t.Fatal(err)
		}
	}
	send("make me a page")
	if sys := model.reqs[0].Messages[0].Content; strings.Contains(sys, "No files yet") || !strings.Contains(sys, "don't mention files or projects") {
		t.Fatalf("first prompt: %s", sys)
	}
	for _, s := range []string{"how was your day?", "tell me a joke", "what's your favourite season?", "nice", "ok", "and why?", "lol"} {
		send(s)
	}
	req := model.reqs[len(model.reqs)-1]
	if sys := req.Messages[0].Content; strings.Contains(sys, "SECRET-MARKER") || !strings.Contains(sys, "Only bring them up if asked") {
		t.Fatalf("small talk got the files: %s", sys)
	}
	for _, m := range req.Messages {
		if m.Role == llm.RoleAssistant && strings.Contains(m.Content, "[project") {
			t.Fatalf("own turn carries a project note: %q", m.Content)
		}
	}
	send("change the heading in index.html")
	if sys := model.reqs[len(model.reqs)-1].Messages[0].Content; !strings.Contains(sys, "SECRET-MARKER") {
		t.Fatal("asking about the files didn't bring them back")
	}
}
