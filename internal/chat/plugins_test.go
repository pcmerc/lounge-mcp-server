package chat

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"mcpserver/internal/plugins"
)

// fakeRepo serves a GitHub repository whose newest commit can be changed.
type fakeRepo struct {
	mu    sync.Mutex
	sha   string
	files map[string]string
	srv   *httptest.Server
}

func (r *fakeRepo) set(sha string, files map[string]string) {
	r.mu.Lock()
	r.sha, r.files = sha, files
	r.mu.Unlock()
}

func newFakeRepo(t *testing.T) *fakeRepo {
	r := &fakeRepo{}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case q.URL.Path == "/repos/o/r/commits/HEAD":
			if _, err := w.Write([]byte(r.sha)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		case q.URL.Path == "/o/r/zip/"+r.sha:
			var b bytes.Buffer
			zw := zip.NewWriter(&b)
			for n, text := range r.files {
				f, _ := zw.Create("r-" + r.sha[:7] + "/" + n)
				if _, err := f.Write([]byte(text)); err != nil {
					t.Errorf("f.Write: %v", err)
				}
			}
			zw.Close()
			if _, err := w.Write(b.Bytes()); err != nil {
				t.Errorf("w.Write: %v", err)
			}
		default:
			http.NotFound(w, q)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *fakeRepo) fetcher() *plugins.Fetcher {
	return &plugins.Fetcher{AllowPrivate: true, TestTransport: r.srv.Client().Transport.(*http.Transport), Rewrite: func(u string) string {
		u = strings.Replace(u, "https://api.github.com", r.srv.URL, 1)
		return strings.Replace(u, "https://codeload.github.com", r.srv.URL, 1)
	}}
}

const marketplace = `{"name":"demo","plugins":[{"name":"eng","source":"./eng","description":"Engineering"},{"name":"far","source":{"source":"github","repo":"x/y"}}]}`

func repoV1() map[string]string {
	return map[string]string{
		".claude-plugin/marketplace.json":     marketplace,
		"eng/.claude-plugin/plugin.json":      `{"name":"eng","version":"1.0.0","mcpServers":{"docs":{"type":"http","url":"https://mcp.example.com/mcp","headers":{"Authorization":"Bearer SECRET"}},"local":{"command":"npx","args":["-y","thing"],"env":{"TOKEN":"s3cret"}}}}`,
		"eng/skills/lint-review/SKILL.md":     "---\nname: lint-review\ndescription: Reviewing lint output\n---\nRead the lint output and group it.",
		"eng/skills/lint-review/scripts/x.py": "print('hi')",
		"eng/skills/research/SKILL.md":        "---\nname: research\ndescription: Clashes with a built-in name\n---\nDo research.",
		"eng/commands/ship.md":                "---\ndescription: Ship the change\nargument-hint: <version>\n---\nShip version $ARGUMENTS.",
		"eng/agents/cs-code-reviewer.md":      "---\nname: cs-code-reviewer\ndescription: Reviews code\nmodel: sonnet\ntools: Read, Grep\n---\nYou review code carefully.",
		"eng/hooks/hooks.json":                `{}`,
	}
}

func TestPluginInstallLifecycle(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	repo := newFakeRepo(t)
	svc.testFetcher = repo.fetcher()
	repo.set(strings.Repeat("1", 40), repoV1())

	// People can't install until admins allow it (off by default).
	if _, err := svc.BrowsePlugins(ctx, "bo", false, "o/r"); err == nil {
		t.Fatal("a person installed with people's installs off")
	}
	for _, bad := range []string{"http://github.com/o/r", "file:///etc/passwd", "https://u:p@github.com/o/r"} {
		if _, err := svc.BrowsePlugins(ctx, "ad", true, bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	b, err := svc.BrowsePlugins(ctx, "ad", true, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Catalog.Plugins) != 2 {
		t.Fatalf("%+v", b.Catalog.Plugins)
	}
	if _, ok := svc.BrowseOf(b.ID, "bo"); ok {
		t.Fatal("someone else's browse was usable")
	}
	if _, err := svc.InstallPlugin(ctx, "ad", true, PluginChoice{Browse: b.ID, Plugin: "far"}); err == nil {
		t.Fatal("installed a plugin from another repository")
	}
	inst, err := svc.InstallPlugin(ctx, "ad", true, PluginChoice{Browse: b.ID, Plugin: "eng",
		Skills: []string{"eng/skills/lint-review", "eng/skills/research"}, Commands: []string{"eng/commands/ship.md"},
		Agents: []string{"eng/agents/cs-code-reviewer.md"}, MCP: []string{"docs", "local"}})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]PluginItem{}
	for _, it := range inst.Items {
		kinds[it.Kind+":"+it.Path] = it
	}
	if len(inst.Items) != 5 { // two skills (research renamed), a command, an agent, the remote MCP server
		t.Fatalf("%+v\nleft %v", inst.Items, inst.Left)
	}
	// research is built in: it got the plugin's name before it.
	if it := kinds["skill:eng/skills/research"]; it.Name != "eng-research" {
		t.Fatalf("renamed to %q", it.Name)
	}
	sk, _ := svc.SkillByID(kinds["skill:eng/skills/lint-review"].ID)
	if sk.Status != SkillShared || sk.Source == nil || sk.Source.Install != inst.ID || len(sk.Files) != 1 || sk.Files[0].Name != "scripts/x.py" {
		t.Fatalf("%+v", sk)
	}
	cmd, _ := svc.SkillByID(kinds["command:eng/commands/ship.md"].ID)
	if cmd.Name != "ship" || !strings.Contains(cmd.Instructions, "/ship <version>") {
		t.Fatalf("%+v", cmd)
	}
	tmpl := svc.BotTemplates("anyone")
	if len(tmpl) != 1 || tmpl[0].Name != "cs-code-reviewer" || tmpl[0].DisplayName != "Code reviewer" || len(tmpl[0].ToolsHint) != 2 {
		t.Fatalf("%+v", tmpl)
	}
	// The remote server is added switched off, its header's value left out; the
	// program (stdio) isn't added: this server doesn't allow those.
	srv, ok := svc.MCPServerByName("docs")
	if !ok || srv.Enabled || srv.Headers["Authorization"] != "" || srv.URL != "https://mcp.example.com/mcp" {
		t.Fatalf("%+v", srv)
	}
	left := strings.Join(inst.Left, "\n")
	if !strings.Contains(left, "MCP server local") || !strings.Contains(left, "hooks") || strings.Contains(left, "s3cret") {
		t.Fatalf("left: %s", left)
	}

	// A person can't change an admin's (shared) install, nor claim a source.
	if _, err := svc.CheckPluginUpdate(ctx, inst.ID, "bo", false); err == nil {
		t.Fatal("a person checked an admin's install")
	}
	mine, err := svc.SaveSkill(ctx, "bo", false, Skill{Name: "mine", Description: "d", Instructions: "i", Source: &SkillSource{Install: inst.ID, Path: "x"}})
	if err != nil || mine.Source != nil {
		t.Fatalf("%v %+v", err, mine.Source)
	}

	// Up to date, then a new commit: lint-review changes, ship goes, a skill is new.
	up, err := svc.CheckPluginUpdate(ctx, inst.ID, "ad", true)
	if err != nil || !up.UpToDate {
		t.Fatalf("%+v %v", up, err)
	}
	v2 := repoV1()
	v2["eng/skills/lint-review/SKILL.md"] = "---\nname: lint-review\ndescription: Reviewing lint output\n---\nRead it, group it, rank it."
	delete(v2, "eng/commands/ship.md")
	v2["eng/skills/new-one/SKILL.md"] = "---\nname: new-one\ndescription: New\n---\nNew."
	repo.set(strings.Repeat("2", 40), v2)
	up, err = svc.CheckPluginUpdate(ctx, inst.ID, "ad", true)
	if err != nil || up.UpToDate {
		t.Fatalf("%+v %v", up, err)
	}
	got := map[string]string{}
	for _, c := range up.Changes {
		got[c.Path] = c.Change
	}
	if got["eng/skills/lint-review"] != "changed" || got["eng/commands/ship.md"] != "removed" || got["eng/skills/new-one"] != "new" || len(got) != 3 {
		t.Fatalf("%+v", up.Changes)
	}
	inst2, err := svc.UpdatePlugin(ctx, inst.ID, "ad", true, up.Browse, []string{"eng/skills/new-one"})
	if err != nil {
		t.Fatal(err)
	}
	if inst2.Commit != up.Newest {
		t.Fatal("commit not moved on")
	}
	sk2, _ := svc.SkillByID(sk.ID) // same skill, same id, new text
	if !strings.Contains(sk2.Instructions, "rank it") {
		t.Fatalf("%+v", sk2)
	}
	if _, ok := svc.SkillByID(cmd.ID); ok {
		t.Fatal("removed command still there")
	}
	found := false
	for _, s := range svc.Skills() {
		found = found || s.Name == "new-one"
	}
	if !found {
		t.Fatal("new skill not added")
	}

	// Uninstall removes all it added, and nothing else.
	if err := svc.UninstallPlugin(ctx, inst.ID, "ad", true); err != nil {
		t.Fatal(err)
	}
	for _, s := range svc.Skills() {
		if s.Source != nil {
			t.Fatalf("left %s", s.Name)
		}
	}
	if _, ok := svc.SkillByID(mine.ID); !ok {
		t.Fatal("removed someone's own skill")
	}
	if _, ok := svc.MCPServerByName("docs"); ok || len(svc.BotTemplates("ad")) != 0 || len(svc.PluginInstalls()) != 0 {
		t.Fatal("uninstall left things behind")
	}
}

func TestPluginPrivateInstall(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	repo := newFakeRepo(t)
	svc.testFetcher = repo.fetcher()
	repo.set(strings.Repeat("3", 40), repoV1())
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeaturePluginsUsers: true}); err != nil {
		t.Fatal(err)
	}
	b, err := svc.BrowsePlugins(ctx, "bo", false, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	inst, err := svc.InstallPlugin(ctx, "bo", false, PluginChoice{Browse: b.ID, Plugin: "eng", Skills: []string{"eng/skills/lint-review"},
		Agents: []string{"eng/agents/cs-code-reviewer.md"}, MCP: []string{"docs"}})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Shared || len(inst.Items) != 2 {
		t.Fatalf("%+v", inst)
	}
	if _, ok := svc.MCPServerByName("docs"); ok {
		t.Fatal("a person added an MCP server")
	}
	sk, _ := svc.SkillByID(inst.Items[0].ID)
	if sk.Status != SkillPrivate || !SkillUsableBy(sk, Bot{Owner: "bo"}) || SkillUsableBy(sk, Bot{Owner: "cy"}) {
		t.Fatalf("%+v", sk)
	}
	if len(svc.BotTemplates("cy")) != 0 || len(svc.BotTemplates("bo")) != 1 {
		t.Fatal("private template seen by others")
	}
	if err := svc.UninstallPlugin(ctx, inst.ID, "cy", false); err == nil {
		t.Fatal("someone else uninstalled it")
	}
	// Turning people's installs off stops new ones.
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeaturePluginsUsers: false}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.BrowsePlugins(ctx, "bo", false, "o/r"); err == nil {
		t.Fatal("installed with the setting off")
	}
	// The account goes: its private installs go too.
	svc.forgetUserPlugins(ctx, "bo")
	if _, ok := svc.SkillByID(sk.ID); ok || len(svc.PluginInstalls()) != 0 {
		t.Fatal("left behind")
	}
}

