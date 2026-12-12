package chat

// Activity: what needs a person, across their conversations. They're
// @mentioned, someone replies in a thread they started, or someone reacts to
// their message. Each person keeps their latest 200 (records act:
// user/id), with when they last looked, so the page can show how many are
// new. Nothing here is shown to anyone else.

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/ids"
)

const (
	ActMention  = "mention"
	ActThread   = "thread"
	ActReaction = "reaction"

	maxActivity = 200
)

// Activity is one thing that happened to someone.
type Activity struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"`
	ConversationID string    `json:"conversation_id"`
	MessageID      string    `json:"message_id"`
	Thread         string    `json:"thread,omitempty"` // the thread's root, for replies in threads
	ByKind         string    `json:"by_kind"`
	ByID           string    `json:"by_id"`
	ByName         string    `json:"by_name"`
	Excerpt        string    `json:"excerpt,omitempty"`
	Emoji          string    `json:"emoji,omitempty"`
	At             time.Time `json:"at"`
}

func (s *Service) addActivity(ctx context.Context, user, key string, a Activity) {
	if a.ID == "" {
		a.ID = ids.New()
	}
	if key == "" {
		key = a.ID
	}
	a.At = activityTime()
	_ = s.recPut(context.WithoutCancel(ctx), recAct, user+"/"+key, jsonString(a))
	if fn := s.onActivity; fn != nil {
		go fn(user, a)
	}
	if all := s.recEntries(recAct, user+"/"); len(all) > maxActivity+20 {
		list := activityList(all)
		for _, old := range list[maxActivity:] {
			for k, v := range all {
				if strings.Contains(v, `"id":"`+old.ID+`"`) {
					_ = s.recDel(context.WithoutCancel(ctx), recAct, k)
				}
			}
		}
	}
}

var actClock struct {
	sync.Mutex
	last time.Time
}

// activityTime is now, but always after the last one given out: on a
// coarse clock (Windows can be) two activities would otherwise share a
// time, and newest-first and "unread since" couldn't tell them apart.
// Seen marks use it too, so a seen mark is after everything it saw.
func activityTime() time.Time {
	actClock.Lock()
	defer actClock.Unlock()
	t := time.Now().UTC()
	if !t.After(actClock.last) {
		t = actClock.last.Add(time.Nanosecond)
	}
	actClock.last = t
	return t
}

func activityList(m map[string]string) []Activity {
	out := make([]Activity, 0, len(m))
	for _, v := range m {
		var a Activity
		if jsonUnmarshal(v, &a) == nil {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// Activities is a person's activity, newest first, and how many are new.
func (s *Service) Activities(user string) ([]Activity, int) {
	list := activityList(s.recEntries(recAct, user+"/"))
	seen := time.Time{}
	if v, ok := s.recGet(recActSeen, user); ok {
		seen, _ = time.Parse(time.RFC3339Nano, v)
	}
	unread := 0
	for _, a := range list {
		if a.At.After(seen) {
			unread++
		}
	}
	if len(list) > maxActivity {
		list = list[:maxActivity]
	}
	return list, unread
}

// UnreadActivity counts what's new since they last looked.
func (s *Service) UnreadActivity(user string) int {
	_, n := s.Activities(user)
	return n
}

// MarkActivitySeen: they've looked.
func (s *Service) MarkActivitySeen(ctx context.Context, user string) error {
	return s.recPut(ctx, recActSeen, user, activityTime().Format(time.RFC3339Nano))
}

// activityOnMessage notes mentions and thread replies for a new message.
func (s *Service) activityOnMessage(ctx context.Context, m Message) {
	if m.Kind != MsgMessage {
		return
	}
	thread := ThreadOf(m)
	if thread == "" && !strings.Contains(m.Content, "@") {
		return
	}
	conv, err := s.store.GetConversation(ctx, m.ConversationID)
	if err != nil {
		return
	}
	text := SafeContent(m)
	base := Activity{ConversationID: m.ConversationID, MessageID: m.ID, Thread: thread, ByKind: m.AuthorKind, ByID: m.AuthorID,
		ByName: labelOf(m), Excerpt: truncate(text, 200)}
	told := map[string]bool{}
	if !IsEncrypted(m) && strings.Contains(m.Content, "@") {
		for _, p := range conv.Participants {
			if p.Kind != KindUser || (m.AuthorKind == KindUser && p.ID == m.AuthorID) {
				continue
			}
			hit := mentioned(m.Content, p.ID) || mentioned(m.Content, "everyone") || mentioned(m.Content, "here")
			if !hit {
				if u, err := s.store.GetUser(ctx, p.ID); err == nil && u.DisplayName != "" {
					hit = mentioned(m.Content, u.DisplayName)
				}
			}
			if hit {
				a := base
				a.Kind = ActMention
				s.addActivity(ctx, p.ID, "", a)
				told[p.ID] = true
			}
		}
	}
	if thread != "" {
		root, err := s.store.GetMessage(ctx, m.ConversationID, thread)
		if err == nil && root.AuthorKind == KindUser && !(m.AuthorKind == KindUser && m.AuthorID == root.AuthorID) &&
			!told[root.AuthorID] && conv.IsMember(KindUser, root.AuthorID) {
			a := base
			a.Kind = ActThread
			s.addActivity(ctx, root.AuthorID, "", a)
		}
	}
}

// activityOnReaction notes (or, when taken back, forgets) a reaction to
// someone's message.
func (s *Service) activityOnReaction(ctx context.Context, m Message, by, emoji string, on bool) {
	if m.AuthorKind != KindUser || m.AuthorID == by {
		return
	}
	key := "r:" + m.ID + ":" + by + ":" + emoji
	if !on {
		_ = s.recDel(context.WithoutCancel(ctx), recAct, m.AuthorID+"/"+key)
		return
	}
	name := by
	if u, err := s.store.GetUser(ctx, by); err == nil && u.DisplayName != "" {
		name = u.DisplayName
	}
	s.addActivity(ctx, m.AuthorID, key, Activity{Kind: ActReaction, ConversationID: m.ConversationID, MessageID: m.ID, Thread: ThreadOf(m),
		ByKind: KindUser, ByID: by, ByName: name, Excerpt: truncate(SafeContent(m), 200), Emoji: emoji})
}

// forgetConversationActivity drops a deleted conversation's activity.
func (s *Service) forgetConversationActivity(ctx context.Context, convID string) {
	for k, v := range s.recEntries(recAct, "") {
		if strings.Contains(v, `"conversation_id":"`+convID+`"`) {
			_ = s.recDel(ctx, recAct, k)
		}
	}
}
