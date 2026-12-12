package web

import (
	"strings"
	"testing"
	"time"

	"mcpserver/internal/mail"
)

// A test copy sends no push notifications and no emails, even with
// everything set up.
func TestTestCopySendsNothing(t *testing.T) {
	r := newRig(t)
	svc := newPushService(t)
	r.gw.pushClient = svc.Client()
	r.gw.testCopy = true
	r.signup(t, "ann")
	bo := r.signup(t, "bo")
	bo.must("pushSubscribe", map[string]any{"subscription": svc.sub(), "agent": "test"})
	if _, e := bo.rpc("pushTest", nil); e == nil || !strings.Contains(e.Message, "test copy") {
		t.Fatalf("push test: %v", e)
	}
	n, failed := r.gw.pushTo(t.Context(), "bo", pushPayload{Title: "x", Body: "y"})
	time.Sleep(100 * time.Millisecond)
	if n != 0 || len(failed) != 1 || len(svc.messages(t)) != 0 {
		t.Fatalf("pushed: %d %v %d", n, failed, len(svc.messages(t)))
	}
	err := r.gw.sendMail(t.Context(), mail.Config{Host: "127.0.0.1", Port: 1, From: "a@b.c"}, "bo@example.com", "Bo", "hi", "text")
	if err != errTestCopy {
		t.Fatalf("mail: %v", err)
	}
	if b := r.signupClient(t, "bo").must("bootstrap", nil); b["test_copy"] != true {
		t.Fatal("bootstrap doesn't say it's a test copy")
	}
}
