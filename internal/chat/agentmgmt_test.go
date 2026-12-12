package chat

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAgentManagement(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	for _, id := range []string{"ann", "bo", "hermes"} {
		if _, err := svc.CreateUser(ctx, User{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	pol := DefaultAgentPolicy()
	if _, err := svc.SaveAgent(ctx, Agent{User: "hermes", CreatedBy: "ann", Policy: &pol}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var alerts []string
	svc.OnAgentAlert(func(a Agent, kind, text string) { mu.Lock(); alerts = append(alerts, kind); mu.Unlock() })
	got := func() []string {
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), alerts...)
	}

	// Owners manage theirs; others don't.
	if _, err := svc.SetAgentOwner(ctx, "hermes", "hermes"); err == nil {
		t.Fatal("an agent owns itself")
	}
	a, _ := svc.SetAgentOwner(ctx, "hermes", "bo")
	if !CanManageAgent(User{ID: "bo"}, a) || CanManageAgent(User{ID: "ann"}, a) || !CanManageAgent(User{ID: "ann", IsAdmin: true}, a) {
		t.Fatal("who manages")
	}
	if len(svc.AgentsFor(User{ID: "bo"})) != 1 || len(svc.AgentsFor(User{ID: "ann"})) != 0 {
		t.Fatal("agents for")
	}
	// Owners' webhooks: https only (admins may use http on their network).
	if _, err := svc.SetAgentWebhook(ctx, "hermes", "http://10.0.0.5/hook", false); err == nil {
		t.Fatal("an owner's http webhook")
	}
	a, err := svc.SetAgentWebhook(ctx, "hermes", "https://hooks.example.com/x", false)
	if err != nil || a.WebhookLAN() || a.Secret == "" {
		t.Fatalf("%+v %v", a, err)
	}
	// Policy checks.
	bad := []AgentPolicy{{MessagesPerHour: -1}, {Approval: "maybe"}, {Rooms: []string{"../x"}}, {SilentHours: 9999}}
	for i, p := range bad {
		if _, err := svc.SaveAgentPolicy(ctx, "hermes", p); err == nil {
			t.Errorf("policy %d saved", i)
		}
	}
	pol = AgentPolicy{MessagesPerHour: 2, QuestionsPerDay: 1, TokensPerDay: 100, Approval: "rooms", ApprovalRooms: []string{"r1"}, Rooms: []string{"r1", "r2"}, SilentHours: 1}
	if a, err = svc.SaveAgentPolicy(ctx, "hermes", pol); err != nil || !a.Rules().NeedsApproval("r1") || a.Rules().NeedsApproval("r2") || a.Rules().MayPostIn("r3") {
		t.Fatalf("%+v %v", a, err)
	}
	// Limits.
	for i := 0; i < 2; i++ {
		if err := svc.UseAgentAllowance(ctx, "hermes", "post"); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.UseAgentAllowance(ctx, "hermes", "post"); err == nil {
		t.Fatal("a third post this hour")
	}
	if err := svc.UseAgentAllowance(ctx, "hermes", "question"); err != nil {
		t.Fatal(err)
	}
	svc.AddAgentTokens(ctx, "hermes", 150)
	if err := svc.UseAgentAllowance(ctx, "hermes", "model"); err == nil {
		t.Fatal("over the model budget")
	}
	if u := svc.AgentUsage("hermes"); u.Questions != 1 || u.Tokens != 150 || u.MessagesThisHour(time.Now()) != 2 {
		t.Fatalf("%+v", u)
	}
	if k := got(); len(k) != 1 || k[0] != AlertLimit { // raised once, not for each refusal
		t.Fatalf("alerts %v", k)
	}
	// People who aren't agents have no limits.
	if err := svc.UseAgentAllowance(ctx, "ann", "post"); err != nil {
		t.Fatal(err)
	}
	// Held posts.
	h, err := svc.HoldAgentPost(ctx, HeldPost{Agent: "hermes", Conv: "r1", Text: "hello"})
	if err != nil || len(svc.HeldPosts("hermes")) != 1 {
		t.Fatal(err)
	}
	if k := got(); k[len(k)-1] != AlertApproval {
		t.Fatalf("alerts %v", k)
	}
	if x, err := svc.TakeHeldPost(ctx, "hermes", h.ID); err != nil || x.Text != "hello" {
		t.Fatal(err)
	}
	if _, err := svc.TakeHeldPost(ctx, "hermes", h.ID); err == nil {
		t.Fatal("taken twice")
	}
	// Webhook deliveries: three failures raise one alert, a success clears it.
	for i := 0; i < 4; i++ {
		svc.NoteDelivery(ctx, "hermes", Delivery{Kind: "mention", Error: "it answered 500", Status: 500})
	}
	a, _ = svc.AgentOf("hermes")
	if h := svc.HealthOf(a); h.Status != "failing" || h.FailingHook != 4 {
		t.Fatalf("%+v", h)
	}
	if n := strings.Count(strings.Join(got(), ","), AlertWebhook); n != 1 {
		t.Fatalf("webhook alerts %d", n)
	}
	svc.NoteDelivery(ctx, "hermes", Delivery{Kind: "mention", OK: true, Status: 200})
	if h := svc.HealthOf(a); h.Status != "new" {
		t.Fatalf("%+v", h)
	}
	// Silence: a token, never used, an hour and more after it was made.
	if _, _, err := svc.CreateAPIToken(ctx, User{ID: "hermes"}, "bo", "laptop", []string{ScopeRead}, 30); err != nil {
		t.Fatal(err)
	}
	a.CreatedAt = time.Now().Add(-2 * time.Hour)
	if err := svc.recPut(ctx, recAgent, "hermes", jsonString(a)); err != nil {
		t.Fatalf("svc.recPut: %v", err)
	}
	svc.WatchAgents(ctx)
	if k := got(); k[len(k)-1] != AlertSilent {
		t.Fatalf("alerts %v", k)
	}
	svc.NoteAgentSeen("hermes", "203.0.113.9")
	svc.NoteAgentEvent("hermes", AgentEvent{Action: "send_message", Conv: "r1", OK: true})
	svc.FlushAgentLog(ctx)
	a, _ = svc.AgentOf("hermes")
	if h := svc.HealthOf(a); h.Status != "active" || h.LastIP != "203.0.113.9" {
		t.Fatalf("%+v", h)
	}
	if _, ok := svc.recGet(recAgentAlert, "hermes/"+AlertSilent); ok {
		t.Fatal("the silence alert wasn't cleared")
	}
	ev := svc.AgentEvents("hermes", time.Time{}, 10)
	if len(ev) == 0 || ev[0].Action != "send_message" {
		t.Fatalf("%+v", ev)
	}
	// Pausing.
	if a, _ = svc.SetAgentPaused(ctx, "hermes", "bo", true); !svc.AgentPaused("hermes") || svc.HealthOf(a).Status != "paused" {
		t.Fatal("not paused")
	}
	svc.NotePausedMention(ctx, a, Activity{Kind: ActMention, ConversationID: "r1", MessageID: "m1", ByKind: KindUser, ByID: "ann"})
	svc.NotePausedMention(ctx, a, Activity{Kind: ActMention, ConversationID: "r1", MessageID: "m2", ByKind: KindUser, ByID: "ann"})
	if acts, _ := svc.Activities("ann"); len(acts) != 1 || acts[0].Kind != ActAgent || !strings.Contains(acts[0].Excerpt, "paused") {
		t.Fatalf("%+v", acts)
	}
	// An owner's account going: the agent loses its owner. The agent going: its records too.
	svc.forgetAgent(ctx, "bo")
	if a, _ = svc.AgentOf("hermes"); a.Owner != "" {
		t.Fatal("owner kept")
	}
	svc.forgetAgent(ctx, "hermes")
	if svc.IsAgent("hermes") || len(svc.recEntries(recAgentLog, "hermes/")) != 0 {
		t.Fatal("agent records kept")
	}
	// Older agents keep what they could do.
	if r := (Agent{}).Rules(); !r.AllowCreateRooms || !r.AllowDirect || r.MessagesPerHour != 0 {
		t.Fatalf("%+v", r)
	}
}
