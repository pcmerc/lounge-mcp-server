package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, s string) []byte {
	b, err := decode(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// RFC 8291, Appendix A.
func TestRFC8291Example(t *testing.T) {
	asPrivRaw := must(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	asPriv, err := ecdh.P256().NewPrivateKey(asPrivRaw)
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(asPriv.PublicKey().Bytes()); got != "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8" {
		t.Fatalf("as public %s", got)
	}
	body, err := Encrypt([]byte("When I grow up, I want to be a watermelon"),
		must(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		must(t, "BTBZMqHH6r4Tts7J_aSIgg"), asPriv, must(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := b64.EncodeToString(body); got != want {
		t.Fatalf("body\n got %s\nwant %s", got, want)
	}
}

// decryptAsBrowser undoes Encrypt the way a browser does, from its side.
func decryptAsBrowser(t *testing.T, body []byte, ua *ecdh.PrivateKey, auth []byte) []byte {
	salt, idlen := body[:16], int(body[20])
	asPub, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(asPub)
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub.Bytes()...)
	ikm, _ := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	blk, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(blk)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	return plain[:len(plain)-1]
}

func TestSend(t *testing.T) {
	keys, _ := NewKeys()
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	var got *http.Request
	var body []byte
	status := 201
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, body = r, nil
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	var sub Subscription
	sub.Endpoint = srv.URL + "/push/abc"
	sub.Keys.P256dh = b64.EncodeToString(ua.PublicKey().Bytes())
	sub.Keys.Auth = b64.EncodeToString(auth)
	s := &Sender{Keys: keys, Subject: "mailto:ops@example.com", Client: srv.Client()}
	if err := s.Send(context.Background(), sub, Message{Payload: []byte(`{"title":"hi"}`), Topic: "conv1", Urgency: "high"}); err != nil {
		t.Fatal(err)
	}
	if string(decryptAsBrowser(t, body, ua, auth)) != `{"title":"hi"}` {
		t.Fatal("the browser can't read it")
	}
	if got.Header.Get("Content-Encoding") != "aes128gcm" || got.Header.Get("Topic") != "conv1" || got.Header.Get("TTL") == "" {
		t.Errorf("headers %v", got.Header)
	}
	// The VAPID token: signed by our key, for the push service's origin.
	authz := got.Header.Get("Authorization")
	tok := strings.TrimPrefix(strings.Split(authz, ",")[0], "vapid t=")
	parts := strings.Split(tok, ".")
	var claims map[string]any
	cb, _ := decode(parts[1])
	if err := json.Unmarshal(cb, &claims); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if claims["aud"] != srv.URL || claims["sub"] != "mailto:ops@example.com" || claims["exp"].(float64) < float64(time.Now().Unix()) {
		t.Errorf("claims %v", claims)
	}
	pub := must(t, keys.Public)
	pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub)
	if err != nil {
		t.Fatalf("public key: %v", err)
	}
	sig := must(t, parts[2])
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pk, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) || !strings.Contains(authz, "k="+keys.Public) {
		t.Error("bad VAPID signature")
	}
	status = 410
	if err := s.Send(context.Background(), sub, Message{Payload: []byte("x")}); err != ErrGone {
		t.Errorf("410: %v", err)
	}
	sub.Endpoint = "http://insecure/push"
	if err := s.Send(context.Background(), sub, Message{Payload: []byte("x")}); err == nil {
		t.Error("sent to an http endpoint")
	}
}
