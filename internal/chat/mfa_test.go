package chat

import (
	"context"
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B (SHA-1), last six digits.
func TestTOTPVectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got := TOTPCode(secret, time.Unix(unix, 0)); got != want {
			t.Errorf("t=%d: %s, want %s", unix, got, want)
		}
	}
}

func TestCheckTOTPSkewAndReplay(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	step := now.Unix() / totpPeriod
	if got := checkTOTP(secret, TOTPCode(secret, now), now, 0); got != step {
		t.Fatalf("current code: step %d, want %d", got, step)
	}
	if got := checkTOTP(secret, TOTPCode(secret, now.Add(-30*time.Second)), now, 0); got != step-1 {
		t.Fatal("previous step not accepted (clock drift)")
	}
	if got := checkTOTP(secret, TOTPCode(secret, now.Add(-90*time.Second)), now, 0); got != -1 {
		t.Fatal("code from three steps ago accepted")
	}
	if got := checkTOTP(secret, TOTPCode(secret, now), now, step); got != -1 {
		t.Fatal("replayed code accepted")
	}
	if checkTOTP(secret, "12345", now, 0) != -1 || checkTOTP(secret, "abcdef", now, 0) != -1 {
		t.Fatal("malformed code accepted")
	}
}

func TestMFASetupAndUse(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	if err := svc.SetSecretKey([]byte(strings.Repeat("k", 40))); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann", PasswordHash: "x"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.MFA(ctx, "ann"); st.On() {
		t.Fatal("on by default")
	}
	secret, err := svc.BeginTOTP(ctx, "ann")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmTOTP(ctx, "ann", "000000"); err == nil && TOTPCode(secret, time.Now()) != "000000" {
		t.Fatal("wrong setup code accepted")
	}
	codes, err := svc.ConfirmTOTP(ctx, "ann", TOTPCode(secret, time.Now()))
	if err != nil || len(codes) != recoveryCodes {
		t.Fatalf("confirm: %v %v", codes, err)
	}
	st, _ := svc.MFA(ctx, "ann")
	if !st.On() || strings.Join(st.Methods(), ",") != "totp,recovery" || st.Pending != "" {
		t.Fatalf("state: %+v", st)
	}
	// Encrypted at rest: neither the secret nor recovery hashes are readable in the store.
	raw, _ := svc.rawStore.Settings(ctx)
	if v := raw[mfaPrefix+"ann"]; !strings.HasPrefix(v, sealedPrefix) || strings.Contains(v, secret) {
		t.Fatalf("stored in the clear: %.60s", v)
	}
	// The code used to confirm can't sign in again (replay).
	if err := svc.VerifyMFA(ctx, "ann", MFATOTP, TOTPCode(secret, time.Now())); err == nil {
		t.Fatal("setup code replayed at sign-in")
	}
	// Recovery codes work once, in any case and with or without dashes.
	sloppy := strings.ToUpper(strings.ReplaceAll(codes[3], "-", " "))
	if err := svc.VerifyMFA(ctx, "ann", MFARecovery, sloppy); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	if err := svc.VerifyMFA(ctx, "ann", MFARecovery, codes[3]); err == nil {
		t.Fatal("recovery code used twice")
	}
	if st, _ := svc.MFA(ctx, "ann"); len(st.Recovery) != recoveryCodes-1 {
		t.Fatalf("recovery codes left: %d", len(st.Recovery))
	}
	// Email codes too; turning the app off leaves email on.
	if _, err := svc.EnableEmailMFA(ctx, "ann"); err != nil {
		t.Fatal(err)
	}
	if err := svc.DisableMFA(ctx, "ann", MFATOTP); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.MFA(ctx, "ann"); !st.EmailOn || st.TOTPOn || st.TOTPSecret != "" || len(st.Recovery) == 0 {
		t.Fatalf("after turning the app off: %+v", st)
	}
	if err := svc.DisableMFA(ctx, "ann", MFAEmail); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.MFA(ctx, "ann"); st.On() || len(st.Recovery) != 0 {
		t.Fatalf("everything off should clear recovery codes: %+v", st)
	}
	// Who has it, for the admin list; and deleting the account clears it.
	if _, err := svc.EnableEmailMFA(ctx, "ann"); err != nil {
		t.Fatalf("svc.EnableEmailMFA: %v", err)
	}
	if who, _ := svc.MFAUsers(ctx); !who["ann"] {
		t.Fatal("MFAUsers misses ann")
	}
	if _, err := svc.DeleteUser(ctx, "ann", "admin"); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.MFA(context.Background(), "ann"); st.On() {
		t.Fatal("two-step settings outlived the account")
	}
}

func TestSetupExpires(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	secret, _ := svc.BeginTOTP(ctx, "bo")
	st, _ := svc.MFA(ctx, "bo")
	st.PendingUntil = time.Now().Add(-time.Second)
	if err := svc.SaveMFA(ctx, "bo", st); err != nil {
		t.Fatalf("svc.SaveMFA: %v", err)
	}
	if _, err := svc.ConfirmTOTP(ctx, "bo", TOTPCode(secret, time.Now())); err == nil {
		t.Fatal("expired setup confirmed")
	}
}
