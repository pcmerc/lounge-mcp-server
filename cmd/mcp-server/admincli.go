package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"mcpserver/internal/chat"
	"mcpserver/internal/memory"
	"mcpserver/internal/web"
)

// Account recovery from the server's own machine, for when nobody can sign
// in as an admin (a forgotten password, a lost authenticator):
//
//	mcp-server reset-password -memory-dsn "$DSN" ann
//
// Whoever can run this already holds the database password, so it needs no
// other proof. It works on the database directly; the server can keep running.
func resetPasswordMain(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dsn := fs.String("memory-dsn", os.Getenv("MCP_MEMORY_DSN"), "MySQL DSN the server uses (or $MCP_MEMORY_DSN)")
	fromStdin := fs.Bool("password-stdin", false, "read the new password from standard input instead of making one up")
	offMFA := fs.Bool("turn-off-two-step", false, "also turn off two-step sign-in for the account (lost phone or email)")
	keyFile := fs.String("secret-key-file", "lounge-secret-key", "the server's secret key file, when $MCP_SECRET_KEY isn't set (to read two-step settings)")
	list := fs.Bool("list", false, "list the accounts and exit")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mcp-server reset-password [flags] USERNAME\n\nSets a new password for a Lounge account and signs it out everywhere.\nBy default a random password is made and printed once.\n\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !*list && fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	if *dsn == "" {
		fmt.Fprintln(stderr, "reset-password: give -memory-dsn (or set MCP_MEMORY_DSN) as the server uses it. Without a database, accounts live only in the running server and end when it stops.")
		return 2
	}
	ctx := context.Background()
	m, err := memory.NewMySQL(ctx, *dsn, memory.MySQLOptions{})
	if err != nil {
		fmt.Fprintln(stderr, "reset-password:", err)
		return 1
	}
	defer m.Close()
	store, err := chat.NewMySQLStore(ctx, m.DB(), memory.HashEmbedder{}, false)
	if err != nil {
		fmt.Fprintln(stderr, "reset-password:", err)
		return 1
	}
	svc := chat.NewService(store, nil, nil, nil, log.New(io.Discard, "", 0))
	key := os.Getenv("MCP_SECRET_KEY")
	if key == "" {
		key, _ = loadKey(*keyFile)
	}
	if key != "" {
		_ = svc.SetSecretKey([]byte(key))
	}
	if *list {
		users, err := store.ListUsers(ctx, 10000)
		if err != nil {
			fmt.Fprintln(stderr, "reset-password:", err)
			return 1
		}
		for _, u := range users {
			fmt.Fprintf(stdout, "%-24s %s\n", u.ID, u.DisplayName)
		}
		return 0
	}

	pw := ""
	if *fromStdin {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			fmt.Fprintln(stderr, "reset-password:", err)
			return 1
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	res, err := resetPassword(ctx, svc, fs.Arg(0), pw, *offMFA, key != "")
	if err != nil {
		fmt.Fprintln(stderr, "reset-password:", err)
		return 1
	}
	fmt.Fprintf(stdout, "New password set for %s; they're signed out everywhere, and their API tokens are revoked.\n", res.user)
	if res.generated != "" {
		fmt.Fprintf(stdout, "\n    %s\n\nIt isn't shown again. Sign in with it, then pick your own under Your profile → Change password.\n", res.generated)
	}
	switch {
	case res.mfaOff:
		fmt.Fprintln(stdout, "Two-step sign-in is off for this account; set it up again under Your profile.")
	case res.mfaOn:
		fmt.Fprintln(stdout, "Two-step sign-in is still on: you'll need your code too. Add -turn-off-two-step if you can't get one.")
	}
	fmt.Fprintln(stdout, "If sign-in says there were too many attempts, wait 15 minutes or restart the server.")
	return 0
}

type resetResult struct {
	user, generated string
	mfaOn, mfaOff   bool
}

// resetPassword sets the password (making one when pw is empty), ends the
// account's sessions, and optionally turns two-step sign-in off.
func resetPassword(ctx context.Context, svc *chat.Service, id, pw string, offMFA, canReadMFA bool) (resetResult, error) {
	id = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(id), "@"))
	u, err := svc.Store().GetUser(ctx, id)
	if err != nil {
		return resetResult{}, fmt.Errorf("no account %q (try -list): %w", id, err)
	}
	res := resetResult{user: u.ID}
	if pw == "" {
		pw = generatePassword()
		res.generated = pw
	}
	if len(pw) < 8 || len(pw) > 200 {
		return resetResult{}, errors.New("passwords need 8 to 200 characters")
	}
	hash, err := web.HashPassword(pw)
	if err != nil {
		return resetResult{}, err
	}
	if err := svc.Store().SetUserPassword(ctx, u.ID, hash); err != nil {
		return resetResult{}, err
	}
	_ = svc.EndSessions(ctx, u.ID) // the new password ends them anyway; this also revokes their API tokens
	if offMFA {
		if err := svc.SaveMFA(ctx, u.ID, chat.MFAState{}); err != nil {
			return res, fmt.Errorf("password set, but turning off two-step sign-in failed: %w", err)
		}
		res.mfaOff = true
	} else if canReadMFA {
		if st, err := svc.MFA(ctx, u.ID); err == nil {
			res.mfaOn = st.On()
		}
	}
	return res, nil
}

// generatePassword makes a random 20-character password (about 100 bits).
func generatePassword() string {
	b := make([]byte, 13)
	rand.Read(b)
	s := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))[:20]
	return s[:5] + "-" + s[5:10] + "-" + s[10:15] + "-" + s[15:]
}
