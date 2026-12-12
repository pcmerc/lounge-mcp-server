package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/mail/mailfake"
)

func TestAwayNotifications(t *testing.T) {
	oldAway, oldFirst, oldGap := awayAfter, firstDelay, minGap
	awayAfter, firstDelay, minGap = 300*time.Millisecond, 150*time.Millisecond, 1200*time.Millisecond
	t.Cleanup(func() { awayAfter, firstDelay, minGap = oldAway, oldFirst, oldGap })

	r := newRig(t)
	smtp := mailfake.New(t)
	ann := r.signup(t, "ann")
	ann.must("adminSaveMailSettings", map[string]any{"host": smtp.Host, "port": smtp.Port, "security": "none",
		"from": "lounge@example.com", "from_name": "Lounge", "base_url": "https://lounge.example.com/"})
	bo := r.signup(t, "bo")
	cy := r.signup(t, "cy")
	if _, e := bo.rpc("setMyNotifications", map[string]any{"email": true, "direct": true, "mentions": true}); e == nil {
		t.Fatal("turned on without a confirmed email")
	}
	if err := r.svc.Store().SetUserEmail(context.Background(), "bo", "bo@example.com", true); err != nil {
		t.Fatalf("r.svc.Store().SetUserEmail: %v", err)
	}
	bo.must("setMyNotifications", map[string]any{"email": true, "direct": true, "mentions": true, "bots": false, "preview": false})
	// Private to bo.
	for _, u := range cy.must("listUsers", nil)["users"].([]any) {
		if m := u.(map[string]any); m["id"] == "bo" && m["notify"] != nil {
			t.Fatalf("cy sees bo's notification settings: %v", m)
		}
	}
	// The profile form doesn't switch them off.
	bo.must("updateMe", map[string]any{"display_name": "Bo"})
	if me := bo.must("bootstrap", nil)["me"].(map[string]any); me["notify"] == nil {
		t.Fatal("profile save cleared notifications")
	}

	dm := cy.must("openDirect", map[string]any{"kind": "user", "id": "bo"})["id"].(string)
	room := ann.must("createRoom", map[string]any{"title": "Lobby", "visibility": "public", "users": []string{"bo", "cy"}})["id"].(string)
	count := func() int { return len(smtp.Messages()) }
	base := count()

	// bo is here: nothing.
	cy.must("send", map[string]any{"conversation_id": dm, "content": "you there?"})
	time.Sleep(500 * time.Millisecond)
	if count() != base {
		t.Fatal("emailed someone who's online")
	}

	// bo is away: two messages, one email, no text (preview off).
	time.Sleep(awayAfter)
	cy.must("send", map[string]any{"conversation_id": dm, "content": "the secret plan"})
	cy.must("send", map[string]any{"conversation_id": dm, "content": "call me"})
	m, _ := waitMail(t, smtp, base+1)
	if m.To != "bo@example.com" || !strings.Contains(m.Subject, "Cy sent you 2 messages") || strings.Contains(m.Body, "secret plan") ||
		!strings.Contains(m.Body, "https://lounge.example.com/#"+dm) {
		t.Fatalf("email: %+v", m)
	}

	// A mention soon after waits for the gap, then comes with its text.
	bo.must("setMyNotifications", map[string]any{"email": true, "direct": true, "mentions": true, "preview": true})
	time.Sleep(awayAfter)
	start := time.Now()
	cy.must("send", map[string]any{"conversation_id": room, "content": "@bo look at this", "reply": false})
	cy.must("send", map[string]any{"conversation_id": room, "content": "no mention here", "reply": false})
	m, _ = waitMail(t, smtp, base+2)
	if !strings.Contains(m.Subject, "Cy mentioned you in Lobby") || !strings.Contains(m.Body, "“@bo look at this”") {
		t.Fatalf("mention email: %+v", m)
	}
	if time.Since(start) < 400*time.Millisecond {
		t.Fatal("didn't wait for the gap between emails")
	}

	// Back before it's sent: nothing.
	time.Sleep(minGap + awayAfter)
	cy.must("send", map[string]any{"conversation_id": dm, "content": "hello again"})
	bo.must("bootstrap", nil)
	time.Sleep(600 * time.Millisecond)
	if count() != base+2 {
		t.Fatal("emailed after they came back")
	}

	// Switched off: nothing.
	bo.must("setMyNotifications", map[string]any{"email": false})
	time.Sleep(awayAfter)
	cy.must("send", map[string]any{"conversation_id": dm, "content": "still nothing?"})
	time.Sleep(700 * time.Millisecond)
	if count() != base+2 {
		t.Fatal("emailed with notifications off")
	}
}
