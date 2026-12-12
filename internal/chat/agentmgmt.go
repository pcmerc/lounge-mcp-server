package chat

// Managing agent accounts (Hermes, OpenClaw and other agents that use the
// Lounge through API tokens; apitokens.go): an owner besides the admins,
// pausing, limits on what each may do, posts that wait for a person's
// approval, how much each has used today, a log of what each did (never
// message contents), webhook deliveries, health, and alerts.
//
// The web package enforces the limits on every token request (agents.go)
// and delivers alerts (Lounge activity, push, email); this file keeps the
// state.

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/ids"
)

const (
	recAgentPost  = "agentpost"  // agent/id → HeldPost
	recAgentLog   = "agentlog"   // agent/YYYY-MM-DD → []AgentEvent
	recAgentHook  = "agenthook"  // agent → []Delivery (the latest)
	recAgentUse   = "agentuse"   // agent/YYYY-MM-DD → AgentUse
	recAgentAlert = "agentalert" // agent/kind → when it was raised
	recAgentSeen  = "agentseen"  // agent → AgentSeen

	agentLogDaysKey     = "agents.logdays"
	defaultAgentLogDays = 90
	maxAgentEventsDay   = 5000
	maxDeliveries       = 50
	heldPostDays        = 7
	maxHeldPosts        = 200

	// Alert kinds.
	AlertSilent   = "silent"
	AlertWebhook  = "webhook"
	AlertLimit    = "limit"
	AlertApproval = "approval"

	ActAgent = "agent" // an activity entry about an agent (an alert)
)

// AgentPolicy: what an agent may do, and how much.
type AgentPolicy struct {
	Rooms            []string `json:"rooms"`              // rooms it may post in (empty: any it's in)
	AllowCreateRooms bool     `json:"allow_create_rooms"` //
	AllowDirect      bool     `json:"allow_direct"`       // direct chats with people (bots are fine)
	MessagesPerHour  int      `json:"messages_per_hour"`  // 0: no cap
	QuestionsPerDay  int      `json:"questions_per_day"`  // ask_bot; 0: no cap
	TokensPerDay     int      `json:"tokens_per_day"`     // model tokens through bots (ask_bot, /v1); 0: no cap
	Approval         string   `json:"approval"`           // "", "all", "rooms"
	ApprovalRooms    []string `json:"approval_rooms"`     //
	SilentHours      int      `json:"silent_hours"`       // alert after this long without a call; 0: don't watch
}

// DefaultAgentPolicy is where a new agent starts: no new rooms or direct
// chats with people, sensible caps, watched for silence.
func DefaultAgentPolicy() AgentPolicy {
	return AgentPolicy{MessagesPerHour: 60, QuestionsPerDay: 200, SilentHours: 24, Rooms: []string{}, ApprovalRooms: []string{}}
}

// Rules: the agent's policy. Agents made before policies existed keep doing
// what they could.
func (a Agent) Rules() AgentPolicy {
	if a.Policy != nil {
		return *a.Policy
	}
	return AgentPolicy{AllowCreateRooms: true, AllowDirect: true, Rooms: []string{}, ApprovalRooms: []string{}}
}

// NeedsApproval: does a post in this conversation wait for a person?
func (p AgentPolicy) NeedsApproval(conv string) bool {
	switch p.Approval {
	case "all":
		return true
	case "rooms":
		return contains(p.ApprovalRooms, conv)
	}
	return false
}

// MayPostIn: is this room on its list (or is there no list)?
func (p AgentPolicy) MayPostIn(conv string) bool {
	return len(p.Rooms) == 0 || contains(p.Rooms, conv)
}

// WebhookLAN: may its webhook be on a private network? Only when an admin
// set it (an owner's goes to public addresses only).
func (a Agent) WebhookLAN() bool { return a.WebhookByAdmin || a.Policy == nil }

// CanManageAgent: admins, and the agent's owner.
func CanManageAgent(u User, a Agent) bool { return u.IsAdmin || (a.Owner != "" && a.Owner == u.ID) }

// AgentsFor: the agents someone can manage.
func (s *Service) AgentsFor(u User) []Agent {
	var out []Agent
	for _, a := range s.Agents() {
		if CanManageAgent(u, a) {
			out = append(out, a)
		}
	}
	return out
}

var convIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// SaveAgentPolicy checks and saves an agent's policy.
func (s *Service) SaveAgentPolicy(ctx context.Context, id string, p AgentPolicy) (Agent, error) {
	a, ok := s.AgentOf(id)
	if !ok {
		return Agent{}, ErrNotFound
	}
	for _, list := range [][]string{p.Rooms, p.ApprovalRooms} {
		if len(list) > 500 {
			return Agent{}, inputErr("up to 500 rooms")
		}
		for _, c := range list {
			if !convIDRe.MatchString(c) {
				return Agent{}, inputErr("that isn't a room")
			}
		}
	}
	if p.Rooms == nil {
		p.Rooms = []string{}
	}
	if p.ApprovalRooms == nil {
		p.ApprovalRooms = []string{}
	}
	for _, n := range []int{p.MessagesPerHour, p.QuestionsPerDay} {
		if n < 0 || n > 100000 {
			return Agent{}, inputErr("limits are 0 (none) to 100000")
		}
	}
	if p.TokensPerDay < 0 || p.TokensPerDay > 1_000_000_000 {
		return Agent{}, inputErr("the model budget is 0 (none) to 1,000,000,000 tokens a day")
	}
	if p.SilentHours < 0 || p.SilentHours > 24*30 {
		return Agent{}, inputErr("watch for silence over 0 (don't) to 720 hours")
	}
	switch p.Approval {
	case "", "all", "rooms":
	default:
		return Agent{}, inputErr("approval is off, all, or rooms")
	}
	a.Policy = &p
	return s.putAgent(ctx, a)
}

func (s *Service) putAgent(ctx context.Context, a Agent) (Agent, error) {
	if err := s.recPut(ctx, recAgent, a.User, jsonString(a)); err != nil {
		return Agent{}, err
	}
	return a, nil
}

// SetAgentOwner gives an agent a human owner ("" for none).
func (s *Service) SetAgentOwner(ctx context.Context, id, owner string) (Agent, error) {
	a, ok := s.AgentOf(id)
	if !ok {
		return Agent{}, ErrNotFound
	}
	if owner != "" {
		if s.IsAgent(owner) {
			return Agent{}, inputErr("an agent can't own an agent")
		}
		if _, err := s.store.GetUser(ctx, owner); err != nil {
			return Agent{}, inputErr("there's no one called %q", owner)
		}
	}
	a.Owner = owner
	return s.putAgent(ctx, a)
}

// SetAgentWebhook changes where an agent's mentions are sent. byAdmin:
// whether it may be on a private network.
func (s *Service) SetAgentWebhook(ctx context.Context, id, url string, byAdmin bool) (Agent, error) {
	a, ok := s.AgentOf(id)
	if !ok {
		return Agent{}, ErrNotFound
	}
	url = strings.TrimSpace(url)
	if url != "" {
		if len(url) > 500 {
			return Agent{}, inputErr("that address is too long")
		}
		if !strings.HasPrefix(url, "https://") && !(byAdmin && strings.HasPrefix(url, "http://")) {
			return Agent{}, inputErr("the webhook must be an https:// address")
		}
	}
	if url != a.Webhook {
		_ = s.recDel(ctx, recAgentHook, id) // a new address starts a new record
		s.clearAgentAlert(ctx, id, AlertWebhook)
	}
	a.Webhook, a.WebhookByAdmin = url, byAdmin
	if a.Secret == "" {
		a.Secret = randomSecret(20)
	}
	return s.putAgent(ctx, a)
}

// RotateAgentSecret gives an agent a new webhook signing secret.
func (s *Service) RotateAgentSecret(ctx context.Context, id string) (Agent, error) {
	a, ok := s.AgentOf(id)
	if !ok {
		return Agent{}, ErrNotFound
	}
	a.Secret = randomSecret(20)
	return s.putAgent(ctx, a)
}

// SetAgentPaused pauses or resumes an agent: while paused its tokens are
// refused and nothing is sent to its webhook.
func (s *Service) SetAgentPaused(ctx context.Context, id, by string, paused bool) (Agent, error) {
	a, ok := s.AgentOf(id)
	if !ok {
		return Agent{}, ErrNotFound
	}
	a.Paused = paused
	if paused {
		a.PausedBy, a.PausedAt = by, time.Now().UTC()
	} else {
		a.PausedBy, a.PausedAt = "", time.Time{}
	}
	s.NoteAgentEvent(id, AgentEvent{Action: map[bool]string{true: "paused", false: "resumed"}[paused], OK: true, Note: "by " + by})
	return s.putAgent(ctx, a)
}

