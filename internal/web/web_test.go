package web

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mcpserver"
	"mcpserver/internal/chat"
	"mcpserver/internal/imagegen/sdfake"
	"mcpserver/internal/llm"
	"mcpserver/internal/media"
	"mcpserver/internal/memory"
	"mcpserver/internal/prompts"
	"mcpserver/internal/server"
	"mcpserver/internal/tools"
	"mcpserver/internal/tts/ttsfake"
)

func init() { pbkdf2Iterations = 1000 } // keep tests fast

type rig struct {
	ts  *httptest.Server
	svc *chat.Service
	cfg Config // what the gateway was made with
	gw  *Gateway
}

func newRig(t *testing.T) *rig {
	t.Helper()
	reg := tools.NewRegistry()
	for _, tl := range tools.Builtins() {
		_ = reg.Register(tl)
	}
	_ = reg.Register(&tools.ShellTool{ToolName: "disk_usage", Command: "df"})
	mem, _ := memory.NewInMemory(nil, "")
	models := map[string]llm.Model{"echo": llm.Echo{}}
	svc := chat.NewService(chat.NewMemStore(nil), models, reg, mem, nil)
	mediaStore, err := media.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc.EnableImages(mediaStore)
	srv, err := server.New(server.Config{
		Prompts: prompts.NewStore(mcpserver.DefaultPrompts()), Tools: reg, Memory: mem,
		Chat: svc, Models: models, DefaultModel: "echo",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Server: srv, Chat: svc, Tools: reg, AllowSignup: true, Media: mediaStore}
	gw, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(gw.Handler())
	t.Cleanup(ts.Close)
	return &rig{ts: ts, svc: svc, cfg: cfg, gw: gw}
}

type client struct {
	t  *testing.T
	c  *http.Client
	ts *httptest.Server
}

func (r *rig) signup(t *testing.T, user string) *client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, c: &http.Client{Jar: jar}, ts: r.ts}
	status, body := c.post("/ui/auth/signup", map[string]string{"username": user, "password": "correct horse", "display_name": strings.ToUpper(user[:1]) + user[1:],
		"setup": r.gw.SetupToken()}) // the first account needs it; later ones ignore it
	if status != 200 {
		t.Fatalf("signup %s: %d %s", user, status, body)
	}
	return c
}

func (c *client) post(path string, v any) (int, []byte) {
	c.t.Helper()
	b, _ := json.Marshal(v)
	req, _ := http.NewRequest("POST", c.ts.URL+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Lounge", "1")
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, buf.Bytes()
}

// rpc returns the result, or fails the test on error unless wantErr is set.
func (c *client) rpc(method string, params any) (map[string]any, *struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}) {
	c.t.Helper()
	_, body := c.post("/ui/rpc", map[string]any{"id": 1, "method": method, "params": params})
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		c.t.Fatalf("%s: bad response %s", method, body)
	}
	var out map[string]any
	_ = json.Unmarshal(resp.Result, &out)
	return out, resp.Error
}

func (c *client) must(method string, params any) map[string]any {
	c.t.Helper()
	out, err := c.rpc(method, params)
	if err != nil {
		c.t.Fatalf("%s: %+v", method, err)
	}
	return out
}

