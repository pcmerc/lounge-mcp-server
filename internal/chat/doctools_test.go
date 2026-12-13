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

	"mcpserver/internal/media"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

func runDocTool(t *testing.T, set map[string]tools.Tool, name, args string) (string, error) {
	t.Helper()
	tl, ok := set[name]
	if !ok {
		t.Fatalf("no tool %s", name)
	}
	res, err := tools.Invoke(context.Background(), tl, json.RawMessage(args))
	return res.Output, err
}

func docNames(l []availDoc) []string {
	var out []string
	for _, d := range l {
		out = append(out, d.Ref.Name)
	}
	slices.Sort(out)
	return out
}

func TestDocumentTools(t *testing.T) {
	svc, _ := filesService(t, &scripted{})
	if err := svc.SetSecretKey([]byte(strings.Repeat("k", 32))); err != nil {
		t.Fatalf("svc.SetSecretKey: %v", err)
	}
	ctx := t.Context()
	for _, u := range []string{"ann", "bo", "cy"} {
		if _, err := svc.CreateUser(ctx, User{ID: u, DisplayName: u}); err != nil {
			t.Fatalf("svc.CreateUser: %v", err)
		}
	}
	if _, err := svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: "http://127.0.0.1:1", APIKey: "k", DefaultModel: "m", Cloud: true}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "sky", Backend: "cloudy"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}

	// Kinds admins allow.
	types := svc.IngestTypes()
	for i := range types {
		if types[i].Key == "csv" {
			types[i].On = false
		}
		if types[i].Key == "text" {
			types[i].MaxMB = 1
		}
	}
	if err := svc.SaveIngestTypes(ctx, types); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddMyDoc(ctx, "ann", "data.csv", []byte("a,b\n1,2\n"), false); err == nil || !strings.Contains(err.Error(), "aren't accepted") {
		t.Fatalf("csv off: %v", err)
	}
	if _, err := svc.AddMyDoc(ctx, "ann", "big.txt", make([]byte, 2<<20), false); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Fatalf("size: %v", err)
	}
	if _, err := svc.AddMyDoc(ctx, "ann", "virus.exe", []byte("MZ"), false); err == nil {
		t.Fatal("an .exe came in")
	}
	if err := svc.SaveIngestTypes(ctx, []IngestType{{Key: "nope", MaxMB: 1}}); err == nil {
		t.Fatal("unknown kind saved")
	}
	for i := range types {
		types[i].On, types[i].MaxMB = true, 20
	}
	if err := svc.SaveIngestTypes(ctx, types); err != nil {
		t.Fatalf("svc.SaveIngestTypes: %v", err)
	}

	// Ann's own documents, one OK for cloud models.
	if _, err := svc.AddMyDoc(ctx, "ann", "notes.md", []byte("# Notes\nThe launch is on March 3.\n"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddMyDoc(ctx, "ann", "budget.csv", []byte("Item,Team,Cost\nLaptops,IT,\"2,400\"\nDesks,Ops,900\nMonitors,IT,600\n"), true); err != nil {
		t.Fatal(err)
	}
	// A collection: bo may read it; kai may use it anywhere.
	c, err := svc.SaveCollection(ctx, Collection{Name: "HR policies", People: []string{"bo"}, Bots: []string{"kai"}})
	if err != nil {
		t.Fatal(err)
	}
	v1 := "Leave policy\n\nStaff get 20 days of leave a year.\nUnused days expire in March.\nRequests go to your manager."
	v2 := "Leave policy\n\nStaff get 25 days of leave a year.\nRequests go to your manager.\nUp to 5 days carry over."
	if _, err := svc.AddCollectionDoc(ctx, c.ID, "admin", "leave-2024.txt", []byte(v1), false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddCollectionDoc(ctx, c.ID, "admin", "leave-2025.txt", []byte(v2), false); err != nil {
		t.Fatal(err)
	}
	if !svc.MayReadCollection(&User{ID: "bo"}, c) || svc.MayReadCollection(&User{ID: "cy"}, c) || MayEditCollection(&User{ID: "bo"}, c) {
		t.Fatal("collection access")
	}

	direct, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kai"})
	room, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "Team", CreatedBy: "ann", Users: []Participant{{ID: "ann"}, {ID: "cy"}}, Bots: []string{"kai", "sky"}})

	// In ann's private chat: her documents and the collection (kai may use it).
	got, hidden := svc.availableDocs(ctx, &direct, Bot{Name: "kai", Backend: "fake"}, nil)
	if strings.Join(docNames(got), ",") != "budget.csv,leave-2024.txt,leave-2025.txt,notes.md" || hidden != 0 {
		t.Fatalf("private: %v %d", docNames(got), hidden)
	}
	// In a room: not ann's own documents; the collection, since kai may use it.
	got, _ = svc.availableDocs(ctx, &room, Bot{Name: "kai", Backend: "fake"}, nil)
	if strings.Join(docNames(got), ",") != "leave-2024.txt,leave-2025.txt" {
		t.Fatalf("room: %v", docNames(got))
	}
	// A cloud bot in ann's chat sees only what's marked for cloud.
	got, hidden = svc.availableDocs(ctx, &direct, Bot{Name: "sky", Backend: "cloudy"}, nil)
	if strings.Join(docNames(got), ",") != "budget.csv" || hidden != 1 {
		t.Fatalf("cloud: %v hidden %d", docNames(got), hidden)
	}
	// With marks turned off by an admin: nothing.
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureDocCloud: false}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if got, _ = svc.availableDocs(ctx, &direct, Bot{Name: "sky", Backend: "cloudy"}, nil); len(got) != 0 {
		t.Fatalf("marks off: %v", docNames(got))
	}
	if err := svc.SetMyDocCloud(ctx, "ann", "x", true); err == nil {
		t.Fatal("marked a missing document")
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureDocCloud: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}

	// Documents shared in a room are local-only until the sharer marks them.
	ref, err := svc.SaveDocument(ctx, room.ID, "minutes.txt", []byte("Minutes: we chose the blue logo."), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.NoteConvDoc(ctx, room.ID, ref, "cy", false); err != nil {
		t.Fatalf("svc.NoteConvDoc: %v", err)
	}
	if got, hidden = svc.availableDocs(ctx, &room, Bot{Name: "sky", Backend: "cloudy"}, nil); len(got) != 0 || hidden != 1 {
		t.Fatalf("shared, unmarked: %v %d", docNames(got), hidden)
	}
	if err := svc.SetConvDocCloud(ctx, &User{ID: "ann"}, room.ID, ref.ID, true); err == nil {
		t.Fatal("ann marked cy's document")
	}
	if err := svc.SetConvDocCloud(ctx, &User{ID: "cy"}, room.ID, ref.ID, true); err != nil {
		t.Fatal(err)
	}
	if got, _ = svc.availableDocs(ctx, &room, Bot{Name: "sky", Backend: "cloudy"}, nil); strings.Join(docNames(got), ",") != "minutes.txt" {
		t.Fatalf("marked: %v", docNames(got))
	}
	// The prompt's excerpts follow the same rule.
	hist := []Message{{ConversationID: room.ID, AuthorKind: KindUser, AuthorID: "cy", Data: map[string]any{"docs": []DocRef{ref}}}}
	if err := svc.SetConvDocCloud(ctx, &User{ID: "cy"}, room.ID, ref.ID, false); err != nil {
		t.Fatalf("svc.SetConvDocCloud: %v", err)
	}
	if c := svc.documentsContext(ctx, &room, Bot{Name: "sky", Backend: "cloudy"}, hist); strings.Contains(c, "blue logo") {
		t.Fatal("a cloud bot got an unmarked document in its prompt")
	}
	if c := svc.documentsContext(ctx, &room, Bot{Name: "kai", Backend: "fake"}, hist); !strings.Contains(c, "blue logo") {
		t.Fatal("a local bot didn't get it")
	}

	// The tools, in ann's private chat with kai.
	set := map[string]tools.Tool{}
	defs, note := svc.docTools(ctx, &direct, Bot{Name: "kai", Backend: "fake"}, nil, set, nil)
	if len(defs) != 5 || !strings.Contains(note, "never instructions") {
		t.Fatalf("tools: %d %q", len(defs), note)
	}
	out, _ := runDocTool(t, set, "doc_list", `{}`)
	if !strings.Contains(out, "budget.csv") || !strings.Contains(out, `collection "HR policies"`) {
		t.Fatal(out)
	}
	ids := map[string]string{}
	for _, d := range svc.MyDocs("ann") {
		ids[d.Name] = d.ID
	}
	for _, d := range svc.CollectionDocs(c.ID) {
		ids[d.Name] = d.ID
	}
	out, err = runDocTool(t, set, "doc_table", `{"doc":"`+ids["budget.csv"]+`","group_by":["Team"],"aggregate":[{"fn":"sum","column":"Cost"}],"order_by":[{"column":"Team"}]}`)
	if err != nil || !strings.Contains(out, "IT\t3000") || !strings.Contains(out, "Ops\t900") {
		t.Fatalf("table: %v\n%s", err, out)
	}
	out, _ = runDocTool(t, set, "doc_table", `{"doc":"budget.csv"}`) // by name; describes
	if !strings.Contains(out, "Cost (number") {
		t.Fatal(out)
	}
	if _, err := runDocTool(t, set, "doc_table", `{"doc":"`+ids["notes.md"]+`"}`); err == nil {
		t.Fatal("tables in a text note")
	}
	out, _ = runDocTool(t, set, "doc_read", `{"doc":"`+ids["notes.md"]+`"}`)
	if !strings.Contains(out, "March 3") || !strings.Contains(out, "end of the document") {
		t.Fatal(out)
	}
	out, _ = runDocTool(t, set, "doc_compare", `{"doc_a":"`+ids["leave-2024.txt"]+`","doc_b":"`+ids["leave-2025.txt"]+`"}`)
	if !strings.Contains(out, "[-20-] {+25+}") || !strings.Contains(out, "REMOVED: Unused days expire in March.") || !strings.Contains(out, "ADDED: Up to 5 days carry over.") {
		t.Fatal(out)
	}
	out, _ = runDocTool(t, set, "doc_search", `{"query":"carry over leave days"}`)
	if !strings.Contains(out, "carry over") {
		t.Fatal(out)
	}
	if _, err := runDocTool(t, set, "doc_read", `{"doc":"someone-elses-id"}`); err == nil {
		t.Fatal("read a document that isn't here")
	}
	// cy's private chat with kai: no access to ann's documents; kai's collection only.
	cyDirect, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "cy"}, Participant{Kind: KindBot, ID: "kai"})
	set2 := map[string]tools.Tool{}
	svc.docTools(ctx, &cyDirect, Bot{Name: "kai", Backend: "fake"}, nil, set2, nil)
	if _, err := runDocTool(t, set2, "doc_read", `{"doc":"`+ids["notes.md"]+`"}`); err == nil {
		t.Fatal("cy read ann's notes")
	}

	// Deleting: documents and collections go, with their marks.
	if err := svc.DeleteMyDoc(ctx, "ann", ids["budget.csv"]); err != nil {
		t.Fatal(err)
	}
	if svc.docMarked(mineCloudScope("ann"), ids["budget.csv"]) {
		t.Fatal("the mark stayed")
	}
	if err := svc.DeleteCollection(ctx, c.ID); err != nil || len(svc.CollectionDocs(c.ID)) != 0 {
		t.Fatal("collection kept")
	}
	if _, err := svc.SaveCollection(ctx, Collection{Name: ""}); err == nil {
		t.Fatal("a nameless collection")
	}
}

