package web

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// pushService is a stand-in push service: it keeps what it's sent, and the
// browser side decrypts it.
type pushService struct {
	*httptest.Server
	mu    sync.Mutex
	got   [][]byte
	gone  bool
	ua    *ecdh.PrivateKey
	auth  []byte
	authz []string
}

func newPushService(t *testing.T) *pushService {
	p := &pushService{auth: make([]byte, 16)}
	p.ua, _ = ecdh.P256().GenerateKey(rand.Reader)
	rand.Read(p.auth)
	p.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.gone {
			w.WriteHeader(410)
			return
		}
		p.got = append(p.got, b)
		p.authz = append(p.authz, r.Header.Get("Authorization"))
		w.WriteHeader(201)
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *pushService) sub() map[string]any {
	enc := base64.RawURLEncoding
	return map[string]any{"endpoint": p.URL + "/send/abc", "keys": map[string]string{
		"p256dh": enc.EncodeToString(p.ua.PublicKey().Bytes()), "auth": enc.EncodeToString(p.auth)}}
}

// messages decrypts what arrived, the way the browser would.
func (p *pushService) messages(t *testing.T) []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []map[string]any
	for _, body := range p.got {
		salt, idlen := body[:16], int(body[20])
		asPub, _ := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
		shared, _ := p.ua.ECDH(asPub)
		info := append(append([]byte("WebPush: info\x00"), p.ua.PublicKey().Bytes()...), asPub.Bytes()...)
		ikm, _ := hkdf.Key(sha256.New, shared, p.auth, string(info), 32)
		cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
		nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
		blk, _ := aes.NewCipher(cek)
		gcm, _ := cipher.NewGCM(blk)
		plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
		if err != nil {
			t.Fatalf("can't decrypt: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(plain[:len(plain)-1], &m); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		out = append(out, m)
	}
	return out
}

func waitPush(t *testing.T, p *pushService, n int) []map[string]any {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ms := p.messages(t); len(ms) >= n {
			return ms
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected %d notifications, got %d", n, len(p.messages(t)))
	return nil
}

func TestPushNotifications(t *testing.T) {
	r := newRig(t)
	svc := newPushService(t)
	r.gw.pushClient = svc.Client()
	r.signup(t, "ann")
	bo := r.signup(t, "bo")
	cy := r.signup(t, "cy")

	info := bo.must("pushInfo", nil)
	if k, _ := base64.RawURLEncoding.DecodeString(info["public_key"].(string)); len(k) != 65 {
		t.Fatalf("public key: %v", info)
	}
	if _, e := bo.rpc("pushSubscribe", map[string]any{"subscription": map[string]any{"endpoint": "http://evil/x", "keys": map[string]string{"p256dh": "x", "auth": "y"}}}); e == nil {
		t.Fatal("accepted a bad subscription")
	}
	bo.must("pushSubscribe", map[string]any{"subscription": svc.sub(), "agent": "Mozilla/5.0 (Android 14) Chrome/130"})
	bo.must("setMyNotifications", map[string]any{"push": true, "direct": true, "mentions": true, "preview": true})

	// A test, right away.
	bo.must("pushTest", nil)
	if m := waitPush(t, svc, 1)[0]; m["body"] != "Notifications work on this device." {
		t.Fatalf("test: %v", m)
	}
	if !strings.HasPrefix(svc.authz[0], "vapid t=") {
		t.Errorf("authorization %q", svc.authz[0])
	}

	// bo hasn't been around (his page hasn't checked in): cy's message arrives as a notification.
	r.gw.notify.mu.Lock()
	r.gw.notify.seen["bo"] = time.Now().Add(-time.Hour)
	r.gw.notify.mu.Unlock()
	dm := cy.must("openDirect", map[string]any{"kind": "user", "id": "bo"})["id"].(string)
	cy.must("send", map[string]any{"conversation_id": dm, "content": "lunch at noon?"})
	m := waitPush(t, svc, 2)[1]
	if m["title"] != "Cy" || m["body"] != "lunch at noon?" || m["url"] != "/#"+dm || m["conv"] != dm {
		t.Fatalf("message: %v", m)
	}
	// Another one right after: not again so soon for the same conversation.
	cy.must("send", map[string]any{"conversation_id": dm, "content": "or one?"})
	time.Sleep(200 * time.Millisecond)
	if n := len(svc.messages(t)); n != 2 {
		t.Errorf("%d notifications (want 2: one per conversation per %s)", n, pushGap)
	}

	// While he's looking: nothing.
	bo.must("bootstrap", nil) // his page checks in
	r.gw.push.mu.Lock()
	r.gw.push.last = nil
	r.gw.push.mu.Unlock()
	cy.must("send", map[string]any{"conversation_id": dm, "content": "hello?"})
	time.Sleep(200 * time.Millisecond)
	if n := len(svc.messages(t)); n != 2 {
		t.Errorf("notified someone who's looking (%d)", n)
	}

	// A subscription the push service says is gone is forgotten.
	svc.mu.Lock()
	svc.gone = true
	svc.mu.Unlock()
	if _, e := bo.rpc("pushTest", nil); e == nil {
		t.Error("test succeeded to a gone subscription")
	}
	if devs := bo.must("pushInfo", nil)["devices"].([]any); len(devs) != 0 {
		t.Errorf("gone subscription kept: %v", devs)
	}
}

func TestServiceWorkerAndManifest(t *testing.T) {
	r := newRig(t)
	for path, ct := range map[string]string{"/sw.js": "text/javascript", "/manifest.webmanifest": "application/manifest+json"} {
		resp, err := http.Get(r.ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), ct) || len(b) < 100 {
			t.Errorf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	var man map[string]any
	resp, _ := http.Get(r.ts.URL + "/manifest.webmanifest")
	if err := json.NewDecoder(resp.Body).Decode(&man); err != nil {
		t.Fatalf("json.NewDecoder(resp.Body).Decode: %v", err)
	}
	resp.Body.Close()
	for _, ic := range man["icons"].([]any) {
		src := ic.(map[string]any)["src"].(string)
		resp, err := http.Get(r.ts.URL + src)
		if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
			t.Errorf("icon %s: %v %v", src, err, resp.StatusCode)
		}
		resp.Body.Close()
	}
}

// Signing a device out (there, or from another device) stops its
// notifications.
func TestPushStopsWhenSignedOut(t *testing.T) {
	r := newRig(t)
	svc := newPushService(t)
	r.gw.pushClient = svc.Client()
	r.signup(t, "ann")
	phone := r.signup(t, "bo")
	laptop := r.signupClient(t, "bo")
	tablet := r.signupClient(t, "bo")
	subAt := func(c *client, path string) {
		s := svc.sub()
		s["endpoint"] = svc.URL + path
		c.must("pushSubscribe", map[string]any{"subscription": s, "agent": "test"})
	}
	subAt(phone, "/send/phone")
	subAt(tablet, "/send/tablet")
	subAt(laptop, "/send/laptop")
	if n := len(r.svc.PushSubs("bo")); n != 3 {
		t.Fatalf("%d subscriptions", n)
	}
	// Signing out on the phone forgets the phone's at once.
	if status, _ := phone.post("/ui/auth/logout", nil); status != 200 {
		t.Fatal(status)
	}
	for _, s := range r.svc.PushSubs("bo") {
		if strings.HasSuffix(s.Endpoint, "/phone") {
			t.Fatal("the signed-out phone still gets notifications")
		}
	}
	// The tablet signed out from the laptop: forgotten before the next push.
	tabletID := ""
	for _, d := range laptop.must("myDevices", nil)["devices"].([]any) {
		if m := d.(map[string]any); m["this"] != true {
			tabletID = m["id"].(string)
		}
	}
	laptop.must("signOutDevice", map[string]any{"id": tabletID})
	laptop.must("pushTest", nil)
	msgs := waitPush(t, svc, 1)
	time.Sleep(100 * time.Millisecond)
	if subs := r.svc.PushSubs("bo"); len(subs) != 1 || !strings.HasSuffix(subs[0].Endpoint, "/laptop") || len(svc.messages(t)) != 1 {
		t.Fatalf("subs %v, %d messages %v", subs, len(svc.messages(t)), msgs)
	}
}
