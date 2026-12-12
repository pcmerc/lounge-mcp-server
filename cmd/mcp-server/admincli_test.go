package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/memory"
	"mcpserver/internal/web"
)

func TestResetPassword(t *testing.T) {
	ctx := context.Background()
	svc := chat.NewService(chat.NewMemStore(memory.HashEmbedder{}), nil, nil, nil, log.New(io.Discard, "", 0))
	if err := svc.SetSecretKey([]byte(strings.Repeat("k", 40))); err != nil {
		t.Fatalf("svc.SetSecretKey: %v", err)
	}
	old, _ := web.HashPassword("forgotten-one")
	if _, err := svc.CreateUser(ctx, chat.User{ID: "ann", DisplayName: "Ann", PasswordHash: old}); err != nil {
		t.Fatal(err)
	}
	if _, err := resetPassword(ctx, svc, "nobody", "", false, true); err == nil {
		t.Fatal("unknown account accepted")
	}
	if _, err := resetPassword(ctx, svc, "ann", "short", false, true); err == nil {
		t.Fatal("short password accepted")
	}
	epoch := svc.SessionEpoch("ann")

	res, err := resetPassword(ctx, svc, "@Ann", "", false, true)
	if err != nil || res.user != "ann" || len(res.generated) != 23 {
		t.Fatalf("generated: %+v %v", res, err)
	}
	u, _ := svc.Store().GetUser(ctx, "ann")
	if !web.CheckPassword(res.generated, u.PasswordHash) || web.CheckPassword("forgotten-one", u.PasswordHash) {
		t.Fatal("password not changed")
	}
	if svc.SessionEpoch("ann") == epoch {
		t.Fatal("sessions not ended")
	}

	// Two-step stays on unless asked; then it's turned off.
	secret, _ := svc.BeginTOTP(ctx, "ann")
	if _, err := svc.ConfirmTOTP(ctx, "ann", chat.TOTPCode(secret, time.Now())); err != nil {
		t.Fatal(err)
	}
	if res, _ := resetPassword(ctx, svc, "ann", "my own password", false, true); !res.mfaOn || res.generated != "" {
		t.Fatalf("kept two-step: %+v", res)
	}
	if res, _ := resetPassword(ctx, svc, "ann", "my own password", true, true); !res.mfaOff {
		t.Fatalf("turn off: %+v", res)
	}
	if st, _ := svc.MFA(ctx, "ann"); st.On() {
		t.Fatal("two-step still on")
	}
}

func TestResetPasswordNeedsDatabase(t *testing.T) {
	t.Setenv("MCP_MEMORY_DSN", "")
	var out, errb bytes.Buffer
	if code := resetPasswordMain([]string{"ann"}, strings.NewReader(""), &out, &errb); code != 2 || !strings.Contains(errb.String(), "-memory-dsn") {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	if code := resetPasswordMain(nil, strings.NewReader(""), &out, &errb); code != 2 {
		t.Fatal("no username accepted")
	}
}