// AgentPaused: a quick check on every request.
func (s *Service) AgentPaused(id string) bool {
	a, ok := s.AgentOf(id)
	return ok && a.Paused
}

// ---------------------------------------------------------------- usage and limits

// AgentUse is how much an agent used on one day.
type AgentUse struct {
	Day       string         `json:"day"`
	Messages  map[string]int `json:"messages"` // hour (00-23) → posts
	Questions int            `json:"questions"`
	Tokens    int            `json:"tokens"`
}

// MessagesThisHour counts the current hour's posts.
func (u AgentUse) MessagesThisHour(now time.Time) int { return u.Messages[now.UTC().Format("15")] }

var agentUseMu sync.Mutex

func (s *Service) agentUse(id string, now time.Time) AgentUse {
	day := now.UTC().Format("2006-01-02")
	u := AgentUse{Day: day, Messages: map[string]int{}}
	if v, ok := s.recGet(recAgentUse, id+"/"+day); ok {
		_ = jsonUnmarshal(v, &u)
		if u.Messages == nil {
			u.Messages = map[string]int{}
		}
	}
	return u
}

// AgentUsage: today's use.
func (s *Service) AgentUsage(id string) AgentUse { return s.agentUse(id, time.Now()) }

// ErrAgentLimit: the agent reached one of its limits.
type ErrAgentLimit struct{ What string }

func (e ErrAgentLimit) Error() string { return e.What }

// UseAgentAllowance checks a limit and counts one use of it: "post" or
// "question". It refuses (and raises an alert) when the limit is reached.
func (s *Service) UseAgentAllowance(ctx context.Context, id, kind string) error {
	a, ok := s.AgentOf(id)
	if !ok {
		return nil
	}
	p := a.Rules()
	agentUseMu.Lock()
	defer agentUseMu.Unlock()
	now := time.Now()
	u := s.agentUse(id, now)
	switch kind {
	case "post":
		h := now.UTC().Format("15")
		if p.MessagesPerHour > 0 && u.Messages[h] >= p.MessagesPerHour {
			s.agentLimitHit(ctx, a, fmt.Sprintf("reached its limit of %d messages an hour", p.MessagesPerHour))
			return ErrAgentLimit{fmt.Sprintf("this agent may post %d messages an hour; wait for the next hour", p.MessagesPerHour)}
		}
		u.Messages[h]++
	case "question":
		if p.QuestionsPerDay > 0 && u.Questions >= p.QuestionsPerDay {
			s.agentLimitHit(ctx, a, fmt.Sprintf("reached its limit of %d bot questions a day", p.QuestionsPerDay))
			return ErrAgentLimit{fmt.Sprintf("this agent may ask bots %d questions a day; that's used up for today (UTC)", p.QuestionsPerDay)}
		}
		if p.TokensPerDay > 0 && u.Tokens >= p.TokensPerDay {
			s.agentLimitHit(ctx, a, fmt.Sprintf("used its model budget of %d tokens for today", p.TokensPerDay))
			return ErrAgentLimit{"this agent's model budget for today is used up (UTC)"}
		}
		u.Questions++
	case "model":
		if p.TokensPerDay > 0 && u.Tokens >= p.TokensPerDay {
			s.agentLimitHit(ctx, a, fmt.Sprintf("used its model budget of %d tokens for today", p.TokensPerDay))
			return ErrAgentLimit{"this agent's model budget for today is used up (UTC)"}
		}
		return nil
	}
	return s.recPut(context.WithoutCancel(ctx), recAgentUse, id+"/"+u.Day, jsonString(u))
}

// AddAgentTokens counts model tokens an agent used through bots.
func (s *Service) AddAgentTokens(ctx context.Context, id string, n int) {
	if n <= 0 || !s.IsAgent(id) {
		return
	}
	agentUseMu.Lock()
	defer agentUseMu.Unlock()
	u := s.agentUse(id, time.Now())
	u.Tokens += n
	_ = s.recPut(context.WithoutCancel(ctx), recAgentUse, id+"/"+u.Day, jsonString(u))
}

