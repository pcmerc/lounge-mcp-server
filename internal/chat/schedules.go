package chat

// Scheduled bot posts: "every weekday at 8:00, summarise yesterday", "every
// Monday, check the stock". A schedule belongs to a conversation and a bot,
// and runs as the person who set it up: with an admin's rights only if an
// admin made it, and only while that person can still use the bot and the
// conversation.
//
// When one is due the bot takes a turn with the schedule's task as its
// instruction; its post is marked as scheduled. A server that was off when
// a post was due makes it when it comes back if it's less than two hours
// late, and otherwise waits for the next time.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // time zones even on systems without them

	"mcpserver/internal/ids"
)

const (
	maxSchedulesUser = 20
	maxSchedulesConv = 20
	scheduleLate     = 2 * time.Hour
	maxTaskLen       = 2000
)

// Schedule is a bot post that repeats (or happens once).
type Schedule struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id"`
	Bot            string    `json:"bot"`
	Task           string    `json:"task"`            // what the bot should do
	Repeat         string    `json:"repeat"`          // daily, weekdays, weekly, hourly, once
	Time           string    `json:"time,omitempty"`  // "08:30" (daily, weekdays, weekly)
	Days           []int     `json:"days,omitempty"`  // weekly: 0 = Sunday … 6
	Hours          int       `json:"hours,omitempty"` // hourly: every N hours (1–24)
	Date           string    `json:"date,omitempty"`  // once: "2026-11-20"
	TZ             string    `json:"tz"`
	Enabled        bool      `json:"enabled"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	NextRun        time.Time `json:"next_run,omitempty"`
	LastRun        time.Time `json:"last_run,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
	Runs           int       `json:"runs,omitempty"`
}

// ScheduleGuard says whether a person may (still) have a bot post in a
// conversation, and whether they're an admin; the web layer supplies it
// (bot sharing, admin-only bots, admins named on the command line).
type ScheduleGuard func(ctx context.Context, u *User, b *Bot, c *Conversation) (admin bool, err error)

func (sc *Schedule) clock() (int, int, error) {
	var h, m int
	if _, err := fmt.Sscanf(sc.Time, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, inputErr("pick a time of day")
	}
	return h, m, nil
}

func (sc *Schedule) normalize() error {
	sc.Task = strings.TrimSpace(sc.Task)
	if sc.Task == "" {
		return inputErr("say what the bot should do")
	}
	if len(sc.Task) > maxTaskLen {
		return inputErr("the task can be up to %d characters", maxTaskLen)
	}
	if _, err := time.LoadLocation(sc.TZ); err != nil || sc.TZ == "" {
		return inputErr("unknown time zone %q", sc.TZ)
	}
	switch sc.Repeat {
	case "daily", "weekdays":
		sc.Days, sc.Hours, sc.Date = nil, 0, ""
		if _, _, err := sc.clock(); err != nil {
			return err
		}
	case "weekly":
		sc.Hours, sc.Date = 0, ""
		if _, _, err := sc.clock(); err != nil {
			return err
		}
		seen := map[int]bool{}
		var days []int
		for _, d := range sc.Days {
			if d >= 0 && d <= 6 && !seen[d] {
				seen[d] = true
				days = append(days, d)
			}
		}
		sort.Ints(days)
		if len(days) == 0 {
			return inputErr("pick at least one day")
		}
		sc.Days = days
	case "hourly":
		sc.Days, sc.Date, sc.Time = nil, "", ""
		if sc.Hours < 1 || sc.Hours > 24 {
			return inputErr("every 1 to 24 hours")
		}
	case "once":
		sc.Days, sc.Hours = nil, 0
		if _, _, err := sc.clock(); err != nil {
			return err
		}
		if _, err := time.Parse("2006-01-02", sc.Date); err != nil {
			return inputErr("pick a date")
		}
	default:
		return inputErr("choose how often")
	}
	return nil
}

// next is the first run after t (zero: never again).
func (sc *Schedule) next(after time.Time) time.Time {
	loc, err := time.LoadLocation(sc.TZ)
	if err != nil {
		return time.Time{}
	}
	local := after.In(loc)
	if sc.Repeat == "hourly" {
		// On the hour, every N hours counted from midnight.
		t := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, loc).Add(time.Hour)
		for i := 0; i < 48; i++ {
			if t.Hour()%sc.Hours == 0 && t.After(after) {
				return t.UTC()
			}
			t = t.Add(time.Hour)
		}
		return time.Time{}
	}
	h, m, err := sc.clock()
	if err != nil {
		return time.Time{}
	}
	if sc.Repeat == "once" {
		d, _ := time.ParseInLocation("2006-01-02", sc.Date, loc)
		t := time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, loc)
		if t.After(after) {
			return t.UTC()
		}
		return time.Time{}
	}
	for i := 0; i <= 8; i++ {
		day := local.AddDate(0, 0, i)
		t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc)
		if !t.After(after) {
			continue
		}
		wd := int(t.Weekday())
		switch sc.Repeat {
		case "weekdays":
			if wd == 0 || wd == 6 {
				continue
			}
		case "weekly":
			ok := false
			for _, d := range sc.Days {
				ok = ok || d == wd
			}
			if !ok {
				continue
			}
		}
		return t.UTC()
	}
	return time.Time{}
}