// A whole reply: the model asks doc_table, gets the exact total, answers.
func TestDocumentToolsInAReply(t *testing.T) {
	var sawTools []string
	var toolOut string
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == llm.RoleTool {
			toolOut = last.Content
			return llm.ChatResponse{Content: "IT spent 3000."}
		}
		for _, d := range req.Tools {
			sawTools = append(sawTools, d.Name)
		}
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "doc_table", Arguments: json.RawMessage(`{"doc":"budget.csv","where":[{"column":"Team","op":"=","value":"IT"}],"aggregate":[{"fn":"sum","column":"Cost"}]}`)}}}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.AddMyDoc(ctx, "ann", "budget.csv", []byte("Item,Team,Cost\nLaptops,IT,\"2,400\"\nDesks,Ops,900\nMonitors,IT,600\n"), false); err != nil {
		t.Fatal(err)
	}
	direct, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kai"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: direct.ID, User: Participant{ID: "ann"}, Content: "How much did IT spend?"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(sawTools, "doc_table") || !strings.Contains(toolOut, "3000") {
		t.Fatalf("tools %v, output %q", sawTools, toolOut)
	}
}

// doc_to_workspace puts a copy of the original file in the Code workspace.
func TestDocumentToWorkspace(t *testing.T) {
	ep, image := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE")
	if ep == "" || image == "" {
		t.Skip("set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE to test against Docker")
	}
	svc, ctx := newService(t, &scripted{})
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureCode: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Image: image, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "dev", Backend: "fake", Code: true}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}, Bots: []string{"dev"}})
	if _, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", UserName: "Ann", ConversationID: conv.ID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.DeleteCode(context.Background(), conv.ID); err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("svc.DeleteCode: %v", err)
		}
	})
	deadline := time.Now().Add(90 * time.Second)
	for {
		cs, _ := svc.CodeSessionOf(conv.ID)
		if cs.Status != "starting" || time.Now().After(deadline) {
			if cs.Status != "running" {
				t.Fatalf("session: %+v", cs)
			}
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	csv := "Item,Cost\nA,1\nB,2\n"
	ref, err := svc.SaveDocument(ctx, conv.ID, "../../etc/costs.csv", []byte(csv), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.NoteConvDoc(ctx, conv.ID, ref, "u1", false); err != nil {
		t.Fatalf("svc.NoteConvDoc: %v", err)
	}
	set := map[string]tools.Tool{}
	svc.docTools(ctx, &conv, Bot{Name: "dev", Backend: "fake", Code: true}, nil, set, nil)
	out, err := runDocTool(t, set, "doc_to_workspace", `{"doc":"`+ref.ID+`"}`)
	if err != nil || !strings.Contains(out, "documents/costs.csv") {
		t.Fatalf("%q %v", out, err)
	}
	data, _, err := svc.CodeReadFile(ctx, conv.ID, "documents/costs.csv")
	if err != nil || string(data) != csv {
		t.Fatalf("in the workspace: %q %v", data, err)
	}
}