func (s *Service) agentLimitHit(ctx context.Context, a Agent, what string) {
	s.NoteAgentEvent(a.User, AgentEvent{Action: "limit", OK: false, Error: what})
	s.raiseAgentAlert(ctx, a, AlertLimit, a.User+" "+what+".", 6*time.Hour)
}

// ---------------------------------------------------------------- posts waiting for approval

// HeldPost is a message an agent posted that waits for a person.
type HeldPost struct {
	ID      string    `json:"id"`
	Agent   string    `json:"agent"`
	Conv    string    `json:"conversation_id"`
	Text    string    `json:"text"`
	ReplyTo string    `json:"reply_to,omitempty"`
	Thread  string    `json:"thread,omitempty"`
	Bot     string    `json:"bot,omitempty"` // addressed to this bot (ask_bot)
	At      time.Time `json:"at"`
}

// HoldAgentPost keeps an agent's post until a person approves or rejects it.
func (s *Service) HoldAgentPost(ctx context.Context, h HeldPost) (HeldPost, error) {
	a, ok := s.AgentOf(h.Agent)
	if !ok {
		return HeldPost{}, ErrNotFound
	}
	if len(s.HeldPosts(h.Agent)) >= maxHeldPosts {
		return HeldPost{}, inputErr("%d posts are already waiting for approval", maxHeldPosts)
	}
	h.ID, h.At = ids.New(), time.Now().UTC()
	if err := s.recPut(ctx, recAgentPost, h.Agent+"/"+h.ID, jsonString(h)); err != nil {
		return HeldPost{}, err
	}
	s.NoteAgentEvent(h.Agent, AgentEvent{Action: "held", Conv: h.Conv, OK: true, Note: "waiting for approval"})
	s.raiseAgentAlert(ctx, a, AlertApproval, a.User+" has a post waiting for your approval.", 30*time.Minute)
	return h, nil
}

