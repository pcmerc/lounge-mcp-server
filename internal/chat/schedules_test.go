package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestScheduleNext(t *testing.T) {
	la, _ := time.LoadLocation("America/Los_Angeles")
	at := func(s string) time.Time { tm, _ := time.ParseInLocation("2006-01-02 15:04", s, la); return tm }
	for _, tc := range []struct {
		sc   Schedule
		from string
		want string
	}{
		{Schedule{Repeat: "daily", Time: "08:30", TZ: "America/Los_Angeles"}, "2026-11-11 07:00", "2026-11-11 08:30"},
		{Schedule{Repeat: "daily", Time: "08:30", TZ: "America/Los_Angeles"}, "2026-11-11 08:30", "2026-11-12 08:30"},
		{Schedule{Repeat: "weekdays", Time: "09:00", TZ: "America/Los_Angeles"}, "2026-11-13 10:00", "2026-11-16 09:00"}, // Fri → Mon
		{Schedule{Repeat: "weekly", Time: "17:00", Days: []int{1, 3}, TZ: "America/Los_Angeles"}, "2026-11-11 18:00", "2026-11-16 17:00"},
		{Schedule{Repeat: "hourly", Hours: 6, TZ: "America/Los_Angeles"}, "2026-11-11 07:10", "2026-11-11 12:00"},
		{Schedule{Repeat: "once", Time: "10:00", Date: "2026-11-20", TZ: "America/Los_Angeles"}, "2026-11-11 07:00", "2026-11-20 10:00"},
		{Schedule{Repeat: "once", Time: "10:00", Date: "2026-11-01", TZ: "America/Los_Angeles"}, "2026-11-11 07:00", ""},
		// Across the change from daylight saving time (Nov 1, 2026).
		{Schedule{Repeat: "daily", Time: "08:00", TZ: "America/Los_Angeles"}, "2026-10-31 09:00", "2026-11-01 08:00"},
	} {
		got := tc.sc.next(at(tc.from))
		want := ""
		if !got.IsZero() {
			want = got.In(la).Format("2006-01-02 15:04")
		}
		if want != tc.want {
			t.Errorf("%s %s from %s: %s, want %s", tc.sc.Repeat, tc.sc.Time, tc.from, want, tc.want)
		}
	}
}

func TestScheduledPosts(t *testing.T) {
	model := counting(false)
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "ops", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.Store().CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"}); err != nil {
		t.Fatalf("svc.Store().CreateUser: %v", err)
	}
	if _, err := svc.Store().CreateUser(ctx, User{ID: "boss", DisplayName: "Boss", IsAdmin: true}); err != nil {
		t.Fatalf("svc.Store().CreateUser: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "team", Users: []Participant{{ID: "ann"}, {ID: "boss"}}, Bots: []string{"kai", "ops"}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()
	svc.SetScheduleGuard(func(_ context.Context, u *User, b *Bot, _ *Conversation) (bool, error) {
		if b.Name == "ops" && !u.IsAdmin {
			return false, errors.New("ops is for admins")
		}
		return u.IsAdmin, nil
	})

	base := Schedule{ConversationID: conv.ID, Bot: "kai", Task: "Summarise yesterday", Repeat: "daily", Time: "08:00", TZ: "America/Los_Angeles", Enabled: true}
	if _, err := svc.SaveSchedule(ctx, Schedule{ConversationID: conv.ID, Bot: "kai", Repeat: "daily", Time: "08:00", TZ: "UTC"}, "ann"); err == nil {
		t.Fatal("no task accepted")
	}
	if _, err := svc.SaveSchedule(ctx, Schedule{ConversationID: conv.ID, Bot: "kai", Task: "x", Repeat: "daily", Time: "25:00", TZ: "UTC"}, "ann"); err == nil {
		t.Fatal("bad time accepted")
	}
	bad := base
	bad.Bot = "ops"
	if _, err := svc.SaveSchedule(ctx, bad, "ann"); err == nil || !strings.Contains(err.Error(), "ops is for admins") {
		t.Fatalf("guard: %v", err)
	}
	sc, err := svc.SaveSchedule(ctx, base, "ann")
	if err != nil || sc.NextRun.IsZero() || sc.CreatedBy != "ann" {
		t.Fatalf("%+v %v", sc, err)
	}
	// An admin changing it doesn't make it run as the admin.
	sc.Task = "Summarise yesterday's messages"
	if sc, err = svc.SaveSchedule(ctx, sc, "boss"); err != nil || sc.CreatedBy != "ann" {
		t.Fatalf("%+v %v", sc, err)
	}

	// Due: the bot posts, marked as scheduled, with the task as its instruction.
	svc.RunDueSchedules(ctx, sc.NextRun.Add(time.Minute))
	e := waitReply(t, events, "message")
	if e.Message.AuthorID != "kai" || e.Message.Data["scheduled"] == nil {
		t.Fatalf("%+v", e.Message)
	}
	if got := lastUser(model.last()); !strings.Contains(got, "Your task: Summarise yesterday's messages") || !strings.Contains(got, "set up by Ann") {
		t.Fatalf("the bot read %q", got)
	}
	var after Schedule
	for i := 0; i < 100; i++ {
		after, _ = svc.ScheduleByID(sc.ID)
		if after.Runs == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if after.Runs != 1 || !after.NextRun.After(sc.NextRun) || after.LastError != "" {
		t.Fatalf("after: %+v", after)
	}

	// Long overdue (the server was off): skipped, not posted.
	late := after
	svc.RunDueSchedules(ctx, after.NextRun.Add(3*time.Hour))
	for i := 0; i < 500; i++ { // up to 5 s: slower when every package's tests run at once
		late, _ = svc.ScheduleByID(sc.ID)
		if late.LastError != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(late.LastError, "skipped") || late.Runs != 1 {
		t.Fatalf("late: %+v", late)
	}

	// Ann leaves: it stops, and is switched off.
	if err := svc.Store().RemoveParticipant(ctx, conv.ID, KindUser, "ann"); err != nil {
		t.Fatalf("svc.Store().RemoveParticipant: %v", err)
	}
	svc.RunDueSchedules(ctx, late.NextRun.Add(time.Minute))
	for i := 0; i < 100; i++ {
		late, _ = svc.ScheduleByID(sc.ID)
		if !late.Enabled {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if late.Enabled || !strings.Contains(late.LastError, "isn't in this conversation") {
		t.Fatalf("after leaving: %+v", late)
	}
	if err := svc.DeleteSchedule(ctx, sc.ID); err != nil || len(svc.Schedules(conv.ID)) != 0 {
		t.Fatal(err)
	}
}