// Describe says when it runs, in words.
func (sc *Schedule) Describe() string {
	at := sc.Time
	switch sc.Repeat {
	case "daily":
		return "Every day at " + at
	case "weekdays":
		return "Weekdays at " + at
	case "weekly":
		names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
		var ds []string
		for _, d := range sc.Days {
			ds = append(ds, names[d])
		}
		return "Every " + strings.Join(ds, ", ") + " at " + at
	case "hourly":
		if sc.Hours == 1 {
			return "Every hour"
		}
		return fmt.Sprintf("Every %d hours", sc.Hours)
	case "once":
		return "Once, on " + sc.Date + " at " + at
	}
	return ""
}

// ---------------------------------------------------------------- storage

// Schedules lists schedules: a conversation's ("" = all).
func (s *Service) Schedules(convID string) []Schedule {
	var out []Schedule
	for _, v := range s.recList(recSchedule, "") {
		var sc Schedule
		if jsonUnmarshal(v, &sc) == nil && sc.ID != "" && (convID == "" || sc.ConversationID == convID) {
			out = append(out, sc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// ScheduleByID finds one.
func (s *Service) ScheduleByID(id string) (Schedule, bool) {
	v, ok := s.recGet(recSchedule, id)
	var sc Schedule
	if !ok || jsonUnmarshal(v, &sc) != nil || sc.ID == "" {
		return Schedule{}, false
	}
	return sc, true
}

func (s *Service) putSchedule(ctx context.Context, sc Schedule) error {
	return s.recPut(ctx, recSchedule, sc.ID, jsonString(sc))
}

// SetScheduleGuard sets the check made when a schedule is saved and before
// each run.
func (s *Service) SetScheduleGuard(g ScheduleGuard) { s.schedState().guard = g }

func (s *Service) checkSchedule(ctx context.Context, sc *Schedule) (*User, error) {
	u, err := s.store.GetUser(ctx, sc.CreatedBy)
	if err != nil {
		return nil, errors.New("the person who set it up no longer has an account")
	}
	conv, err := s.store.GetConversation(ctx, sc.ConversationID)
	if err != nil {
		return nil, errors.New("the conversation is gone")
	}
	if !conv.IsMember(KindUser, u.ID) {
		return nil, fmt.Errorf("%s isn't in this conversation any more", u.Label())
	}
	if !conv.IsMember(KindBot, sc.Bot) {
		return nil, errors.New("the bot isn't in this conversation any more")
	}
	b, err := s.store.GetBot(ctx, sc.Bot)
	if err != nil {
		return nil, errors.New("the bot is gone")
	}
	if g := s.schedState().guard; g != nil {
		admin, err := g(ctx, &u, &b, &conv)
		if err != nil {
			return nil, err
		}
		u.IsAdmin = admin
	}
	return &u, nil
}

// SaveSchedule adds or changes a schedule. A new one runs as by, the
// person saving it; a changed one keeps running as whoever set it up.
func (s *Service) SaveSchedule(ctx context.Context, sc Schedule, by string) (Schedule, error) {
	if err := sc.normalize(); err != nil {
		return Schedule{}, err
	}
	if sc.ID == "" {
		mine, here := 0, 0
		for _, x := range s.Schedules("") {
			if x.CreatedBy == by {
				mine++
			}
			if x.ConversationID == sc.ConversationID {
				here++
			}
		}
		if mine >= maxSchedulesUser {
			return Schedule{}, inputErr("you have %d scheduled posts, the most one person can have", maxSchedulesUser)
		}
		if here >= maxSchedulesConv {
			return Schedule{}, inputErr("this conversation has as many scheduled posts as it can")
		}
		sc.ID, sc.CreatedAt = ids.New(), time.Now().UTC()
	} else {
		old, ok := s.ScheduleByID(sc.ID)
		if !ok || old.ConversationID != sc.ConversationID {
			return Schedule{}, ErrNotFound
		}
		// It keeps running as the person who set it up, even when an admin
		// changes it: editing never hands it someone else's rights.
		sc.CreatedAt, sc.LastRun, sc.Runs, by = old.CreatedAt, old.LastRun, old.Runs, old.CreatedBy
	}
	sc.CreatedBy, sc.LastError = by, ""
	if _, err := s.checkSchedule(ctx, &sc); err != nil {
		return Schedule{}, inputErr("%v", err)
	}
	sc.NextRun = sc.next(time.Now())
	if sc.NextRun.IsZero() && sc.Repeat == "once" {
		return Schedule{}, inputErr("that time has already passed")
	}
	if err := s.putSchedule(ctx, sc); err != nil {
		return Schedule{}, err
	}
	return sc, nil
}

// DeleteSchedule removes one.
func (s *Service) DeleteSchedule(ctx context.Context, id string) error {
	if _, ok := s.ScheduleByID(id); !ok {
		return ErrNotFound
	}
	return s.recDel(ctx, recSchedule, id)
}

// ---------------------------------------------------------------- running

type schedState struct {
	guard   ScheduleGuard
	mu      sync.Mutex
	running map[string]bool
	started sync.Once
}

func (s *Service) schedState() *schedState {
	s.schedOnce.Do(func() { s.sched = &schedState{running: map[string]bool{}} })
	return s.sched
}

// StartSchedules checks for due posts every 30 seconds until ctx ends.
func (s *Service) StartSchedules(ctx context.Context) {
	st := s.schedState()
	st.started.Do(func() {
		go func() {
			t := time.NewTicker(30 * time.Second)
			defer t.Stop()
			for {
				s.RunDueSchedules(ctx, time.Now())
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
	})
}

// RunDueSchedules starts every post that's due at now.
func (s *Service) RunDueSchedules(ctx context.Context, now time.Time) {
	st := s.schedState()
	for _, sc := range s.Schedules("") {
		if !sc.Enabled || sc.NextRun.IsZero() || sc.NextRun.After(now) {
			continue
		}
		st.mu.Lock()
		busy := st.running[sc.ID]
		st.running[sc.ID] = true
		st.mu.Unlock()
		if busy {
			continue
		}
		go func(sc Schedule) {
			defer func() {
				st.mu.Lock()
				delete(st.running, sc.ID)
				st.mu.Unlock()
			}()
			s.runSchedule(ctx, sc, now)
		}(sc)
	}
}

// RunScheduleNow makes the post at once (the "Run now" button).
func (s *Service) RunScheduleNow(ctx context.Context, id string) error {
	sc, ok := s.ScheduleByID(id)
	if !ok {
		return ErrNotFound
	}
	st := s.schedState()
	st.mu.Lock()
	busy := st.running[id]
	st.running[id] = true
	st.mu.Unlock()
	if busy {
		return inputErr("it's running already")
	}
	go func() {
		defer func() {
			st.mu.Lock()
			delete(st.running, id)
			st.mu.Unlock()
		}()
		s.runSchedule(context.WithoutCancel(ctx), sc, time.Time{})
	}()
	return nil
}

type scheduledKey struct{}

type scheduledTurn struct {
	sc     Schedule
	byName string
}

func scheduledFrom(ctx context.Context) (scheduledTurn, bool) {
	t, ok := ctx.Value(scheduledKey{}).(scheduledTurn)
	return t, ok
}

// runSchedule makes one post. due is the time the check ran (zero: run by
// hand, which doesn't move the schedule on).
func (s *Service) runSchedule(ctx context.Context, sc Schedule, due time.Time) {
	finish := func(errText string, disable bool) {
		cur, ok := s.ScheduleByID(sc.ID)
		if !ok {
			return // deleted meanwhile
		}
		cur.LastRun, cur.LastError = time.Now().UTC(), errText
		if errText == "" {
			cur.Runs++
		}
		if !due.IsZero() {
			cur.NextRun = cur.next(laterOf(time.Now(), due))
			if cur.NextRun.IsZero() {
				cur.Enabled = false // a one-off that's done
			}
		}
		if disable {
			cur.Enabled = false
		}
		wctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.putSchedule(wctx, cur); err != nil {
			s.log.Printf("chat: schedule %s: saving: %v", sc.ID, err)
		}
	}
	if !due.IsZero() && due.Sub(sc.NextRun) > scheduleLate {
		s.log.Printf("chat: schedule %s was due at %s; too late now, waiting for the next time", sc.ID, sc.NextRun.Format(time.RFC3339))
		finish("skipped: the server was off when it was due", false)
		return
	}
	u, err := s.checkSchedule(ctx, &sc)
	if err != nil {
		s.log.Printf("chat: schedule %s: %v", sc.ID, err)
		finish(capitalizeFirst(err.Error()), true)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if !u.IsAdmin {
		rctx = WithUntrusted(rctx) // a non-admin's schedule gets no admin-only tools
	}
	rctx = context.WithValue(rctx, scheduledKey{}, scheduledTurn{sc: sc, byName: u.Label()})
	if _, err := s.BotTurn(rctx, sc.ConversationID, sc.Bot); err != nil {
		s.log.Printf("chat: schedule %s: %v", sc.ID, err)
		evCtx, evCancel := context.WithTimeout(context.Background(), 10*time.Second)
		s.event(evCtx, sc.ConversationID, "A scheduled post from "+sc.Bot+" didn't work: "+truncate(err.Error(), 300),
			map[string]any{"event": "error", "bot": sc.Bot})
		evCancel()
		finish(truncate(err.Error(), 300), false)
		return
	}
	finish("", false)
}

func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// scheduledTask is the instruction a bot gets on a scheduled turn.
func (t scheduledTurn) task() string {
	return fmt.Sprintf("(Scheduled post, set up by %s, %s. Your task: %s)\n\nWrite your post for the conversation now. Don't say that it was scheduled.",
		t.byName, lowerFirst(t.sc.Describe()), t.sc.Task)
}

func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