// Without AllowPrivate (the default), a repository on the local network is refused.
func TestPluginPrivateNetworkRefused(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	repo := newFakeRepo(t)
	f := repo.fetcher()
	f.AllowPrivate = false
	svc.testFetcher = f
	repo.set(strings.Repeat("4", 40), repoV1())
	if _, err := svc.BrowsePlugins(ctx, "ad", true, "o/r"); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("%v", err)
	}
}

// Deleting skills: several at once, each only if allowed; one from a plugin
// stays deleted (updates offer it as new), and a plugin left empty goes.
func TestDeleteSkillsBulkAndFromPlugin(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	repo := newFakeRepo(t)
	svc.testFetcher = repo.fetcher()
	repo.set(strings.Repeat("5", 40), repoV1())
	b, err := svc.BrowsePlugins(ctx, "ad", true, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	inst, err := svc.InstallPlugin(ctx, "ad", true, PluginChoice{Browse: b.ID, Plugin: "eng", Skills: []string{"eng/skills/lint-review"}, Commands: []string{"eng/commands/ship.md"}})
	if err != nil || len(inst.Items) != 2 {
		t.Fatalf("%v %+v", err, inst)
	}
	lint, cmd := inst.Items[0].ID, inst.Items[1].ID
	mine, _ := svc.SaveSkill(ctx, "bo", false, Skill{Name: "bos-own", Description: "d", Instructions: "i"})
	other, _ := svc.SaveSkill(ctx, "cy", false, Skill{Name: "cys-own", Description: "d", Instructions: "i"})

	// bo: his own goes; cy's and the admin's plugin skill don't.
	res, err := svc.DeleteSkills(ctx, []string{mine.ID, other.ID, lint, "nope", mine.ID}, "bo", false)
	if err != nil || len(res) != 4 || res[0].Error != "" || res[1].Error == "" || res[2].Error == "" || res[3].Error == "" {
		t.Fatalf("%v %+v", err, res)
	}
	if _, ok := svc.SkillByID(other.ID); !ok {
		t.Fatal("bo deleted cy's skill")
	}
	// The admin deletes one of the plugin's skills: the install forgets it.
	if _, err := svc.DeleteSkills(ctx, []string{lint}, "ad", true); err != nil {
		t.Fatal(err)
	}
	got, _ := svc.pluginInstall(inst.ID)
	if len(got.Items) != 1 || got.Items[0].ID != cmd {
		t.Fatalf("%+v", got.Items)
	}
	// An update (a new commit) doesn't bring it back, but offers it.
	v2 := repoV1()
	v2["eng/commands/ship.md"] += "\nAlso check the changelog."
	repo.set(strings.Repeat("6", 40), v2)
	up, err := svc.CheckPluginUpdate(ctx, inst.ID, "ad", true)
	if err != nil {
		t.Fatal(err)
	}
	isNew := false
	for _, c := range up.Changes {
		isNew = isNew || (c.Path == "eng/skills/lint-review" && c.Change == "new")
	}
	if !isNew {
		t.Fatalf("not offered again: %+v", up.Changes)
	}
	if _, err := svc.UpdatePlugin(ctx, inst.ID, "ad", true, up.Browse, nil); err != nil {
		t.Fatal(err)
	}
	for _, sk := range svc.Skills() {
		if sk.Name == "lint-review" {
			t.Fatal("the update brought the deleted skill back")
		}
	}
	// Its last skill goes: so does the install.
	if err := svc.DeleteSkill(ctx, cmd, "ad", true); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.pluginInstall(inst.ID); ok {
		t.Fatal("an empty install stayed")
	}
	if _, err := svc.DeleteSkills(ctx, nil, "ad", true); err == nil {
		t.Fatal("deleted nothing without saying so")
	}
}

// The local network is for admins' installs only, whatever the setting.
func TestPluginLocalNetworkAdminsOnly(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	if err := svc.SavePluginConfig(ctx, PluginConfig{AllowPrivate: true}); err != nil {
		t.Fatal(err)
	}
	if !svc.fetcher(true).AllowPrivate || svc.fetcher(false).AllowPrivate {
		t.Fatal("a person's fetch may reach the local network")
	}
	if err := svc.SavePluginConfig(ctx, PluginConfig{}); err != nil {
		t.Fatalf("svc.SavePluginConfig: %v", err)
	}
	if svc.fetcher(true).AllowPrivate {
		t.Fatal("admins reach the local network with it off")
	}
	if err := svc.SavePluginConfig(ctx, PluginConfig{UserQuotaMB: 20000}); err == nil {
		t.Fatal("saved an allowance over the limit")
	}
}

// People's private installs stop at their allowance; admins' don't count;
// and one repository at a time per person.
func TestPluginAllowanceAndOneFetch(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	repo := newFakeRepo(t)
	svc.testFetcher = repo.fetcher()
	files := repoV1()
	big := strings.Repeat("checklist line\n", 50000) // ~750 KB
	files["eng/skills/big-one/SKILL.md"] = "---\nname: big-one\ndescription: Big\n---\nBig."
	files["eng/skills/big-one/notes.md"] = big
	files["eng/skills/big-two/SKILL.md"] = "---\nname: big-two\ndescription: Big too\n---\nBig."
	files["eng/skills/big-two/notes.md"] = big
	repo.set(strings.Repeat("7", 40), files)
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeaturePluginsUsers: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if err := svc.SavePluginConfig(ctx, PluginConfig{UserQuotaMB: 1}); err != nil {
		t.Fatalf("svc.SavePluginConfig: %v", err)
	}

	if !startFetch("bo") {
		t.Fatal()
	}
	if _, err := svc.BrowsePlugins(ctx, "bo", false, "o/r"); err == nil || !strings.Contains(err.Error(), "already fetching") {
		t.Fatalf("two at once: %v", err)
	}
	endFetch("bo")
	b, err := svc.BrowsePlugins(ctx, "bo", false, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	inst, err := svc.InstallPlugin(ctx, "bo", false, PluginChoice{Browse: b.ID, Plugin: "eng", Skills: []string{"eng/skills/big-one", "eng/skills/big-two"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(inst.Items) != 1 || !strings.Contains(strings.Join(inst.Left, " "), "over your allowance") {
		t.Fatalf("items %+v left %v", inst.Items, inst.Left)
	}
	used, limit := svc.InstallAllowance("bo")
	if used > limit || used < 700000 {
		t.Fatalf("used %d of %d", used, limit)
	}
	// An admin's install doesn't count, nor stop at it.
	b2, _ := svc.BrowsePlugins(ctx, "ad", true, "o/r")
	if a, err := svc.InstallPlugin(ctx, "ad", true, PluginChoice{Browse: b2.ID, Plugin: "eng", Skills: []string{"eng/skills/big-one", "eng/skills/big-two"}}); err != nil || len(a.Items) != 2 {
		t.Fatalf("%v %+v", err, a)
	}
	if u, _ := svc.InstallAllowance("ad"); u != 0 {
		t.Fatalf("admin's shared install counted: %d", u)
	}
}

// An admin who stops sharing an installed skill: an update keeps it private.
func TestPluginUpdateKeepsStoppedSharing(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	repo := newFakeRepo(t)
	svc.testFetcher = repo.fetcher()
	repo.set(strings.Repeat("8", 40), repoV1())
	b, _ := svc.BrowsePlugins(ctx, "ad", true, "o/r")
	inst, err := svc.InstallPlugin(ctx, "ad", true, PluginChoice{Browse: b.ID, Plugin: "eng", Skills: []string{"eng/skills/lint-review"}})
	if err != nil {
		t.Fatal(err)
	}
	id := inst.Items[0].ID
	if _, err := svc.ShareSkill(ctx, id, "ad", true, false); err != nil {
		t.Fatal(err)
	}
	v2 := repoV1()
	v2["eng/skills/lint-review/SKILL.md"] = "---\nname: lint-review\ndescription: Reviewing lint output\n---\nNewer text."
	repo.set(strings.Repeat("9", 40), v2)
	up, err := svc.CheckPluginUpdate(ctx, inst.ID, "ad", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdatePlugin(ctx, inst.ID, "ad", true, up.Browse, nil); err != nil {
		t.Fatal(err)
	}
	sk, _ := svc.SkillByID(id)
	if !strings.Contains(sk.Instructions, "Newer text") || sk.Status != SkillPrivate {
		t.Fatalf("%s %q", sk.Status, sk.Instructions)
	}
}

// Sharing several: an admin's are shared at once, a person's go for review,
// each only if allowed, and ones already that way are left alone.
func TestShareSkillsBulk(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	a, _ := svc.SaveSkill(ctx, "bo", false, Skill{Name: "bo-a", Description: "d", Instructions: "i"})
	b, _ := svc.SaveSkill(ctx, "bo", false, Skill{Name: "bo-b", Description: "d", Instructions: "i"})
	c, _ := svc.SaveSkill(ctx, "cy", false, Skill{Name: "cy-c", Description: "d", Instructions: "i"})
	res, err := svc.ShareSkills(ctx, []string{a.ID, b.ID, c.ID}, "bo", false, true)
	if err != nil || len(res) != 3 || res[0].Status != SkillPending || res[1].Status != SkillPending || res[2].Error == "" {
		t.Fatalf("%v %+v", err, res)
	}
	res, _ = svc.ShareSkills(ctx, []string{a.ID, c.ID}, "ad", true, true) // the admin approves
	if res[0].Status != SkillShared || res[1].Status != SkillShared {
		t.Fatalf("%+v", res)
	}
	res, _ = svc.ShareSkills(ctx, []string{a.ID, b.ID}, "bo", false, false)
	if res[0].Status != SkillPrivate || res[1].Status != SkillPrivate {
		t.Fatalf("%+v", res)
	}
	if _, err := svc.ShareSkills(ctx, nil, "bo", false, true); err == nil {
		t.Fatal("shared nothing without saying so")
	}
}
