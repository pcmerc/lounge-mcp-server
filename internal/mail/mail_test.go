package mail

import (
	"context"
	"strings"
	"testing"

	"mcpserver/internal/mail/mailfake"
)

func TestValidate(t *testing.T) {
	c := Config{Host: "smtp.example.com", From: "lounge@example.com", BaseURL: "https://chat.example.com/"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Port != 587 || c.Security != SecuritySTARTTLS || c.BaseURL != "https://chat.example.com" {
		t.Fatalf("defaults %+v", c)
	}
	for _, bad := range []Config{
		{Host: "", From: "a@b.c", BaseURL: "https://x"},
		{Host: "h", From: "Lounge <a@b.c>", BaseURL: "https://x"},
		{Host: "h", From: "a@b.c", BaseURL: "ftp://x"},
		{Host: "h", From: "a@b.c", BaseURL: "https://x", Security: "ssl3"},
		{Host: "h", From: "a@b.c", BaseURL: "https://x", FromName: "a\r\nBcc: x@y.z"},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, ok := ValidAddress("x@y.z\r\nBcc: evil@z"); ok {
		t.Error("accepted a header injection")
	}
}

func TestSend(t *testing.T) {
	srv := mailfake.New(t)
	srv.RequireLogin("lounge", "s3cret")
	c := Config{Host: srv.Host, Port: srv.Port, Security: SecurityNone, Username: "lounge", Password: "s3cret",
		From: "lounge@example.com", FromName: "The Lounge", BaseURL: "https://chat.example.com"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	err := Send(context.Background(), c, Message{To: "ann@example.com", ToName: "Ann", Subject: "Welcome to the Lounge ✨",
		Text: "Hi Ann,\nhere's a long line that will need soft breaks in quoted-printable because it goes on and on and on for quite a while.\n.\nBye"})
	if err != nil {
		t.Fatal(err)
	}
	got := srv.Messages()
	if len(got) != 1 || got[0].To != "ann@example.com" || got[0].From != "lounge@example.com" || got[0].Auth != "lounge:s3cret" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Subject != "Welcome to the Lounge ✨" || !strings.Contains(got[0].Body, "on and on and on for quite a while.\n.\nBye") {
		t.Fatalf("message %q / %q", got[0].Subject, got[0].Body)
	}
	c.Password = "wrong"
	if err := Send(context.Background(), c, Message{To: "ann@example.com", Subject: "x", Text: "x"}); err == nil || !strings.Contains(err.Error(), "didn't accept the login") {
		t.Fatalf("wrong password: %v", err)
	}
	c.Security = SecuritySTARTTLS
	if err := Send(context.Background(), c, Message{To: "ann@example.com", Subject: "x", Text: "x"}); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("no STARTTLS: %v", err)
	}
	c.Port = 1
	if err := Send(context.Background(), c, Message{To: "ann@example.com", Subject: "x", Text: "x"}); err == nil || !strings.Contains(err.Error(), "can't reach") {
		t.Fatalf("unreachable: %v", err)
	}
}