// HeldPosts: an agent's posts waiting for approval, oldest first.
func (s *Service) HeldPosts(agent string) []HeldPost {
	var out []HeldPost
	for _, v := range s.recEntries(recAgentPost, agent+"/") {
		var h HeldPost
		if jsonUnmarshal(v, &h) == nil {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// TakeHeldPost removes a waiting post (to post it, or not).
func (s *Service) TakeHeldPost(ctx context.Context, agent, id string) (HeldPost, error) {
	v, ok := s.recGet(recAgentPost, agent+"/"+id)
	if !ok {
		return HeldPost{}, ErrNotFound
	}
	var h HeldPost
	if err := jsonUnmarshal(v, &h); err != nil {
		return HeldPost{}, err
	}
	if err := s.recDel(ctx, recAgentPost, agent+"/"+id); err != nil {
		return HeldPost{}, err
	}
	return h, nil
}

// ---------------------------------------------------------------- what it did

// AgentEvent is one thing an agent did (never what it wrote).
type AgentEvent struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"`         // the tool or method, or paused, held, limit…
	Conv   string    `json:"conv,omitempty"` // the conversation, if any
	OK     bool      `json:"ok"`
	Error  string    `json:"error,omitempty"`
	Note   string    `json:"note,omitempty"`
	IP     string    `json:"ip,omitempty"`
}

// AgentSeen: when an agent last called, and from where.
type AgentSeen struct {
	At time.Time `json:"at"`
	IP string    `json:"ip,omitempty"`
}

type agentLogBuf struct {
	mu      sync.Mutex
	pending map[string][]AgentEvent
	seen    map[string]AgentSeen
	once    sync.Once
}

var agentLog = &agentLogBuf{pending: map[string][]AgentEvent{}, seen: map[string]AgentSeen{}}

// NoteAgentEvent adds to an agent's log (written every few seconds).
func (s *Service) NoteAgentEvent(agent string, e AgentEvent) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	e.Error = truncate(e.Error, 200)
	e.Note = truncate(e.Note, 200)
	agentLog.mu.Lock()
	agentLog.pending[agent] = append(agentLog.pending[agent], e)
	n := len(agentLog.pending[agent])
	agentLog.mu.Unlock()
	agentLog.once.Do(func() {
		go func() {
			for range time.Tick(5 * time.Second) {
				s.FlushAgentLog(context.Background())
			}
		}()
	})
	if n >= 50 {
		s.FlushAgentLog(context.Background())
	}
}

// NoteAgentSeen notes a call from an agent (its health).
func (s *Service) NoteAgentSeen(agent, ip string) {
	agentLog.mu.Lock()
	agentLog.seen[agent] = AgentSeen{At: time.Now().UTC(), IP: ip}
	agentLog.mu.Unlock()
}

// FlushAgentLog writes what's waiting.
func (s *Service) FlushAgentLog(ctx context.Context) {
	agentLog.mu.Lock()
	pending, seen := agentLog.pending, agentLog.seen
	agentLog.pending, agentLog.seen = map[string][]AgentEvent{}, map[string]AgentSeen{}
	agentLog.mu.Unlock()
	for agent, sn := range seen {
		_ = s.recPut(ctx, recAgentSeen, agent, jsonString(sn))
		s.clearAgentAlert(ctx, agent, AlertSilent)
	}
	for agent, evs := range pending {
		byDay := map[string][]AgentEvent{}
		for _, e := range evs {
			d := e.At.Format("2006-01-02")
			byDay[d] = append(byDay[d], e)
		}
		for d, add := range byDay {
			key := agent + "/" + d
			var list []AgentEvent
			if v, ok := s.recGet(recAgentLog, key); ok {
				_ = jsonUnmarshal(v, &list)
			}
			list = append(list, add...)
			if len(list) > maxAgentEventsDay {
				list = list[len(list)-maxAgentEventsDay:]
			}
			_ = s.recPut(ctx, recAgentLog, key, jsonString(list))
		}
	}
}

// AgentLastSeen: when an agent last called (the log, or its tokens).
func (s *Service) AgentLastSeen(agent string) AgentSeen {
	var best AgentSeen
	agentLog.mu.Lock()
	if sn, ok := agentLog.seen[agent]; ok {
		best = sn
	}
	agentLog.mu.Unlock()
	if v, ok := s.recGet(recAgentSeen, agent); ok {
		var sn AgentSeen
		if jsonUnmarshal(v, &sn) == nil && sn.At.After(best.At) {
			best = sn
		}
	}
	for _, t := range s.APITokens(agent) {
		if t.LastUsed.After(best.At) {
			best = AgentSeen{At: t.LastUsed, IP: t.LastIP}
		}
	}
	return best
}

// AgentEvents: an agent's log, newest first, up to limit, from before the
// given time (zero: now).
func (s *Service) AgentEvents(agent string, before time.Time, limit int) []AgentEvent {
	s.FlushAgentLog(context.Background())
	if before.IsZero() {
		before = time.Now().Add(time.Second)
	}
	if limit <= 0 || limit > 5000 {
		limit = 200
	}
	var out []AgentEvent
	day := before.UTC()
	for i := 0; i <= s.AgentLogDays() && len(out) < limit; i++ {
		d := day.AddDate(0, 0, -i).Format("2006-01-02")
		v, ok := s.recGet(recAgentLog, agent+"/"+d)
		if !ok {
			continue
		}
		var list []AgentEvent
		if jsonUnmarshal(v, &list) != nil {
			continue
		}
		for j := len(list) - 1; j >= 0 && len(out) < limit; j-- {
			if list[j].At.Before(before) {
				out = append(out, list[j])
			}
		}
	}
	return out
}

// AgentLogDays: how long agents' logs are kept.
func (s *Service) AgentLogDays() int {
	n, _ := strconv.Atoi(strings.TrimSpace(s.settingValues()[agentLogDaysKey]))
	if n <= 0 { // unset or not a number
		return defaultAgentLogDays
	}
	return n
}

// SetAgentLogDays sets how long agents' logs are kept (7 to 730 days).
func (s *Service) SetAgentLogDays(ctx context.Context, n int) error {
	if n < 7 || n > 730 {
		return inputErr("keep agents' logs 7 to 730 days")
	}
	if err := s.store.SetSetting(ctx, agentLogDaysKey, fmt.Sprint(n)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// ---------------------------------------------------------------- webhook deliveries

// Delivery is one webhook call to an agent.
type Delivery struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"` // mention, thread, test…
	Status int       `json:"status,omitempty"`
	OK     bool      `json:"ok"`
	Tries  int       `json:"tries"`
	Error  string    `json:"error,omitempty"`
	Millis int       `json:"ms"`
}

var deliveryMu sync.Mutex

// NoteDelivery keeps a webhook delivery, and raises an alert after three
// failures in a row (cleared by the next success).
func (s *Service) NoteDelivery(ctx context.Context, agent string, d Delivery) {
	d.Error = truncate(d.Error, 200)
	deliveryMu.Lock()
	list := s.Deliveries(agent)
	list = append([]Delivery{d}, list...)
	if len(list) > maxDeliveries {
		list = list[:maxDeliveries]
	}
	_ = s.recPut(context.WithoutCancel(ctx), recAgentHook, agent, jsonString(list))
	deliveryMu.Unlock()
	if d.OK {
		s.clearAgentAlert(ctx, agent, AlertWebhook)
		return
	}
	if failingRun(list) >= 3 {
		if a, ok := s.AgentOf(agent); ok {
			s.raiseAgentAlert(ctx, a, AlertWebhook, fmt.Sprintf("%s's webhook has failed %d times in a row (%s).", agent, failingRun(list), d.Error), 0)
		}
	}
}

func failingRun(list []Delivery) int {
	n := 0
	for _, d := range list {
		if d.OK {
			break
		}
		n++
	}
	return n
}

// Deliveries: an agent's latest webhook calls, newest first.
func (s *Service) Deliveries(agent string) []Delivery {
	var list []Delivery
	if v, ok := s.recGet(recAgentHook, agent); ok {
		_ = jsonUnmarshal(v, &list)
	}
	return list
}

// ---------------------------------------------------------------- health

// AgentHealth sums up an agent for the Agents screen.
type AgentHealth struct {
	Status      string    `json:"status"` // active, quiet, paused, failing, new
	LastSeen    time.Time `json:"last_seen,omitzero"`
	LastIP      string    `json:"last_ip,omitempty"`
	FailingHook int       `json:"failing_webhook,omitempty"`
	Held        int       `json:"held,omitempty"`
	Tokens      int       `json:"tokens"`
	Why         string    `json:"why,omitempty"`
}

// HealthOf works out an agent's status.
func (s *Service) HealthOf(a Agent) AgentHealth {
	seen := s.AgentLastSeen(a.User)
	h := AgentHealth{LastSeen: seen.At, LastIP: seen.IP, Held: len(s.HeldPosts(a.User))}
	for _, t := range s.APITokens(a.User) {
		if !t.Expired() {
			h.Tokens++
		}
	}
	if a.Webhook != "" {
		h.FailingHook = failingRun(s.Deliveries(a.User))
	}
	silent := a.Rules().SilentHours
	switch {
	case a.Paused:
		h.Status, h.Why = "paused", "paused by "+a.PausedBy
	case h.FailingHook >= 3:
		h.Status, h.Why = "failing", fmt.Sprintf("its webhook failed %d times in a row", h.FailingHook)
	case seen.At.IsZero():
		h.Status, h.Why = "new", "it hasn't called the Lounge yet"
	case silent > 0 && time.Since(seen.At) > time.Duration(silent)*time.Hour:
		h.Status, h.Why = "quiet", fmt.Sprintf("no calls for more than %d hours", silent)
	default:
		h.Status = "active"
	}
	return h
}

// ---------------------------------------------------------------- alerts

// OnAgentAlert is called (in its own goroutine) to tell people about an
// agent: its owner and the admins (web/agents.go).
func (s *Service) OnAgentAlert(fn func(a Agent, kind, text string)) {
	s.onAgentAlert = fn
	s.agentWatchOnce.Do(func() {
		go func() {
			for range time.Tick(5 * time.Minute) {
				s.WatchAgents(context.Background())
			}
		}()
	})
}

// raiseAgentAlert tells people once: an open alert isn't raised again
// until it's cleared; with every > 0 it's raised again after that long.
func (s *Service) raiseAgentAlert(ctx context.Context, a Agent, kind, text string, every time.Duration) {
	key := a.User + "/" + kind
	if v, ok := s.recGet(recAgentAlert, key); ok {
		t, _ := time.Parse(time.RFC3339, v)
		if every == 0 || time.Since(t) < every {
			return
		}
	}
	_ = s.recPut(context.WithoutCancel(ctx), recAgentAlert, key, time.Now().UTC().Format(time.RFC3339))
	s.NoteAgentEvent(a.User, AgentEvent{Action: "alert", OK: kind == AlertApproval, Note: kind})
	if fn := s.onAgentAlert; fn != nil {
		go fn(a, kind, text)
	}
}

func (s *Service) clearAgentAlert(ctx context.Context, agent, kind string) {
	if _, ok := s.recGet(recAgentAlert, agent+"/"+kind); ok {
		_ = s.recDel(context.WithoutCancel(ctx), recAgentAlert, agent+"/"+kind)
	}
}

// AddAgentNotice puts an alert in someone's "Mentions & replies".
func (s *Service) AddAgentNotice(ctx context.Context, user string, a Agent, text string) {
	name := a.User
	if u, err := s.store.GetUser(ctx, a.User); err == nil {
		name = u.Label()
	}
	s.addActivity(ctx, user, "", Activity{Kind: ActAgent, ByKind: KindUser, ByID: a.User, ByName: name, Excerpt: truncate(text, 300)})
}

// NotePausedMention tells someone who @mentioned a paused agent that it
// won't see it yet (once per conversation per pause).
func (s *Service) NotePausedMention(ctx context.Context, a Agent, act Activity) {
	if act.ByKind != KindUser || act.ByID == "" {
		return
	}
	key := "paused-" + a.User + "-" + act.ConversationID + "-" + a.PausedAt.Format("20060102150405")
	if _, ok := s.recGet(recAct, act.ByID+"/"+key); ok {
		return
	}
	name := a.User
	if u, err := s.store.GetUser(ctx, a.User); err == nil {
		name = u.Label()
	}
	s.addActivity(ctx, act.ByID, key, Activity{Kind: ActAgent, ConversationID: act.ConversationID, MessageID: act.MessageID, ByKind: KindUser, ByID: a.User, ByName: name,
		Excerpt: name + " is paused, so it won't see your message until it's resumed."})
}

// WatchAgents raises alerts for agents gone silent, and tidies: posts
// waiting too long, and logs past their time.
func (s *Service) WatchAgents(ctx context.Context) {
	s.FlushAgentLog(ctx)
	for _, a := range s.Agents() {
		silent := a.Rules().SilentHours
		if a.Paused || silent <= 0 {
			s.clearAgentAlert(ctx, a.User, AlertSilent)
		} else {
			seen := s.AgentLastSeen(a.User)
			since := seen.At
			if since.IsZero() {
				since = a.CreatedAt // never called: count from when it was made
			}
			if len(s.APITokens(a.User)) > 0 && time.Since(since) > time.Duration(silent)*time.Hour {
				what := "hasn't called the Lounge since " + since.Format("Jan 2 15:04 MST")
				if seen.At.IsZero() {
					what = "hasn't called the Lounge yet"
				}
				s.raiseAgentAlert(ctx, a, AlertSilent, fmt.Sprintf("%s %s (more than %d hours).", a.User, what, silent), 0)
			}
		}
		for _, h := range s.HeldPosts(a.User) {
			if time.Since(h.At) > heldPostDays*24*time.Hour {
				_, _ = s.TakeHeldPost(ctx, a.User, h.ID)
				s.NoteAgentEvent(a.User, AgentEvent{Action: "held_expired", Conv: h.Conv, OK: false, Note: "not approved within 7 days"})
			}
		}
		cut := time.Now().UTC().AddDate(0, 0, -s.AgentLogDays()).Format("2006-01-02")
		for k := range s.recEntries(recAgentLog, a.User+"/") {
			if day := k[strings.LastIndexByte(k, '/')+1:]; day < cut {
				_ = s.recDel(ctx, recAgentLog, k)
			}
		}
		for k := range s.recEntries(recAgentUse, a.User+"/") {
			if day := k[strings.LastIndexByte(k, '/')+1:]; day < cut {
				_ = s.recDel(ctx, recAgentUse, k)
			}
		}
	}
}

// forgetAgent deletes what's kept about an agent account (it was deleted).
func (s *Service) forgetAgent(ctx context.Context, id string) {
	if !s.IsAgent(id) {
		// Owners: their agents lose their owner.
		for _, a := range s.Agents() {
			if a.Owner == id {
				_, _ = s.SetAgentOwner(ctx, a.User, "")
			}
		}
		return
	}
	for _, rec := range []string{recAgentPost, recAgentLog, recAgentUse, recAgentAlert} {
		_ = s.recDelPrefix(ctx, rec, id+"/")
	}
	_ = s.recDel(ctx, recAgentHook, id)
	_ = s.recDel(ctx, recAgentSeen, id)
	_ = s.recDel(ctx, recAgent, id)
}
