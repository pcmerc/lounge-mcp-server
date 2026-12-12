package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/activity"
	"mcpserver/internal/chat"
)

func login(t *testing.T, r *rig, user, ua string) *client {
	t.Helper()
	c := r.fresh(t)
	req := map[string]string{"username": user, "password": "correct horse"}
	c.c.Transport = uaTransport(ua)
	if st, _ := postJSON(c, "/ui/auth/login", req); st != 200 {
		t.Fatalf("login %s: %d", user, st)
	}
	return c
}

func TestDevices(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	phone := login(t, r, "ann", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605 Version/17.0 Mobile/15E148 Safari/604.1")
	laptop := login(t, r, "ann", "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:128.0) Gecko/20100101 Firefox/128.0")

	ds := laptop.must("myDevices", nil)["devices"].([]any)
	if len(ds) != 3 { // the sign-up, the phone, the laptop
		t.Fatalf("devices: %v", ds)
	}
	var phoneID string
	this := 0
	for _, d := range ds {
		m := d.(map[string]any)
		if m["this"] == true {
			this++
			if m["agent"] != "Firefox on Windows" || m["how"] != "password" {
				t.Errorf("this device: %v", m)
			}
		}
		if m["agent"] == "Safari on iPhone" {
			phoneID = m["id"].(string)
		}
	}
	if this != 1 || phoneID == "" {
		t.Fatalf("this %d, phone %q: %v", this, phoneID, ds)
	}
	// Signing the phone out from the laptop ends the phone's session only.
	laptop.must("signOutDevice", map[string]any{"id": phoneID})
	if signedIn(phone) {
		t.Fatal("the phone is still signed in")
	}
	if !signedIn(laptop) {
		t.Fatal("the laptop was signed out too")
	}
	// You can't sign this device out that way.
	for _, d := range laptop.must("myDevices", nil)["devices"].([]any) {
		if m := d.(map[string]any); m["this"] == true {
			if _, e := laptop.rpc("signOutDevice", map[string]any{"id": m["id"]}); e == nil {
				t.Error("signed out this device through the list")
			}
		}
	}
	// Signing out removes the record.
	laptop.post("/ui/auth/logout", nil)
	if n := len(r.signupClient(t, "ann").must("myDevices", nil)["devices"].([]any)); n != 2 {
		t.Errorf("after sign-out: %d devices (want the sign-up's and this new one)", n)
	}
}

// signupClient signs in again as someone who already has an account.
func (r *rig) signupClient(t *testing.T, user string) *client { return login(t, r, user, "Go test") }

// A cookie without the account's epoch or a device record (an older one, or
// one made with only the signing key) doesn't sign anyone in; one with both
// does.
func TestCookiesNeedServerState(t *testing.T) {
	r := newRig(t)
	r.signup(t, "ann")
	ctx := context.Background()
	hash := mustUser(t, r, "ann").PasswordHash
	epoch, err := r.gw.chat.EnsureSessionEpoch(ctx, "ann")
	if err != nil || epoch == "" {
		t.Fatal(err)
	}
	sid, err := r.gw.chat.AddDevice(ctx, "ann", chat.Device{Pass: passMark(hash)})
	if err != nil {
		t.Fatal(err)
	}
	try := func(epoch, sid string) bool {
		c := anonClient(t, r)
		w := httptest.NewRecorder()
		r.gw.sess.issue(w, httptest.NewRequest("GET", "/", nil), "ann", hash, epoch, time.Now(), sid)
		u, _ := url.Parse(r.ts.URL)
		c.c.Jar.SetCookies(u, w.Result().Cookies())
		return signedIn(c)
	}
	for _, c := range [][2]string{{"", ""}, {"", sid}, {epoch, ""}, {"guess", sid}, {epoch, "guess"}} {
		if try(c[0], c[1]) {
			t.Errorf("signed in with epoch %q and device %q", c[0], c[1])
		}
	}
	if !try(epoch, sid) {
		t.Fatal("a real sign-in didn't work")
	}
}

func TestActivityLog(t *testing.T) {
	r := newRig(t)
	log, err := activity.Open(filepath.Join(t.TempDir(), "activity.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	r.gw.activity = log
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")
	if st, _ := postJSON(r.fresh(t), "/ui/auth/login", map[string]string{"username": "bo", "password": "wrong"}); st != 401 {
		t.Fatal("wrong password let in")
	}
	login(t, r, "bo", "x")
	ann.must("adminSetAdmin", map[string]any{"id": "bo", "admin": true})
	ann.must("adminSaveSettings", map[string]any{"values": map[string]bool{"suggestions": false}})
	ann.must("bootstrap", nil) // reads aren't logged

	entries := ann.must("adminActivity", nil)["entries"].([]any)
	var lines []string
	for _, e := range entries {
		m := e.(map[string]any)
		line := m["action"].(string) + "|" + str(m["who"]) + "|" + str(m["target"])
		if m["ok"] != true {
			line += "|failed"
		}
		lines = append(lines, line)
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{"sign-in||bo|failed", "sign-in|bo|", "adminSetAdmin|ann|bo", "adminSaveSettings|ann|", "account-created|bo|"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "bootstrap") {
		t.Error("a read was logged")
	}
	if strings.Contains(all, "correct horse") || strings.Contains(all, "wrong") && strings.Contains(all, "password\":\"wrong") {
		t.Error("a password got into the log")
	}
	// Only failures.
	for _, e := range ann.must("adminActivity", map[string]any{"failed": true})["entries"].([]any) {
		if e.(map[string]any)["ok"] == true {
			t.Error("a success among failures")
		}
	}
	_ = bo
}

func str(v any) string { s, _ := v.(string); return s }

// uaTransport sends requests with a User-Agent.
type uaTransport string

func (u uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", string(u))
	return http.DefaultTransport.RoundTrip(r)
}
