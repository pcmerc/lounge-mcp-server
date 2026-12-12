package chat

// Daily counts for the admin dashboard: messages, bot replies, who was
// active (posted or had the Lounge open) and the busiest conversations and
// bots, per day in the server's time zone. They're kept in memory, written
// out (records stats: YYYY-MM-DD) at most once a minute, and dropped after
// 90 days. Encrypted messages count like any other; nothing of what's
// written is kept here.

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

const statsDays = 90

// DayStats is one day's counts.
type DayStats struct {
	Day         string         `json:"day"`
	Messages    int            `json:"messages"`            // by people
	BotMessages int            `json:"bot_messages"`        // by bots
	Users       []string       `json:"users"`               // who posted or had the Lounge open
	Convs       map[string]int `json:"convs"`               // conversation → messages
	Bots        map[string]int `json:"bots"`                // bot → replies
	BotConvs    map[string]int `json:"bot_convs,omitempty"` // "bot/conversation" → replies (to leave a bot out of the busiest rooms)

	// API access (apitokens.go): agent accounts' messages are counted here,
	// not with people's.
	AgentMessages  int            `json:"agent_messages,omitempty"`
	Agents         map[string]int `json:"agents,omitempty"`          // agent → messages
	APIRequests    int            `json:"api_requests,omitempty"`    // accepted requests with a token
	APITokens      map[string]int `json:"api_tokens,omitempty"`      // token id → requests
	APIPosts       map[string]int `json:"api_posts,omitempty"`       // token id → messages posted
	APICompletions int            `json:"api_completions,omitempty"` // bots answering through the API (/v1, ask_bot)
	APILimited     int            `json:"api_limited,omitempty"`     // requests refused for going too fast
	APIBadAuth     int            `json:"api_bad_auth,omitempty"`    // requests with a bad or expired token
	WebhookFails   map[string]int `json:"webhook_fails,omitempty"`   // agent → webhook calls that failed
	WebhookOK      int            `json:"webhook_ok,omitempty"`
}

type statsState struct {
	mu    sync.Mutex
	days  map[string]*DayStats
	users map[string]map[string]bool // day → user set
	dirty map[string]bool
	last  time.Time
}

func statsDay(t time.Time) string { return t.In(time.Local).Format("2006-01-02") }

// statsFor is a day's counts, loaded from the records the first time (lock held).
func (s *Service) statsFor(day string) *DayStats {
	st := &s.stats
	if st.days == nil {
		st.days, st.users, st.dirty = map[string]*DayStats{}, map[string]map[string]bool{}, map[string]bool{}
	}
	if d, ok := st.days[day]; ok {
		return d
	}
	d := &DayStats{Day: day}
	if v, ok := s.recGet(recStats, day); ok {
		_ = jsonUnmarshal(v, d)
	}
	if d.Convs == nil {
		d.Convs = map[string]int{}
	}
	if d.Bots == nil {
		d.Bots = map[string]int{}
	}
	set := map[string]bool{}
	for _, u := range d.Users {
		set[u] = true
	}
	st.days[day], st.users[day] = d, set
	return d
}

// countMessage adds a new message to today's counts.
func (s *Service) countMessage(m Message) {
	if m.Kind != MsgMessage {
		return
	}
	st := &s.stats
	st.mu.Lock()
	day := statsDay(m.CreatedAt)
	d := s.statsFor(day)
	d.Convs[m.ConversationID]++
	switch m.AuthorKind {
	case KindBot:
		d.BotMessages++
		d.Bots[m.AuthorID]++
		d.BotConvs = bump(d.BotConvs, m.AuthorID+"/"+m.ConversationID, 1)
	case KindUser:
		if s.IsAgent(m.AuthorID) {
			d.AgentMessages++
			d.Agents = bump(d.Agents, m.AuthorID, 1)
			break
		}
		d.Messages++
		s.noteUserLocked(day, m.AuthorID)
	}
	st.dirty[day] = true
	st.mu.Unlock()
	s.flushStats(false)
}

// NoteActive: someone has the Lounge open (counted once a day).
func (s *Service) NoteActive(userID string) {
	st := &s.stats
	st.mu.Lock()
	day := statsDay(time.Now())
	s.statsFor(day)
	if !st.users[day][userID] {
		s.noteUserLocked(day, userID)
		st.dirty[day] = true
	}
	st.mu.Unlock()
	s.flushStats(false)
}

func (s *Service) noteUserLocked(day, userID string) {
	if set := s.stats.users[day]; !set[userID] {
		set[userID] = true
		s.stats.days[day].Users = append(s.stats.days[day].Users, userID)
	}
}

// flushStats writes changed days (at most once a minute, unless now).
func (s *Service) flushStats(now bool) {
	st := &s.stats
	st.mu.Lock()
	if len(st.dirty) == 0 || (!now && time.Since(st.last) < time.Minute) {
		st.mu.Unlock()
		return
	}
	st.last = time.Now()
	out := map[string]string{}
	for day := range st.dirty {
		out[day] = jsonString(st.days[day])
	}
	st.dirty = map[string]bool{}
	// Forget days older than statsDays, and keep only a week in memory.
	cutoff := statsDay(time.Now().AddDate(0, 0, -statsDays))
	week := statsDay(time.Now().AddDate(0, 0, -7))
	for day := range st.days {
		if day < week && out[day] == "" {
			delete(st.days, day)
			delete(st.users, day)
		}
	}
	st.mu.Unlock()
	ctx := context.Background()
	for day, v := range out {
		_ = s.recPut(ctx, recStats, day, v)
	}
	for day := range s.recEntries(recStats, "") {
		if day < cutoff {
			_ = s.recDel(ctx, recStats, day)
		}
	}
}

