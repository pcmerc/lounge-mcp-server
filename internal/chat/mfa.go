package chat

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"
)

// mfaMu makes each read-check-save of two-step settings one step, so the
// same authenticator or recovery code can't be used twice at once.
var mfaMu sync.Mutex

// Two-step sign-in (MFA). After the password, people with it on also give a
// code: from an authenticator app (TOTP, RFC 6238), from an email, or one of
// their recovery codes.
//
// Each person's state is one setting ("mfa.<id>"), encrypted like other
// secrets (sealed.go), since it holds the authenticator secret. Recovery
// codes are kept only as hashes. Authenticator codes can't be replayed: the
// last time step used is remembered and only later ones are accepted.

const (
	mfaPrefix        = "mfa."
	totpPeriod       = 30
	totpDigits       = 6
	totpSkew         = 1 // steps either side, for clocks that drift
	totpPendingTTL   = 15 * time.Minute
	recoveryCodes    = 10
	FeatureMFA       = "mfa"
	MFATOTP          = "totp"
	MFAEmail         = "email"
	MFARecovery      = "recovery"
	recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789" // no 0/o, 1/l/i
)

// MFAState is one person's two-step settings.
type MFAState struct {
	TOTPSecret   string    `json:"totp_secret,omitempty"` // base32
	TOTPOn       bool      `json:"totp_on,omitempty"`
	TOTPLastStep int64     `json:"totp_last_step,omitempty"`
	EmailOn      bool      `json:"email_on,omitempty"`
	Recovery     []string  `json:"recovery,omitempty"` // sha256 hex of unused codes
	Pending      string    `json:"pending,omitempty"`  // authenticator secret being set up
	PendingUntil time.Time `json:"pending_until,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// On reports whether sign-in needs a second step.
func (m MFAState) On() bool { return m.TOTPOn || m.EmailOn }

// Methods lists what can be used at sign-in.
func (m MFAState) Methods() []string {
	var out []string
	if m.TOTPOn {
		out = append(out, MFATOTP)
	}
	if m.EmailOn {
		out = append(out, MFAEmail)
	}
	if m.On() && len(m.Recovery) > 0 {
		out = append(out, MFARecovery)
	}
	return out
}

// mfaStore is the store without directory notifications: a person's
// two-step settings change nothing anyone else sees (but are still encrypted).
func (s *Service) mfaStore() Store {
	if w, ok := s.store.(watchedStore); ok {
		return w.Store
	}
	return s.store
}

// MFA reads a person's two-step settings.
func (s *Service) MFA(ctx context.Context, userID string) (MFAState, error) {
	vals, err := s.mfaStore().Settings(ctx)
	if err != nil {
		return MFAState{}, err
	}
	var st MFAState
	if raw := vals[mfaPrefix+userID]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return MFAState{}, fmt.Errorf("two-step settings for %s: %w", userID, err)
		}
	}
	return st, nil
}

// SaveMFA stores a person's two-step settings ("" clears them).
func (s *Service) SaveMFA(ctx context.Context, userID string, st MFAState) error {
	if !st.On() && st.Pending == "" {
		return s.mfaStore().SetSetting(ctx, mfaPrefix+userID, "")
	}
	st.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.mfaStore().SetSetting(ctx, mfaPrefix+userID, string(b))
}

// ---------------------------------------------------------------- authenticator apps

// NewTOTPSecret makes a 160-bit secret (base32, as authenticator apps expect).
func NewTOTPSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

// TOTPURI is what the setup QR code holds.
func TOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	v := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + v.Encode()
}

// totpAt is the code for one time step.
func totpAt(secret string, step int64) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimRight(secret, "=")))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, n%1_000_000), nil
}

// TOTPCode is the current code for a secret (tests and tools).
func TOTPCode(secret string, t time.Time) string {
	c, _ := totpAt(secret, t.Unix()/totpPeriod)
	return c
}

// checkTOTP finds the time step a code belongs to (within the allowed
// drift), or -1. Steps at or before after are refused (replays).
func checkTOTP(secret, code string, now time.Time, after int64) int64 {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != totpDigits {
		return -1
	}
	cur := now.Unix() / totpPeriod
	for d := -totpSkew; d <= totpSkew; d++ {
		step := cur + int64(d)
		if step <= after {
			continue
		}
		want, err := totpAt(secret, step)
		if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step
		}
	}
	return -1
}

// ---------------------------------------------------------------- recovery codes

// NewRecoveryCodes makes ten codes like "k7m2-x9qp-4tnc" and their hashes.
func NewRecoveryCodes() (codes, hashes []string) {
	max := big.NewInt(int64(len(recoveryAlphabet)))
	for i := 0; i < recoveryCodes; i++ {
		var b strings.Builder
		for j := 0; j < 12; j++ {
			if j > 0 && j%4 == 0 {
				b.WriteByte('-')
			}
			n, err := rand.Int(rand.Reader, max)
			if err != nil {
				panic(err)
			}
			b.WriteByte(recoveryAlphabet[n.Int64()])
		}
		codes = append(codes, b.String())
		hashes = append(hashes, hashRecovery(b.String()))
	}
	return codes, hashes
}

func normalizeRecovery(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	return strings.NewReplacer("-", "", " ", "").Replace(code)
}

func hashRecovery(code string) string {
	sum := sha256.Sum256([]byte("lounge-recovery:" + normalizeRecovery(code)))
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------- verifying a code

// ErrMFACode: the code was wrong, expired or already used.
var ErrMFACode = errors.New("that code isn't right, or it was already used")

// VerifyMFA checks a sign-in code (authenticator or recovery code) and
// records its use. Email codes are checked by the caller (they're tokens).
func (s *Service) VerifyMFA(ctx context.Context, userID, method, code string) error {
	mfaMu.Lock()
	defer mfaMu.Unlock()
	st, err := s.MFA(ctx, userID)
	if err != nil {
		return err
	}
	switch method {
	case MFATOTP:
		if !st.TOTPOn {
			return ErrMFACode
		}
		step := checkTOTP(st.TOTPSecret, code, time.Now(), st.TOTPLastStep)
		if step < 0 {
			return ErrMFACode
		}
		st.TOTPLastStep = step
		return s.SaveMFA(ctx, userID, st)
	case MFARecovery:
		h := hashRecovery(code)
		for i, have := range st.Recovery {
			if subtle.ConstantTimeCompare([]byte(have), []byte(h)) == 1 {
				st.Recovery = append(st.Recovery[:i], st.Recovery[i+1:]...)
				return s.SaveMFA(ctx, userID, st)
			}
		}
		return ErrMFACode
	}
	return ErrMFACode
}

// BeginTOTP starts setting up an authenticator: a new secret, waiting for a
// first code to prove the app has it.
func (s *Service) BeginTOTP(ctx context.Context, userID string) (string, error) {
	mfaMu.Lock()
	defer mfaMu.Unlock()
	st, err := s.MFA(ctx, userID)
	if err != nil {
		return "", err
	}
	st.Pending, st.PendingUntil = NewTOTPSecret(), time.Now().Add(totpPendingTTL)
	return st.Pending, s.SaveMFA(ctx, userID, st)
}

// ConfirmTOTP turns the authenticator on once it shows a correct code. It
// returns new recovery codes when this is the first method.
func (s *Service) ConfirmTOTP(ctx context.Context, userID, code string) ([]string, error) {
	mfaMu.Lock()
	defer mfaMu.Unlock()
	st, err := s.MFA(ctx, userID)
	if err != nil {
		return nil, err
	}
	if st.Pending == "" || time.Now().After(st.PendingUntil) {
		return nil, inputErr("the setup expired; start again")
	}
	step := checkTOTP(st.Pending, code, time.Now(), 0)
	if step < 0 {
		return nil, inputErr("that code doesn't match; check the app shows Lounge and try the newest code")
	}
	first := !st.On()
	st.TOTPSecret, st.TOTPOn, st.TOTPLastStep, st.Pending, st.PendingUntil = st.Pending, true, step, "", time.Time{}
	var codes []string
	if first || len(st.Recovery) == 0 {
		codes, st.Recovery = NewRecoveryCodes()
	}
	return codes, s.SaveMFA(ctx, userID, st)
}

// EnableEmailMFA turns emailed codes on (after the caller checked a code).
func (s *Service) EnableEmailMFA(ctx context.Context, userID string) ([]string, error) {
	mfaMu.Lock()
	defer mfaMu.Unlock()
	st, err := s.MFA(ctx, userID)
	if err != nil {
		return nil, err
	}
	first := !st.On()
	st.EmailOn = true
	var codes []string
	if first || len(st.Recovery) == 0 {
		codes, st.Recovery = NewRecoveryCodes()
	}
	return codes, s.SaveMFA(ctx, userID, st)
}

// DisableMFA turns a method off ("" = everything). With nothing left on,
// recovery codes go too.
func (s *Service) DisableMFA(ctx context.Context, userID, method string) error {
	mfaMu.Lock()
	defer mfaMu.Unlock()
	st, err := s.MFA(ctx, userID)
	if err != nil {
		return err
	}
	switch method {
	case MFATOTP:
		st.TOTPOn, st.TOTPSecret, st.TOTPLastStep = false, "", 0
	case MFAEmail:
		st.EmailOn = false
	case "":
		st = MFAState{}
	default:
		return inputErr("unknown method %q", method)
	}
	if !st.On() {
		st = MFAState{}
	}
	return s.SaveMFA(ctx, userID, st)
}

// NewRecoveryCodesFor replaces someone's recovery codes.
func (s *Service) NewRecoveryCodesFor(ctx context.Context, userID string) ([]string, error) {
	mfaMu.Lock()
	defer mfaMu.Unlock()
	st, err := s.MFA(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !st.On() {
		return nil, inputErr("turn on two-step sign-in first")
	}
	codes, hashes := NewRecoveryCodes()
	st.Recovery = hashes
	return codes, s.SaveMFA(ctx, userID, st)
}

// MFAUsers lists who has two-step sign-in on (one read for the whole list).
func (s *Service) MFAUsers(ctx context.Context) (map[string]bool, error) {
	vals, err := s.mfaStore().Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for k, v := range vals {
		if id, ok := strings.CutPrefix(k, mfaPrefix); ok && v != "" {
			var st MFAState
			if json.Unmarshal([]byte(v), &st) == nil && st.On() {
				out[id] = true
			}
		}
	}
	return out, nil
}
