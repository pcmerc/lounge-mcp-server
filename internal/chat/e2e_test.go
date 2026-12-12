package chat

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func testPub(t *testing.T) string {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

func rnd(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

func testWrapped() WrappedKey {
	return WrappedKey{Salt: rnd(16), Iter: 600000, IV: rnd(12), CT: rnd(154)}
}

func testEnvelope(t *testing.T, keyID string) Envelope {
	return Envelope{KeyID: keyID, EPK: testPub(t), Salt: rnd(16), IV: rnd(12), CT: rnd(48)}
}

func TestE2E(t *testing.T) {
	model := counting(false)
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	dm, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindUser, ID: "bo"})
	withBot, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kai"})

	if _, err := svc.SetE2EKey(ctx, "ann", "not a key", testWrapped(), nil); err == nil {
		t.Fatal("bad public key accepted")
	}
	weak := testWrapped()
	weak.Iter = 1000
	if _, err := svc.SetE2EKey(ctx, "ann", testPub(t), weak, nil); err == nil {
		t.Fatal("weak passphrase key accepted")
	}
	ka, err := svc.SetE2EKey(ctx, "ann", testPub(t), testWrapped(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// bo has no key yet
	if _, err := svc.EnableE2E(ctx, dm.ID, "ann", map[string]Envelope{"ann": testEnvelope(t, ka.KeyID)}); err == nil || !strings.Contains(err.Error(), "hasn't set up") {
		t.Fatalf("%v", err)
	}
	kb, _ := svc.SetE2EKey(ctx, "bo", testPub(t), testWrapped(), nil)
	if _, err := svc.EnableE2E(ctx, withBot.ID, "ann", map[string]Envelope{"ann": testEnvelope(t, ka.KeyID)}); err == nil {
		t.Fatal("a chat with a bot encrypted")
	}
	if _, err := svc.EnableE2E(ctx, dm.ID, "ann", map[string]Envelope{"ann": testEnvelope(t, ka.KeyID), "bo": testEnvelope(t, "old")}); err == nil {
		t.Fatal("envelope for a stale key accepted")
	}
	if _, err := svc.EnableE2E(ctx, dm.ID, "ann", map[string]Envelope{"ann": testEnvelope(t, ka.KeyID), "bo": testEnvelope(t, kb.KeyID)}); err != nil {
		t.Fatal(err)
	}
	// Plain messages are refused now; encrypted ones are stored as ciphertext.
	if _, err := svc.Send(ctx, SendParams{ConversationID: dm.ID, User: Participant{ID: "ann"}, Content: "secret plans"}); err == nil {
		t.Fatal("plain message in an encrypted chat")
	}
	pl := &E2EPayload{V: 1, IV: rnd(12), CT: rnd(40)}
	r, err := svc.Send(ctx, SendParams{ConversationID: dm.ID, User: Participant{ID: "ann"}, E2E: pl})
	if err != nil || r.Message.Content != E2EPlaceholder || !IsEncrypted(r.Message) {
		t.Fatalf("%+v %v", r.Message, err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: dm.ID, User: Participant{ID: "ann"}, E2E: &E2EPayload{V: 1, IV: "short", CT: rnd(40)}}); err == nil {
		t.Fatal("bad payload")
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: withBot.ID, User: Participant{ID: "ann"}, E2E: pl}); err == nil {
		t.Fatal("encrypted message in a plain chat")
	}
	if _, _, err := svc.EditMessage(ctx, dm.ID, r.Message.ID, "ann", "x", false); err == nil {
		t.Fatal("edited an encrypted message")
	}
	if _, err := svc.CreatePoll(ctx, dm.ID, Participant{Kind: KindUser, ID: "ann"}, "q?", []string{"a", "b"}, false); err == nil {
		t.Fatal("poll in an encrypted chat")
	}
	// bo replaces his key: ann (in the chat) can share the chat key for it; outsiders can't.
	kb2, _ := svc.SetE2EKey(ctx, "bo", testPub(t), testWrapped(), nil)
	if err := svc.ShareE2EKey(ctx, dm.ID, "cy", "bo", testEnvelope(t, kb2.KeyID)); err == nil {
		t.Fatal("outsider shared")
	}
	if err := svc.ShareE2EKey(ctx, dm.ID, "ann", "bo", testEnvelope(t, kb.KeyID)); err == nil {
		t.Fatal("shared for an old key")
	}
	if err := svc.ShareE2EKey(ctx, dm.ID, "ann", "bo", testEnvelope(t, kb2.KeyID)); err != nil {
		t.Fatal(err)
	}
	if c, _ := svc.E2EConvOf(dm.ID); c.Envelopes["bo"].KeyID != kb2.KeyID {
		t.Fatal("not stored")
	}
}

func TestE2ERecovery(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	rec := testWrapped()
	k, err := svc.SetE2EKey(ctx, "ann", testPub(t), testWrapped(), &rec)
	if err != nil || k.Recovery == nil {
		t.Fatal(err, k.Recovery)
	}
	w2 := testWrapped()
	w2.Salt = "QUFBQUFBQUFBQUFBQUFBQUJCQkI=" // a different salt: a new passphrase
	got, err := svc.RewrapE2EKey(ctx, "ann", k.KeyID, &w2, nil)
	if err != nil || got.KeyID != k.KeyID || got.Public != k.Public || got.Wrapped.Salt != w2.Salt || got.Recovery == nil || got.UpdatedAt.IsZero() {
		t.Fatalf("%v %+v", err, got)
	}
	if _, err := svc.RewrapE2EKey(ctx, "ann", "old-key", &w2, nil); err == nil {
		t.Fatal("rewrapped a key that isn't current")
	}
	bad := w2
	bad.Iter = 10
	if _, err := svc.RewrapE2EKey(ctx, "ann", k.KeyID, nil, &bad); err == nil {
		t.Fatal("weak recovery copy accepted")
	}
	if _, err := svc.RewrapE2EKey(ctx, "ann", k.KeyID, nil, nil); err == nil {
		t.Fatal("empty rewrap accepted")
	}
}
