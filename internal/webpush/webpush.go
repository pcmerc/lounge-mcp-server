// Package webpush sends Web Push notifications (RFC 8030) to browsers,
// encrypted for each one (RFC 8291, aes128gcm) and signed with the server's
// VAPID key (RFC 8292), with the standard library only.
//
// The push services (Google's, Mozilla's, Apple's) only pass along bytes
// they can't read: the message is encrypted with a key only the browser
// has.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding

func decode(s string) ([]byte, error) { return b64.DecodeString(strings.TrimRight(s, "=")) }

// Keys is the server's VAPID key pair.
type Keys struct {
	Private string `json:"private"` // the scalar, base64url
	Public  string `json:"public"`  // uncompressed point, base64url: what browsers get as applicationServerKey
}

// NewKeys makes a VAPID key pair.
func NewKeys() (Keys, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return Keys{}, err
	}
	return Keys{Private: b64.EncodeToString(k.Bytes()), Public: b64.EncodeToString(k.PublicKey().Bytes())}, nil
}

func (k Keys) signer() (*ecdsa.PrivateKey, error) {
	d, err := decode(k.Private)
	if err != nil || len(d) != 32 {
		return nil, errors.New("bad VAPID private key")
	}
	priv, err := ecdh.P256().NewPrivateKey(d)
	if err != nil {
		return nil, err
	}
	pub := priv.PublicKey().Bytes()
	return &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(pub[1:33]), Y: new(big.Int).SetBytes(pub[33:])},
		D: new(big.Int).SetBytes(d)}, nil
}

// Subscription is what the browser's PushManager.subscribe() gives.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// Check makes sure a subscription is usable: an https endpoint and keys of
// the right size.
func (s Subscription) Check() error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(s.Endpoint) > 2048 {
		return errors.New("the push endpoint must be an https address")
	}
	pub, err := decode(s.Keys.P256dh)
	if err != nil || len(pub) != 65 {
		return errors.New("bad p256dh key")
	}
	if _, err := ecdh.P256().NewPublicKey(pub); err != nil {
		return errors.New("bad p256dh key")
	}
	if a, err := decode(s.Keys.Auth); err != nil || len(a) != 16 {
		return errors.New("bad auth secret")
	}
	return nil
}

// Encrypt encrypts a payload for one subscription (RFC 8291). asPriv and
// salt are normally random; they're parameters for the test vectors.
func Encrypt(payload []byte, uaPublic, authSecret []byte, asPriv *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	uaPub, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("browser key: %w", err)
	}
	shared, err := asPriv.ECDH(uaPub)
	if err != nil {
		return nil, err
	}
	asPublic := asPriv.PublicKey().Bytes()
	keyInfo := append(append([]byte("WebPush: info\x00"), uaPublic...), asPublic...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	const rs = 4096
	if len(payload)+1+16 > rs {
		return nil, errors.New("payload too large")
	}
	sealed := gcm.Seal(nil, nonce, append(append([]byte(nil), payload...), 2), nil) // 2: the last (only) record
	var out bytes.Buffer
	out.Write(salt)
	_ = binary.Write(&out, binary.BigEndian, uint32(rs))
	out.WriteByte(byte(len(asPublic)))
	out.Write(asPublic)
	out.Write(sealed)
	return out.Bytes(), nil
}

// vapid makes the Authorization header for an endpoint (RFC 8292).
func (k Keys) vapid(endpoint, subject string, now time.Time) (string, error) {
	priv, err := k.signer()
	if err != nil {
		return "", err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	header := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": subject})
	signing := header + "." + b64.EncodeToString(claims)
	h := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, priv, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + k.Public, nil
}

// Message is one notification.
type Message struct {
	Payload []byte
	TTL     time.Duration // how long the push service keeps it for an offline device
	Topic   string        // a newer message with the same topic replaces an undelivered one
	Urgency string        // very-low, low, normal, high
}

// ErrGone: the subscription is no more (unsubscribed, expired); forget it.
var ErrGone = errors.New("the subscription is gone")

// Sender sends notifications.
type Sender struct {
	Keys    Keys
	Subject string // mailto: or https: contact for the push services
	Client  *http.Client
}

// Send encrypts and posts one message to one subscription.
func (s *Sender) Send(ctx context.Context, sub Subscription, m Message) error {
	if err := sub.Check(); err != nil {
		return err
	}
	uaPub, _ := decode(sub.Keys.P256dh)
	auth, _ := decode(sub.Keys.Auth)
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	body, err := Encrypt(m.Payload, uaPub, auth, asPriv, salt)
	if err != nil {
		return err
	}
	authz, err := s.Keys.vapid(sub.Endpoint, orStr(s.Subject, "mailto:admin@localhost"), time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ttl := m.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Authorization", authz)
	if m.Topic != "" {
		req.Header.Set("Topic", m.Topic)
	}
	if m.Urgency != "" {
		req.Header.Set("Urgency", m.Urgency)
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("push service: %s %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