func TestAuth(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	me := ann.must("bootstrap", nil)["me"].(map[string]any)
	if me["id"] != "ann" || me["is_admin"] != true {
		t.Fatalf("first account should be admin: %v", me)
	}
	bo := r.signup(t, "bo")
	if bo.must("bootstrap", nil)["me"].(map[string]any)["is_admin"] == true {
		t.Fatal("second account must not be admin")
	}
	if status, _ := r.signup(t, "cy").post("/ui/auth/signup", map[string]string{"username": "ann", "password": "whatever123"}); status != 409 {
		t.Fatalf("duplicate username: %d", status)
	}

	anon := &client{t: t, c: &http.Client{}, ts: r.ts}
	if status, _ := anon.post("/ui/rpc", map[string]any{"method": "bootstrap"}); status != 401 {
		t.Fatalf("anonymous rpc: %d", status)
	}
	if status, _ := anon.post("/ui/auth/login", map[string]string{"username": "ann", "password": "wrong password"}); status != 401 {
		t.Fatalf("wrong password: %d", status)
	}
	jar, _ := cookiejar.New(nil)
	fresh := &client{t: t, c: &http.Client{Jar: jar}, ts: r.ts}
	if status, body := fresh.post("/ui/auth/login", map[string]string{"username": "ANN", "password": "correct horse"}); status != 200 {
		t.Fatalf("login: %d %s", status, body)
	}
	fresh.must("bootstrap", nil)

	// Requests without the X-Lounge header (e.g. a cross-site form post) are refused.
	req, _ := http.NewRequest("POST", r.ts.URL+"/ui/rpc", strings.NewReader(`{"method":"bootstrap"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := fresh.c.Do(req)
	if resp.StatusCode != 403 {
		t.Fatalf("missing CSRF header: %d", resp.StatusCode)
	}

	// Tampered cookie is rejected.
	u, _ := http.NewRequest("GET", r.ts.URL, nil)
	for _, ck := range jar.Cookies(u.URL) {
		ck.Value = strings.Replace(ck.Value, ".", "x.", 1)
		jar.SetCookies(u.URL, []*http.Cookie{ck})
	}
	if status, _ := fresh.post("/ui/rpc", map[string]any{"method": "bootstrap"}); status != 401 {
		t.Fatalf("tampered cookie: %d", status)
	}
}

func TestRoomPermissions(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo"}})

	pub := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "public", "bots": []string{"parrot"}})
	priv := ann.must("createRoom", map[string]any{"title": "Back office", "visibility": "private", "users": []string{"bo"}})

	// Public rooms are listed and readable by anyone; private ones are invisible to outsiders.
	rooms := cy.must("listRooms", nil)["rooms"].([]any)
	if len(rooms) != 1 || rooms[0].(map[string]any)["title"] != "Lobby" {
		t.Fatalf("cy sees rooms %v", rooms)
	}
	if _, e := cy.rpc("getMessages", map[string]any{"conversation_id": priv["id"]}); e == nil || e.Code != -32002 {
		t.Fatalf("cy read a private room: %+v", e)
	}
	if _, e := cy.rpc("join", map[string]any{"conversation_id": priv["id"]}); e == nil {
		t.Fatal("cy joined a private room")
	}
	bo.must("getMessages", map[string]any{"conversation_id": priv["id"]}) // invited member

	// Posting in a public room joins you.
	cy.must("send", map[string]any{"conversation_id": pub["id"], "content": "hello lobby"})
	conv := cy.must("getConversation", map[string]any{"conversation_id": pub["id"]})
	found := false
	for _, p := range conv["participants"].([]any) {
		found = found || p.(map[string]any)["id"] == "cy"
	}
	if !found {
		t.Fatal("posting should have joined cy to the public room")
	}
	// Identity can't be spoofed: the gateway ignores any user in params.
	cy.must("send", map[string]any{"conversation_id": pub["id"], "content": "I am ann", "user": map[string]string{"id": "ann"}})
	time.Sleep(50 * time.Millisecond)
	msgs := ann.must("getMessages", map[string]any{"conversation_id": pub["id"]})["messages"].([]any)
	for _, m := range msgs {
		mm := m.(map[string]any)
		if mm["content"] == "I am ann" && mm["author_id"] != "cy" {
			t.Fatalf("spoofed author: %v", mm)
		}
	}

	// Only members invite; only creator/admin deletes.
	if _, e := cy.rpc("invite", map[string]any{"conversation_id": priv["id"], "user_id": "cy"}); e == nil {
		t.Fatal("outsider invited themselves to a private room")
	}
	if _, e := bo.rpc("deleteRoom", map[string]any{"conversation_id": priv["id"]}); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-creator deleted a room: %+v", e)
	}
	ann.must("deleteRoom", map[string]any{"conversation_id": priv["id"]})
}

func TestDirectAndBots(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")

	// Non-admins can't hand out restricted (shell) tools; admins can.
	if _, e := bo.rpc("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "ops", "backend": "echo", "tools": []string{"disk_usage"}}}); e == nil || e.Code != codeForbidden {
		t.Fatalf("restricted tool allowed: %+v", e)
	}
	bo.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "bobot", "backend": "echo", "tools": []string{"current_time", "memory_add"},
		"avatar": "🤖", "color": "#336699", "persona": "Bo's helper"}})
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "ops", "backend": "echo", "tools": []string{"disk_usage"}}})

	// Only owner or admin edits; owner is kept on edit; names can't be stolen.
	if _, e := cy.rpc("saveBot", map[string]any{"bot": map[string]any{"name": "bobot", "backend": "echo"}}); e == nil || e.Code != codeForbidden {
		t.Fatalf("cy edited bo's bot: %+v", e)
	}
	if _, e := cy.rpc("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "bobot", "backend": "echo"}}); e == nil {
		t.Fatal("cy overwrote bobot via is_new")
	}
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "bobot", "backend": "echo", "bio": "edited by admin"}})
	b, _ := r.svc.Store().GetBot(context.Background(), "bobot")
	if b.Owner != "bo" || b.Bio != "edited by admin" {
		t.Fatalf("bot after admin edit: %+v", b)
	}

	// Direct conversations: reused, private to the two people.
	d1 := ann.must("openDirect", map[string]any{"kind": "user", "id": "bo"})
	d2 := bo.must("openDirect", map[string]any{"kind": "user", "id": "ann"})
	if d1["id"] != d2["id"] || d1["kind"] != "direct" {
		t.Fatalf("direct not shared: %v %v", d1["id"], d2["id"])
	}
	if _, e := cy.rpc("getMessages", map[string]any{"conversation_id": d1["id"]}); e == nil {
		t.Fatal("cy read ann and bo's direct messages")
	}
	if _, e := cy.rpc("send", map[string]any{"conversation_id": d1["id"], "content": "hi"}); e == nil {
		t.Fatal("cy posted into ann and bo's direct conversation")
	}
	if _, e := ann.rpc("invite", map[string]any{"conversation_id": d1["id"], "user_id": "cy"}); e == nil {
		t.Fatal("invited a third person into a direct conversation")
	}

	// Direct with a bot replies (async): the reply lands in the history.
	dm := cy.must("openDirect", map[string]any{"kind": "bot", "id": "bobot"})
	cy.must("send", map[string]any{"conversation_id": dm["id"], "content": "ping"})
	deadline := time.Now().Add(2 * time.Second)
	for {
		msgs := cy.must("getMessages", map[string]any{"conversation_id": dm["id"]})["messages"].([]any)
		if len(msgs) == 2 && msgs[1].(map[string]any)["content"] == "echo: ping" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no bot reply: %v", msgs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Profile updates.
	cy.must("updateMe", map[string]any{"display_name": "Cy Twombly", "avatar": "🎨", "color": "#884422", "persona": "Painter", "traits": []string{"loose"}})
	if _, e := cy.rpc("updateMe", map[string]any{"display_name": "Cy", "color": "red"}); e == nil {
		t.Fatal("invalid colour accepted")
	}
}

func TestEventStream(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo"}})
	room := ann.must("createRoom", map[string]any{"title": "Live", "visibility": "public", "bots": []string{"parrot"}})
	ann.must("send", map[string]any{"conversation_id": room["id"], "content": "before connecting"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", r.ts.URL+"/ui/events?conversation_id="+room["id"].(string), nil)
	resp, err := ann.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		ann.must("send", map[string]any{"conversation_id": room["id"], "content": "while connected"})
	}()

	seen := map[string]bool{}
	sc := bufio.NewScanner(resp.Body)
	var event string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "data: ") {
			var m map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			switch event {
			case "message":
				seen[m["content"].(string)] = true
			case "typing":
				seen["typing"] = true
			}
		}
		if seen["before connecting"] && seen["echo: before connecting"] && seen["while connected"] && seen["echo: while connected"] && seen["typing"] {
			return
		}
	}
	t.Fatalf("stream ended early; saw %v", seen)
}

func TestDeleteDirect(t *testing.T) {
	r := newRig(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy")
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo", "tools": []string{"memory_add"}}})

	dm := ann.must("openDirect", map[string]any{"kind": "user", "id": "bo"})
	ann.must("send", map[string]any{"conversation_id": dm["id"], "content": "secret plans"})
	room := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "public"})

	// Outsiders can't delete it, and deleteDirect refuses rooms.
	if _, e := cy.rpc("deleteDirect", map[string]any{"conversation_id": dm["id"]}); e == nil {
		t.Fatal("outsider deleted a direct conversation")
	}
	if _, e := ann.rpc("deleteDirect", map[string]any{"conversation_id": room["id"]}); e == nil || e.Code != codeForbidden {
		t.Fatalf("deleteDirect on a room: %+v", e)
	}

	// Bo is watching live when Ann deletes it.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", r.ts.URL+"/ui/events?conversation_id="+dm["id"].(string), nil)
	resp, err := bo.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	gotGone := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var event string
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event: ") {
				event = strings.TrimPrefix(line, "event: ")
			}
			if event == "gone" && strings.HasPrefix(line, "data: ") {
				gotGone <- line
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)

	// The other person in the conversation can delete it (not just its creator).
	bo.must("deleteDirect", map[string]any{"conversation_id": dm["id"]})
	select {
	case line := <-gotGone:
		if !strings.Contains(line, `"reason":"deleted"`) {
			t.Fatalf("gone event: %s", line)
		}
	case <-ctx.Done():
		t.Fatal("watcher wasn't told the conversation was deleted")
	}
	if _, e := ann.rpc("getMessages", map[string]any{"conversation_id": dm["id"]}); e == nil {
		t.Fatal("messages still readable after delete")
	}
	convs := ann.must("myConversations", nil)["conversations"].([]any)
	for _, c := range convs {
		if c.(map[string]any)["id"] == dm["id"] {
			t.Fatal("deleted conversation still listed")
		}
	}
	// Opening a new DM with the same person starts fresh.
	fresh := ann.must("openDirect", map[string]any{"kind": "user", "id": "bo"})
	if fresh["id"] == dm["id"] {
		t.Fatal("expected a new conversation id")
	}
	if msgs := ann.must("getMessages", map[string]any{"conversation_id": fresh["id"]})["messages"].([]any); len(msgs) != 0 {
		t.Fatalf("fresh DM has old messages: %v", msgs)
	}
}

// parseJSON decodes a JSON object reply, failing the test if there is a
// reply that isn't one.
func (c *client) parseJSON(body []byte) map[string]any {
	c.t.Helper()
	var out map[string]any
	if len(bytes.TrimSpace(body)) == 0 {
		return out
	}
	if err := json.Unmarshal(body, &out); err != nil {
		c.t.Fatalf("reply is not a JSON object: %v: %.200s", err, body)
	}
	return out
}

func (c *client) get(path string) (int, []byte) {
	c.t.Helper()
	resp, err := c.c.Get(c.ts.URL + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, buf.Bytes()
}

func TestImages(t *testing.T) {
	r := newRig(t)
	sd := sdfake.New(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy") // ann is admin

	// Only admins manage generators; passwords never come back.
	gen := map[string]any{"name": "studio", "url": sd.URL, "password": "hunter2", "width": 512}
	if _, e := bo.rpc("saveImageBackend", gen); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin saved a generator: %+v", e)
	}
	saved := ann.must("saveImageBackend", gen)
	if saved["has_password"] != true || saved["password"] != nil {
		t.Fatalf("saved generator leaks or lost password: %v", saved)
	}
	probe := ann.must("probeImageBackend", map[string]any{"name": "studio", "url": sd.URL})
	if probe["ok"] != true || len(probe["checkpoints"].([]any)) != 2 {
		t.Fatalf("probe: %v", probe)
	}
	if _, e := bo.rpc("probeImageBackend", map[string]any{"name": "studio", "url": sd.URL, "rescan": true}); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin probed a generator: %+v", e)
	}
	sd.NewModel = "fresh.safetensors"
	probe = ann.must("probeImageBackend", map[string]any{"name": "studio", "url": sd.URL, "rescan": true})
	if probe["rescanned"] != true || len(probe["checkpoints"].([]any)) != 3 || probe["loaded"] == "" {
		t.Fatalf("rescan probe: %v", probe)
	}
	adminView := ann.must("listImageBackends", nil)["backends"].([]any)[0].(map[string]any)
	userView := bo.must("listImageBackends", nil)["backends"].([]any)[0].(map[string]any)
	if adminView["url"] != sd.URL || userView["url"] != nil || userView["name"] != "studio" {
		t.Fatalf("views: admin=%v user=%v", adminView, userView)
	}
	boot := bo.must("bootstrap", nil)["images"].(map[string]any)
	if boot["enabled"] != true || len(boot["generators"].([]any)) != 1 {
		t.Fatalf("bootstrap images: %v", boot)
	}

	// A person creates a picture in a private room.
	room := ann.must("createRoom", map[string]any{"title": "Studio", "visibility": "private", "users": []string{"bo"}})
	bo.must("generateImage", map[string]any{"conversation_id": room["id"], "prompt": "a lighthouse at night", "shape": "landscape"})
	var img map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for img == nil && time.Now().Before(deadline) {
		for _, m := range ann.must("getMessages", map[string]any{"conversation_id": room["id"]})["messages"].([]any) {
			mm := m.(map[string]any)
			if d, ok := mm["data"].(map[string]any); ok && d["images"] != nil {
				img = d["images"].([]any)[0].(map[string]any)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if img == nil || img["prompt"] != "a lighthouse at night" {
		t.Fatalf("no picture posted: %v", img)
	}
	path := "/ui/media/" + room["id"].(string) + "/" + img["id"].(string) + ".png"
	status, body := bo.get(path)
	if status != 200 || !bytes.HasPrefix(body, []byte("\x89PNG")) {
		t.Fatalf("member fetch: %d %q", status, body[:min(8, len(body))])
	}
	if status, _ := cy.get(path); status != 404 {
		t.Fatalf("outsider fetched a private picture: %d", status)
	}
	anon := &client{t: t, c: &http.Client{}, ts: r.ts}
	if status, _ := anon.get(path); status != 401 {
		t.Fatalf("anonymous fetch: %d", status)
	}
	if status, _ := bo.get("/ui/media/" + room["id"].(string) + "/..%2f..%2fetc%2fpasswd"); status != 404 {
		t.Fatalf("traversal attempt: %d", status)
	}
	// Slideshow: every picture in order, with who posted it; outsiders get nothing.
	ann.must("send", map[string]any{"conversation_id": room["id"], "content": "nice!"})
	ann.must("generateImage", map[string]any{"conversation_id": room["id"], "prompt": "a harbour at dawn"})
	var shared []any
	for deadline := time.Now().Add(3 * time.Second); len(shared) < 2 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		shared = bo.must("listImages", map[string]any{"conversation_id": room["id"]})["images"].([]any)
	}
	if len(shared) != 2 {
		t.Fatalf("listImages: %v", shared)
	}
	first, second := shared[0].(map[string]any), shared[1].(map[string]any)
	if first["image"].(map[string]any)["prompt"] != "a lighthouse at night" || first["author_id"] != "bo" ||
		second["image"].(map[string]any)["prompt"] != "a harbour at dawn" || second["author_id"] != "ann" {
		t.Fatalf("listImages order/authors: %v", shared)
	}
	if _, e := cy.rpc("listImages", map[string]any{"conversation_id": room["id"]}); e == nil {
		t.Fatal("outsider listed a private room's pictures")
	}
	// Outsiders can't generate into a private room.
	if _, e := cy.rpc("generateImage", map[string]any{"conversation_id": room["id"], "prompt": "x"}); e == nil {
		t.Fatal("outsider generated into a private room")
	}
	// Deleting the room removes the picture.
	ann.must("deleteRoom", map[string]any{"conversation_id": room["id"]})
	if status, _ := ann.get(path); status != 404 {
		t.Fatalf("picture survived room delete: %d", status)
	}
}

func TestVoices(t *testing.T) {
	r := newRig(t)
	fake := ttsfake.New(t)
	ann, bo, cy := r.signup(t, "ann"), r.signup(t, "bo"), r.signup(t, "cy") // ann is admin

	srv := map[string]any{"name": "silero", "kind": "silero_tts_api", "url": fake.URL}
	if _, e := bo.rpc("saveTTSBackend", srv); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin saved a voice server: %+v", e)
	}
	probe := ann.must("probeTTSBackend", srv)
	if probe["ok"] != true || len(probe["voices"].([]any)) != 6 || probe["sample_seconds"].(float64) <= 0 || probe["sample_error"] != "" {
		t.Fatalf("probe: %v", probe)
	}
	ann.must("saveTTSBackend", srv)
	if v := bo.must("bootstrap", nil)["voices"].(map[string]any); v["enabled"] != true || len(v["servers"].([]any)) != 1 {
		t.Fatalf("bootstrap voices: %v", v)
	}
	if userView := bo.must("listTTSBackends", nil)["backends"].([]any)[0].(map[string]any); userView["url"] != nil {
		t.Fatalf("non-admin sees server address: %v", userView)
	}
	lv := bo.must("listVoices", map[string]any{"backend": "silero"})
	if vs := lv["voices"].([]any); len(vs) != 6 || vs[0] != "en_0" {
		t.Fatalf("voices: %v", vs)
	}
	if d := lv["details"].([]any)[4].(map[string]any); d["id"] != "aidar" || d["language_name"] != "Russian" {
		t.Fatalf("voice details: %v", d)
	}
	status, body := bo.get("/ui/voice-preview?backend=silero&speaker=en_1")
	if status != 200 || !bytes.HasPrefix(body, []byte("RIFF")) {
		t.Fatalf("preview: %d", status)
	}
	// Previews are cached and answer Range requests (Safari needs both).
	n := len(fake.Spoken())
	req, _ := http.NewRequest("GET", bo.ts.URL+"/ui/voice-preview?backend=silero&speaker=en_1", nil)
	req.Header.Set("Range", "bytes=0-1")
	resp, err := bo.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || len(fake.Spoken()) != n {
		t.Fatalf("preview range: %d, server asked again: %v", resp.StatusCode, len(fake.Spoken()) != n)
	}
	// A Russian voice previews in Russian, so it works.
	if status, _ := bo.get("/ui/voice-preview?backend=silero&speaker=aidar"); status != 200 {
		t.Fatalf("Russian preview: %d", status)
	}

	// A bot with a voice, in a private room with ann and bo.
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "parrot", "backend": "echo", "voice_backend": "silero", "voice_speaker": "en_0"}})
	room := ann.must("createRoom", map[string]any{"title": "Radio", "visibility": "private", "users": []string{"bo"}, "bots": []string{"parrot"}})
	ann.must("send", map[string]any{"conversation_id": room["id"], "content": "testing 1 2 3"})
	var reply map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for reply == nil && time.Now().Before(deadline) {
		for _, m := range bo.must("getMessages", map[string]any{"conversation_id": room["id"]})["messages"].([]any) {
			if mm := m.(map[string]any); mm["author_id"] == "parrot" {
				reply = mm
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	path := "/ui/audio/" + room["id"].(string) + "/" + reply["id"].(string)
	status, body = bo.get(path)
	if status != 200 || !bytes.HasPrefix(body, []byte("RIFF")) {
		t.Fatalf("listen: %d %s", status, body)
	}
	// Browsers revalidate: same voice and text -> 304; the ETag changes with the voice.
	req, _ = http.NewRequest("GET", bo.ts.URL+path, nil)
	resp, err = bo.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	etag := resp.Header.Get("ETag")
	req.Header.Set("If-None-Match", etag)
	if resp, err = bo.c.Do(req); err != nil || resp.StatusCode != http.StatusNotModified || !strings.Contains(resp.Header.Get("Cache-Control"), "no-cache") {
		t.Fatalf("revalidation: %v %v", resp.StatusCode, err)
	}
	resp.Body.Close()
	if spoken := fake.Spoken(); !strings.Contains(spoken[len(spoken)-1], "one two three") {
		t.Errorf("numbers not spoken as words: %q", spoken)
	}
	if status, _ := cy.get(path); status != 404 {
		t.Fatalf("outsider listened to a private room: %d", status)
	}
	// People without a voice: a clear 400.
	var annMsg string
	for _, m := range bo.must("getMessages", map[string]any{"conversation_id": room["id"]})["messages"].([]any) {
		if mm := m.(map[string]any); mm["author_id"] == "ann" {
			annMsg = mm["id"].(string)
		}
	}
	if status, body := bo.get("/ui/audio/" + room["id"].(string) + "/" + annMsg); status != 400 || !strings.Contains(string(body), "doesn't have a voice") {
		t.Fatalf("no-voice: %d %s", status, body)
	}
	// A Russian voice can't read English: a clear message, without asking the server.
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "parrot", "backend": "echo", "voice_backend": "silero", "voice_speaker": "aidar"}})
	n = len(fake.Spoken())
	if status, body := bo.get(path); status != 400 || !strings.Contains(string(body), "Russian voice") || len(fake.Spoken()) != n {
		t.Fatalf("Russian voice reading English: %d %s", status, body)
	}
	// Requests to one server take turns.
	ann.must("saveBot", map[string]any{"bot": map[string]any{"name": "parrot", "backend": "echo", "voice_backend": "silero", "voice_speaker": "en_2"}})
	fake.Delay = 30 * time.Millisecond
	done := make(chan int, 4)
	for _, sp := range []string{"en_0", "en_2", "en_10", "baya"} {
		go func() { st, _ := bo.get("/ui/voice-preview?backend=silero&speaker=" + sp); done <- st }()
	}
	for range 4 {
		if st := <-done; st != 200 {
			t.Errorf("parallel preview: %d", st)
		}
	}
	if m := fake.MaxInFlight(); m != 1 {
		t.Errorf("voice server got %d requests at once; want 1", m)
	}
	// Profiles can pick a voice; bad ones are refused.
	bo.must("updateMe", map[string]any{"display_name": "Bo", "voice_backend": "silero", "voice_speaker": "en_1"})
	if _, e := bo.rpc("updateMe", map[string]any{"display_name": "Bo", "voice_backend": "nope", "voice_speaker": "x"}); e == nil {
		t.Fatal("accepted unknown voice server")
	}
}

// Past the per-person limit, the oldest stream is closed for the new one
// (a refused new stream left the page someone was looking at without
// updates); idle streams ping as events the page can see.
func TestEventStreamsOldestGivesWay(t *testing.T) {
	old := streamPing
	streamPing = 200 * time.Millisecond
	defer func() { streamPing = old }()
	r := newRig(t)
	ann := r.signup(t, "ann")
	room := ann.must("createRoom", map[string]any{"title": "Many tabs", "visibility": "public"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	open := func() *http.Response {
		req, _ := http.NewRequestWithContext(ctx, "GET", r.ts.URL+"/ui/events?conversation_id="+room["id"].(string), nil)
		resp, err := ann.c.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%v %v", err, resp)
		}
		return resp
	}
	var all []*http.Response
	for i := 0; i < maxStreamsPerUser+1; i++ {
		all = append(all, open())
	}
	defer func() {
		for _, x := range all {
			x.Body.Close()
		}
	}()
	// The first one ends; the newest gets pings.
	if _, err := io.ReadAll(all[0].Body); err != nil && !strings.Contains(err.Error(), "context") {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(all[len(all)-1].Body)
	for sc.Scan() {
		if sc.Text() == "event: ping" {
			return
		}
	}
	t.Fatal("no ping on the newest stream")
}