// Stats is the last n days' counts, oldest first (days with nothing included).
func (s *Service) Stats(n int) []DayStats {
	s.flushStats(true)
	n = max(1, min(n, statsDays))
	st := &s.stats
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]DayStats, 0, n)
	for i := n - 1; i >= 0; i-- {
		d := *s.statsFor(statsDay(time.Now().AddDate(0, 0, -i)))
		d.Users = append([]string(nil), d.Users...)
		d.Convs = copyCounts(d.Convs)
		d.Bots = copyCounts(d.Bots)
		d.BotConvs = copyCounts(d.BotConvs)
		d.Agents, d.APITokens, d.APIPosts, d.WebhookFails = copyCounts(d.Agents), copyCounts(d.APITokens), copyCounts(d.APIPosts), copyCounts(d.WebhookFails)
		out = append(out, d)
	}
	return out
}

func copyCounts(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Count is a name and how many.
type Count struct {
	ID string `json:"id"`
	N  int    `json:"n"`
}

// TopCounts adds up a map over days and returns the largest few.
func TopCounts(days []DayStats, pick func(DayStats) map[string]int, n int) []Count {
	sum := map[string]int{}
	for _, d := range days {
		for k, v := range pick(d) {
			sum[k] += v
		}
	}
	out := make([]Count, 0, len(sum))
	for k, v := range sum {
		out = append(out, Count{k, v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].ID < out[j].ID
	})
	return out[:min(n, len(out))]
}

// forgetBotStats drops a deleted bot from every day's counts, so it no
// longer shows among the busiest bots. Its replies still count in the day's
// totals (they were sent).
func (s *Service) forgetBotStats(name string) {
	st := &s.stats
	st.mu.Lock()
	days := map[string]bool{}
	for day := range s.recEntries(recStats, "") {
		days[day] = true
	}
	for day := range st.days {
		days[day] = true
	}
	for day := range days {
		d := s.statsFor(day)
		if _, ok := d.Bots[name]; ok {
			delete(d.Bots, name)
			st.dirty[day] = true
		}
		for k := range d.BotConvs {
			if strings.HasPrefix(k, name+"/") {
				delete(d.BotConvs, k)
				st.dirty[day] = true
			}
		}
	}
	st.mu.Unlock()
	s.flushStats(true)
	_ = s.recDel(context.Background(), recDashHide, name)
}

func bump(m map[string]int, k string, n int) map[string]int {
	if m == nil {
		m = map[string]int{}
	}
	m[k] += n
	return m
}

// noteAPI changes today's API counts.
func (s *Service) noteAPI(fn func(d *DayStats)) {
	st := &s.stats
	st.mu.Lock()
	day := statsDay(time.Now())
	fn(s.statsFor(day))
	st.dirty[day] = true
	st.mu.Unlock()
	s.flushStats(false)
}

// NoteAPIRequest counts a request a token made (and whether it posted).
func (s *Service) NoteAPIRequest(token string, posted bool) {
	s.noteAPI(func(d *DayStats) {
		d.APIRequests++
		d.APITokens = bump(d.APITokens, token, 1)
		if posted {
			d.APIPosts = bump(d.APIPosts, token, 1)
		}
	})
}

// NoteAPIPost counts a message a token posted.
func (s *Service) NoteAPIPost(token string) {
	s.noteAPI(func(d *DayStats) { d.APIPosts = bump(d.APIPosts, token, 1) })
}

// NoteAPIRefused counts a request turned away: "limited" or "bad_auth".
func (s *Service) NoteAPIRefused(why string) {
	s.noteAPI(func(d *DayStats) {
		if why == "limited" {
			d.APILimited++
		} else {
			d.APIBadAuth++
		}
	})
}

// NoteWebhook counts a call to an agent's webhook.
func (s *Service) NoteWebhook(agent string, ok bool) {
	s.noteAPI(func(d *DayStats) {
		if ok {
			d.WebhookOK++
		} else {
			d.WebhookFails = bump(d.WebhookFails, agent, 1)
		}
	})
}

// ---------------------------------------------------------------- leaving bots out

// DashboardHidden: the bots an admin left out of the dashboard (their
// replies, rooms' counts of them and their model tokens aren't shown).
func (s *Service) DashboardHidden() map[string]bool {
	out := map[string]bool{}
	for name := range s.recEntries(recDashHide, "") {
		out[name] = true
	}
	return out
}

// SetDashboardHidden leaves a bot out of the dashboard, or puts it back.
func (s *Service) SetDashboardHidden(ctx context.Context, bot string, hidden bool) error {
	if _, err := s.botByName(ctx, bot); err != nil {
		return inputErr("there's no bot called %q", bot)
	}
	if hidden {
		return s.recPut(ctx, recDashHide, bot, "1")
	}
	return s.recDel(ctx, recDashHide, bot)
}
