package web

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

// ---------------------------------------------------------------- a tiny CBOR writer (tests only)

func cborHead(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	case n < 65536:
		return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
	}
	b := []byte{major<<5 | 26, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(b[1:], uint32(n))
	return b
}

func cborEnc(v any) []byte {
	switch x := v.(type) {
	case int:
		if x >= 0 {
			return cborHead(0, uint64(x))
		}
		return cborHead(1, uint64(-1-x))
	case []byte:
		return append(cborHead(2, uint64(len(x))), x...)
	case string:
		return append(cborHead(3, uint64(len(x))), x...)
	case map[any]any:
		keys := make([]any, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return string(cborEnc(keys[i])) < string(cborEnc(keys[j])) })
		out := cborHead(5, uint64(len(x)))
		for _, k := range keys {
			out = append(out, cborEnc(k)...)
			out = append(out, cborEnc(x[k])...)
		}
		return out
	}
	panic("cborEnc: unsupported")
}

// ---------------------------------------------------------------- a software authenticator

type softKey struct {
	credID  []byte
	ec      *ecdsa.PrivateKey
	ed      ed25519.PrivateKey
	count   uint32
	handle  string
	origin  string
	rpID    string
	noUV    bool
	counter bool // keeps a signature counter (security keys do)
}

func newSoftKey(ed bool, origin, rpID string) *softKey {
	k := &softKey{credID: make([]byte, 16), origin: origin, rpID: rpID}
	rand.Read(k.credID)
	if ed {
		_, k.ed, _ = ed25519.GenerateKey(rand.Reader)
	} else {
		k.ec, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	return k
}

func (k *softKey) cose() []byte {
	if k.ed != nil {
		return cborEnc(map[any]any{1: 1, 3: -8, -1: 6, -2: []byte(k.ed.Public().(ed25519.PublicKey))})
	}
	x, y := make([]byte, 32), make([]byte, 32)
	k.ec.X.FillBytes(x)
	k.ec.Y.FillBytes(y)
	return cborEnc(map[any]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
}

func (k *softKey) authData(attested bool) []byte {
	h := sha256.Sum256([]byte(k.rpID))
	flags := byte(flagUP | flagUV | flagBE | flagBS)
	if k.noUV {
		flags &^= flagUV
	}
	if attested {
		flags |= flagAT
	}
	if k.counter {
		k.count++
	}
	b := append([]byte(nil), h[:]...)
	b = append(b, flags, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(b[33:], k.count)
	if attested {
		b = append(b, make([]byte, 16)...) // aaguid
		b = append(b, byte(len(k.credID)>>8), byte(len(k.credID)))
		b = append(b, k.credID...)
		b = append(b, k.cose()...)
	}
	return b
}

func clientDataFor(typ, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

func (k *softKey) create(opts map[string]any) map[string]any {
	pk := opts["publicKey"].(map[string]any)
	k.handle = pk["user"].(map[string]any)["id"].(string)
	cdj := clientDataFor("webauthn.create", pk["challenge"].(string), k.origin)
	att := cborEnc(map[any]any{"fmt": "none", "attStmt": map[any]any{}, "authData": k.authData(true)})
	return map[string]any{"id": b64u.EncodeToString(k.credID), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64u.EncodeToString(cdj), "attestationObject": b64u.EncodeToString(att), "transports": []string{"internal"}}}
}

func (k *softKey) get(opts map[string]any) map[string]any {
	pk := opts["publicKey"].(map[string]any)
	cdj := clientDataFor("webauthn.get", pk["challenge"].(string), k.origin)
	ad := k.authData(false)
	h := sha256.Sum256(cdj)
	msg := append(append([]byte(nil), ad...), h[:]...)
	var sig []byte
	if k.ed != nil {
		sig = ed25519.Sign(k.ed, msg)
	} else {
		d := sha256.Sum256(msg)
		sig, _ = ecdsa.SignASN1(rand.Reader, k.ec, d[:])
	}
	return map[string]any{"id": b64u.EncodeToString(k.credID), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64u.EncodeToString(cdj), "authenticatorData": b64u.EncodeToString(ad),
		"signature": b64u.EncodeToString(sig), "userHandle": k.handle}}
}

// ---------------------------------------------------------------- tests

const testOrigin = "https://lounge.example.com"

func passkeyRig(t *testing.T) *rig {
	r := newRig(t)
	r.gw.passkeyOrigin = testOrigin
	return r
}

func addPasskey(t *testing.T, c *client, k *softKey) {
	t.Helper()
	st, opts := postJSON(c, "/ui/auth/passkey/register-options", nil)
	if st != 200 {
		t.Fatalf("register-options: %d %v", st, opts)
	}
	sel := opts["publicKey"].(map[string]any)["authenticatorSelection"].(map[string]any)
	if sel["userVerification"] != "required" || sel["residentKey"] != "required" {
		t.Errorf("selection: %v", sel)
	}
	if st, out := postJSON(c, "/ui/auth/passkey/register", map[string]any{"name": "My phone", "credential": k.create(opts)}); st != 200 {
		t.Fatalf("register: %d %v", st, out)
	}
}

func passkeyLogin(c *client, k *softKey) (int, map[string]any) {
	_, opts := postJSON(c, "/ui/auth/passkey/options", nil)
	return postJSON(c, "/ui/auth/passkey/login", map[string]any{"credential": k.get(opts)})
}

func TestPasskeySignIn(t *testing.T) {
	for _, ed := range []bool{false, true} {
		r := passkeyRig(t)
		r.signup(t, "ann")
		bo := r.signup(t, "bo")
		key := newSoftKey(ed, testOrigin, "lounge.example.com")
		addPasskey(t, bo, key)

		st := bo.must("passkeyStatus", nil)
		keys := st["keys"].([]any)
		if len(keys) != 1 || keys[0].(map[string]any)["name"] != "My phone" || keys[0].(map[string]any)["synced"] != true {
			t.Fatalf("status: %v", st)
		}

		// A new browser signs in with it, no password.
		other := r.fresh(t)
		if st, out := passkeyLogin(other, key); st != 200 || out["user"].(map[string]any)["id"] != "bo" {
			t.Fatalf("ed=%v login: %d %v", ed, st, out)
		}
		if !signedIn(other) {
			t.Fatal("not signed in after a passkey")
		}

		// The same answer can't be used twice.
		_, opts := postJSON(r.fresh(t), "/ui/auth/passkey/options", nil)
		answer := key.get(opts)
		if st, _ := postJSON(r.fresh(t), "/ui/auth/passkey/login", map[string]any{"credential": answer}); st != 200 {
			t.Fatalf("first use refused: %d", st)
		}
		if st, _ := postJSON(r.fresh(t), "/ui/auth/passkey/login", map[string]any{"credential": answer}); st != 401 {
			t.Errorf("replayed answer: %d, want 401", st)
		}
	}
}

func TestPasskeyRefusals(t *testing.T) {
	r := passkeyRig(t)
	r.signup(t, "ann")
	bo := r.signup(t, "bo")
	key := newSoftKey(false, testOrigin, "lounge.example.com")
	addPasskey(t, bo, key)

	try := func(name string, k *softKey, mutate func(map[string]any)) {
		t.Helper()
		c := r.fresh(t)
		_, opts := postJSON(c, "/ui/auth/passkey/options", nil)
		cred := k.get(opts)
		if mutate != nil {
			mutate(cred)
		}
		if st, _ := postJSON(c, "/ui/auth/passkey/login", map[string]any{"credential": cred}); st != 401 || signedIn(c) {
			t.Errorf("%s: %d, want 401", name, st)
		}
	}
	// A phishing site's page: same key, other origin.
	phish := *key
	phish.origin = "https://lounge-example.evil"
	try("other origin", &phish, nil)
	// Made for another site.
	rp := *key
	rp.rpID = "evil.example"
	try("other rp id", &rp, nil)
	// The device didn't check the person.
	nouv := *key
	nouv.noUV = true
	try("no user verification", &nouv, nil)
	// Someone else's key, claiming to be this credential.
	forged := newSoftKey(false, testOrigin, "lounge.example.com")
	forged.credID, forged.handle = key.credID, key.handle
	try("wrong key", forged, nil)
	// A challenge we never gave.
	try("made-up challenge", key, func(cred map[string]any) {
		resp := cred["response"].(map[string]any)
		resp["clientDataJSON"] = b64u.EncodeToString(clientDataFor("webauthn.get", b64u.EncodeToString([]byte("not ours, not ours, not ours!!!!")), testOrigin))
	})
	// A passkey nobody registered.
	try("unknown", newSoftKey(false, testOrigin, "lounge.example.com"), nil)
	// Signature tampered with.
	try("bad signature", key, func(cred map[string]any) {
		resp := cred["response"].(map[string]any)
		sig, _ := decodeB64u(resp["signature"].(string))
		sig[len(sig)-1] ^= 1
		resp["signature"] = b64u.EncodeToString(sig)
	})
	// A counter that goes backwards: a copied security key.
	sk := newSoftKey(false, testOrigin, "lounge.example.com")
	sk.counter = true
	addPasskey(t, bo, sk)
	if st, _ := passkeyLogin(r.fresh(t), sk); st != 200 {
		t.Fatalf("counter key: %d", st)
	}
	sk.count = 0
	try("counter went back", sk, nil)
}

func TestPasskeyManagement(t *testing.T) {
	r := passkeyRig(t)
	ann := r.signup(t, "ann") // admin
	bo := r.signup(t, "bo")
	key := newSoftKey(false, testOrigin, "lounge.example.com")
	addPasskey(t, bo, key)
	id := b64u.EncodeToString(key.credID)

	// The same passkey can't be added twice (to anyone).
	_, opts := postJSON(bo, "/ui/auth/passkey/register-options", nil)
	if ex := opts["publicKey"].(map[string]any)["excludeCredentials"].([]any); len(ex) != 1 {
		t.Errorf("exclude: %v", ex)
	}
	if st, _ := postJSON(bo, "/ui/auth/passkey/register", map[string]any{"credential": key.create(opts)}); st != 400 {
		t.Errorf("same passkey again: %d", st)
	}

	// Confirming it's you with the passkey.
	_, copts := postJSON(bo, "/ui/auth/passkey/confirm-options", nil)
	if allow := copts["publicKey"].(map[string]any)["allowCredentials"].([]any); len(allow) != 1 {
		t.Fatalf("allow: %v", copts)
	}
	if st, out := postJSON(bo, "/ui/auth/passkey/confirm", map[string]any{"credential": key.get(copts)}); st != 200 {
		t.Fatalf("confirm: %d %v", st, out)
	}
	// Someone else's passkey doesn't confirm for you.
	_, copts = postJSON(ann, "/ui/auth/passkey/register-options", nil) // ann has none: confirm-options refuses
	if st, _ := postJSON(ann, "/ui/auth/passkey/confirm-options", nil); st != 400 {
		t.Errorf("confirm-options without passkeys: %d", st)
	}

	bo.must("passkeyRename", map[string]any{"id": id, "name": "  Work   laptop "})
	if n := bo.must("passkeyStatus", nil)["keys"].([]any)[0].(map[string]any)["name"]; n != "Work laptop" {
		t.Errorf("renamed: %v", n)
	}

	// The admin list shows a count; an admin can remove them all.
	users := ann.must("adminUsers", nil)["users"].([]any)
	for _, u := range users {
		if m := u.(map[string]any); m["id"] == "bo" && m["passkeys"] != float64(1) {
			t.Errorf("admin list: %v", m)
		}
	}
	ann.must("adminRemovePasskeys", map[string]any{"id": "bo"})
	if st, _ := passkeyLogin(r.fresh(t), key); st != 401 {
		t.Errorf("removed passkey still signs in: %d", st)
	}

	// Turned off: no sign-in, no adding.
	key2 := newSoftKey(false, testOrigin, "lounge.example.com")
	bo2 := r.signup(t, "cy")
	addPasskey(t, bo2, key2)
	ann.must("adminSaveSettings", map[string]any{"values": map[string]bool{"passkeys": false}})
	if st, _ := postJSON(r.fresh(t), "/ui/auth/passkey/options", nil); st != 403 {
		t.Errorf("options while off: %d", st)
	}
	if st, _ := postJSON(bo2, "/ui/auth/passkey/register-options", nil); st != 403 {
		t.Errorf("adding while off: %d", st)
	}
	ann.must("adminSaveSettings", map[string]any{"values": map[string]bool{"passkeys": true}})
	if st, _ := passkeyLogin(r.fresh(t), key2); st != 200 {
		t.Errorf("back on: %d", st)
	}

	// Deleting the account deletes its passkeys.
	ann.must("adminDeleteUser", map[string]any{"id": "cy"})
	if _, _, _, ok := r.svc.FindPasskey(t.Context(), b64u.EncodeToString(key2.credID)); ok {
		t.Error("passkey outlived its account")
	}
}

// Passkeys aren't offered where browsers refuse them.
func TestPasskeySite(t *testing.T) {
	r := newRig(t) // no -passkey-origin; the test server is on 127.0.0.1
	if st, out := postJSON(r.fresh(t), "/ui/auth/passkey/options", nil); st != 400 || !strings.Contains(out["error"].(string), "IP address") {
		t.Errorf("on an IP address: %d %v", st, out)
	}
	for in, want := range map[string]string{"https://Lounge.Example.com/": "https://lounge.example.com", "https://a.lan:8443": "https://a.lan:8443", "http://localhost:8080": "http://localhost:8080"} {
		if got, err := PasskeyOrigin(in); err != nil || got != want {
			t.Errorf("PasskeyOrigin(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"http://lounge.example.com", "https://10.0.0.5", "lounge.example.com", "https://a.lan/path"} {
		if _, err := PasskeyOrigin(bad); err == nil {
			t.Errorf("PasskeyOrigin(%q) accepted", bad)
		}
	}
}

// The CBOR reader doesn't fall over on hostile input.
func TestCBORHostile(t *testing.T) {
	for _, b := range [][]byte{nil, {0x9f}, {0x5b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, {0x9b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		{0xbb, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, append([]byte(strings.Repeat("\x81", 100)), 0)} {
		if _, _, err := cborDecode(b); err == nil {
			t.Errorf("% x: accepted", b)
		}
	}
}
