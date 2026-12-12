package web

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/qr"
)

// Two-step sign-in, in the browser.
//
// Sign-in with the right password, for someone with two-step on, doesn't
// start a session: it returns a ticket (signed, five minutes, bound to the
// current password) that only buys a try at the second step. The second
// step is a code from an authenticator app, from an email, or a recovery
// code. Each ticket allows mfaTicketTries tries, each person mfaUserTries per
// 15 minutes, so six-digit codes can't be guessed.
//
// Setting it up, turning it off and new recovery codes need the password
// typed in the last 15 minutes (sensitiveMethods): otherwise someone with a
// borrowed session could add their own authenticator and lock the owner out.

const (
	mfaTicketTTL   = 5 * time.Minute
	mfaTicketTries = 5
	mfaUserTries   = 10
	mfaCodeTTL     = 10 * time.Minute
	tokenMFALogin  = "mfa_login"
	tokenMFASetup  = "mfa_setup"
	mfaIssuer      = "Lounge"
)

func init() {
	methods["mfaStatus"] = (*Gateway).mfaStatus
	methods["mfaBeginTOTP"] = (*Gateway).mfaBeginTOTP
	methods["mfaConfirmTOTP"] = (*Gateway).mfaConfirmTOTP
	methods["mfaBeginEmail"] = (*Gateway).mfaBeginEmail
	methods["mfaConfirmEmail"] = (*Gateway).mfaConfirmEmail
	methods["mfaDisable"] = (*Gateway).mfaDisable
	methods["mfaNewRecoveryCodes"] = (*Gateway).mfaNewRecoveryCodes
	methods["adminResetMFA"] = adminMethod((*Gateway).adminResetMFA)
	for _, m := range []string{"mfaBeginTOTP", "mfaBeginEmail", "mfaDisable", "mfaNewRecoveryCodes", "adminResetMFA"} {
		sensitiveMethods[m] = true
	}
}

// ---------------------------------------------------------------- tickets

type mfaTickets struct {
	mu    sync.Mutex
	tries map[string]int // nonce → wrong codes
}

func (t *mfaTickets) fail(nonce string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tries == nil {
		t.tries = map[string]int{}
	}
	if len(t.tries) > 10000 { // tickets last minutes; an old count is no use
		t.tries = map[string]int{}
	}
	t.tries[nonce]++
	return t.tries[nonce]
}

func (t *mfaTickets) used(nonce string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tries[nonce]
}

func (t *mfaTickets) burn(nonce string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tries == nil {
		t.tries = map[string]int{}
	}
	t.tries[nonce] = mfaTicketTries
}

func (g *Gateway) mfaTicket(u *chat.User) string {
	raw := make([]byte, 12)
	rand.Read(raw)
	payload := u.ID + "|" + passMark(u.PasswordHash) + "|" + strconv.FormatInt(time.Now().Add(mfaTicketTTL).Unix(), 36) + "|" + base64.RawURLEncoding.EncodeToString(raw)
	sig := g.sess.sign([]byte("lounge-mfa:" + payload))[:18]
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

var errTicket = errors.New("that sign-in took too long or had too many wrong codes; sign in again")

// readTicket returns the person a ticket is for, while it's valid.
func (g *Gateway) readTicket(ctx context.Context, tok string) (chat.User, string, error) {
	p64, s64, ok := strings.Cut(tok, ".")
	if !ok || len(tok) > 300 {
		return chat.User{}, "", errTicket
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(p64)
	sig, err2 := base64.RawURLEncoding.DecodeString(s64)
	if err1 != nil || err2 != nil || !hmac.Equal(sig, g.sess.sign([]byte("lounge-mfa:" + string(payload)))[:18]) {
		return chat.User{}, "", errTicket
	}
	parts := strings.Split(string(payload), "|")
	if len(parts) != 4 {
		return chat.User{}, "", errTicket
	}
	exp, err := strconv.ParseInt(parts[2], 36, 64)
	if err != nil || time.Now().Unix() > exp || g.mfaTickets.used(parts[3]) >= mfaTicketTries {
		return chat.User{}, "", errTicket
	}
	u, err := g.chat.Store().GetUser(ctx, parts[0])
	if err != nil || !hmac.Equal([]byte(passMark(u.PasswordHash)), []byte(parts[1])) { // password changed since
		return chat.User{}, "", errTicket
	}
	return u, parts[3], nil
}

// mfaChallenge answers a correct password from someone with two-step on.
func (g *Gateway) mfaChallenge(w http.ResponseWriter, u *chat.User, st chat.MFAState) {
	out := map[string]any{"mfa_required": true, "ticket": g.mfaTicket(u), "methods": st.Methods()}
	if st.EmailOn && u.Email != "" {
		out["email_hint"] = maskEmail(u.Email)
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------- the second step

// handleMFASend emails a sign-in code (POST /ui/auth/mfa/send {ticket}).
func (g *Gateway) handleMFASend(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Ticket string `json:"ticket"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	u, _, err := g.readTicket(r.Context(), p.Ticket)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": sentence(err.Error()), "restart": true})
		return
	}
	st, err := g.chat.MFA(r.Context(), u.ID)
	if err != nil || !st.EmailOn || u.Email == "" || !u.EmailVerified {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Email codes aren't on for this account."})
		return
	}
	if g.mfaMails.blocked(u.ID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "That's a lot of codes; use the last one sent, or try again in a few minutes."})
		return
	}
	g.mfaMails.fail(u.ID)
	if err := g.sendCode(r.Context(), &u, tokenMFALogin, "Your Lounge sign-in code",
		"Your code for signing in to the Lounge is:\n\n    %s\n\nIt works once, for 10 minutes. If you didn't just try to sign in, someone knows your password: change it now."); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": sentence(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "email_hint": maskEmail(u.Email)})
}

// handleMFAVerify checks the second step and signs the person in
// (POST /ui/auth/mfa/verify {ticket, method, code}).
func (g *Gateway) handleMFAVerify(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Ticket string `json:"ticket"`
		Method string `json:"method"`
		Code   string `json:"code"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	ctx := r.Context()
	u, nonce, err := g.readTicket(ctx, p.Ticket)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": sentence(err.Error()), "restart": true})
		return
	}
	if g.mfaFails.blocked(u.ID) {
		g.mfaTickets.burn(nonce)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many wrong codes. Wait 15 minutes, then sign in again.", "restart": true})
		return
	}
	ok := false
	switch p.Method {
	case chat.MFATOTP, chat.MFARecovery:
		ok = g.chat.VerifyMFA(ctx, u.ID, p.Method, p.Code) == nil
	case chat.MFAEmail:
		code := strings.ReplaceAll(strings.TrimSpace(p.Code), " ", "")
		st, _ := g.chat.MFA(ctx, u.ID)
		if st.EmailOn && len(code) == 6 {
			_, ok = g.takeToken(ctx, u.ID+":"+code, tokenMFALogin)
		}
	}
	if !ok {
		g.mfaFails.fail(u.ID)
		left := mfaTicketTries - g.mfaTickets.fail(nonce)
		msg := "That code isn't right (or was already used)."
		g.note(r, "", "sign-in", u.ID, false, "wrong two-step code", "how", "password + "+p.Method)
		if left <= 0 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": msg + " Sign in again to try more.", "restart": true})
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": msg, "tries_left": left})
		return
	}
	g.mfaTickets.burn(nonce) // one sign-in per ticket
	g.mfaFails.reset(u.ID)
	if p.Method == chat.MFARecovery {
		st, _ := g.chat.MFA(ctx, u.ID)
		g.notifySecurity(u, "A Lounge recovery code was used",
			fmt.Sprintf("A recovery code was just used to sign in to your Lounge account (%s). You have %d left; make new ones under Your profile → Two-step sign-in.", u.ID, len(st.Recovery)))
	}
	g.note(r, u.ID, "sign-in", "", true, "", "how", "password + "+p.Method)
	g.startSession(w, r, u.ID, u.PasswordHash, time.Now(), "password + "+p.Method)
	writeJSON(w, http.StatusOK, map[string]any{"user": g.decorate(&u)})
}

// sendCode emails a six-digit code, stored hashed with the person's id, and
// replaces any code of the same kind sent before.
func (g *Gateway) sendCode(ctx context.Context, u *chat.User, kind, subject, body string) error {
	c, ok := g.mailConfig(ctx)
	if !ok {
		return errors.New("email isn't set up on this server")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	_ = g.chat.Store().DeleteUserTokens(ctx, kind, u.ID)
	if err := g.chat.Store().SaveToken(ctx, chat.Token{Hash: hashToken(u.ID + ":" + code), Kind: kind, UserID: u.ID, Email: u.Email,
		ExpiresAt: time.Now().Add(mfaCodeTTL), CreatedAt: time.Now()}); err != nil {
		return err
	}
	return g.sendMail(ctx, c, u.Email, u.Label(), subject, fmt.Sprintf("Hi %s,\n\n"+body+"%s", u.Label(), code, signature))
}

// notifySecurity tells someone at their confirmed address about a change to
// how they sign in.
func (g *Gateway) notifySecurity(u chat.User, subject, text string) {
	if u.Email == "" || !u.EmailVerified {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if c, ok := g.mailConfig(ctx); ok {
			_ = g.sendMail(ctx, c, u.Email, u.Label(), subject, fmt.Sprintf("Hi %s,\n\n%s\n\nIf this wasn't you, change your password and tell an admin.%s", u.Label(), text, signature))
		}
	}()
}

// ---------------------------------------------------------------- your settings

func (g *Gateway) mfaStatus(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	st, err := g.chat.MFA(ctx, me.ID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	_, mailReady := g.mailConfig(ctx)
	return map[string]any{
		"available":      g.chat.FeatureOn(chat.FeatureMFA),
		"totp":           st.TOTPOn,
		"email":          st.EmailOn,
		"recovery_left":  len(st.Recovery),
		"email_ready":    mailReady && me.Email != "" && me.EmailVerified,
		"mail_ready":     mailReady,
		"email_address":  me.Email,
		"email_verified": me.EmailVerified,
	}, nil
}

func (g *Gateway) mfaAllowed() *mcp.Error {
	if !g.chat.FeatureOn(chat.FeatureMFA) {
		return forbidden("Two-step sign-in is turned off on this server.")
	}
	return nil
}

// mfaBeginTOTP makes a secret and the QR code for an authenticator app.
func (g *Gateway) mfaBeginTOTP(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if e := g.mfaAllowed(); e != nil {
		return nil, e
	}
	secret, err := g.chat.BeginTOTP(ctx, me.ID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	uri := chat.TOTPURI(mfaIssuer, me.ID, secret)
	code, err := qr.Encode(uri)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return map[string]any{"secret": secret, "uri": uri, "account": me.ID, "issuer": mfaIssuer, "qr": code.Rows()}, nil
}

func (g *Gateway) mfaConfirmTOTP(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Code string `json:"code"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if g.mfaFails.blocked(me.ID) {
		return nil, badParams("Too many wrong codes. Wait 15 minutes and try again.")
	}
	codes, err := g.chat.ConfirmTOTP(ctx, me.ID, p.Code)
	if err != nil {
		g.mfaFails.fail(me.ID)
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, badParams(sentence(ie.Msg) + ".")
		}
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	g.log.Printf("web: %s turned on two-step sign-in with an authenticator app", me.ID)
	g.notifySecurity(*me, "Two-step sign-in is on", "An authenticator app was added to your Lounge account ("+me.ID+"). Signing in now also asks for its code.")
	return map[string]any{"totp": true, "recovery_codes": codes}, nil
}

// mfaBeginEmail sends a code to the person's confirmed address, to prove it
// gets there before sign-ins depend on it.
func (g *Gateway) mfaBeginEmail(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if e := g.mfaAllowed(); e != nil {
		return nil, e
	}
	if me.Email == "" || !me.EmailVerified {
		return nil, badParams("Confirm an email address first (Your profile → Email).")
	}
	if g.mfaMails.blocked(me.ID) {
		return nil, badParams("That's a lot of codes; try again in a few minutes.")
	}
	g.mfaMails.fail(me.ID)
	if err := g.sendCode(ctx, me, tokenMFASetup, "Your Lounge code",
		"To turn on sign-in codes by email, enter this code in the Lounge:\n\n    %s\n\nIt works for 10 minutes."); err != nil {
		return nil, badParams(sentence(err.Error()) + ".")
	}
	return map[string]any{"sent": true, "email_hint": maskEmail(me.Email)}, nil
}

func (g *Gateway) mfaConfirmEmail(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Code string `json:"code"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if g.mfaFails.blocked(me.ID) {
		return nil, badParams("Too many wrong codes. Wait 15 minutes and try again.")
	}
	code := strings.ReplaceAll(strings.TrimSpace(p.Code), " ", "")
	if _, ok := g.takeToken(ctx, me.ID+":"+code, tokenMFASetup); len(code) != 6 || !ok {
		g.mfaFails.fail(me.ID)
		return nil, badParams("That code isn't right, or it expired. Send a new one.")
	}
	codes, err := g.chat.EnableEmailMFA(ctx, me.ID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	g.log.Printf("web: %s turned on two-step sign-in by email", me.ID)
	g.notifySecurity(*me, "Two-step sign-in is on", "Sign-in codes by email were turned on for your Lounge account ("+me.ID+").")
	return map[string]any{"email": true, "recovery_codes": codes}, nil
}

func (g *Gateway) mfaDisable(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Method string `json:"method"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Method != chat.MFATOTP && p.Method != chat.MFAEmail {
		return nil, badParams("Say which method to turn off.")
	}
	if err := g.chat.DisableMFA(ctx, me.ID, p.Method); err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	what := map[string]string{chat.MFATOTP: "The authenticator app was removed from", chat.MFAEmail: "Sign-in codes by email were turned off for"}[p.Method]
	g.log.Printf("web: %s turned off two-step method %s", me.ID, p.Method)
	g.notifySecurity(*me, "Two-step sign-in changed", what+" your Lounge account ("+me.ID+").")
	return g.mfaStatus(ctx, me, nil)
}

func (g *Gateway) mfaNewRecoveryCodes(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	codes, err := g.chat.NewRecoveryCodesFor(ctx, me.ID)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			return nil, badParams(sentence(ie.Msg) + ".")
		}
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	g.notifySecurity(*me, "New Lounge recovery codes", "New recovery codes were made for your Lounge account ("+me.ID+"); the old ones no longer work.")
	return map[string]any{"recovery_codes": codes}, nil
}

// adminResetMFA turns someone's two-step sign-in off (a lost phone) and
// signs them out everywhere.
func (g *Gateway) adminResetMFA(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	_, u, e := g.target(ctx, raw)
	if e != nil {
		return nil, e
	}
	if err := g.chat.DisableMFA(ctx, u.ID, ""); err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	_ = g.chat.EndSessions(ctx, u.ID)
	g.log.Printf("web: %s turned off two-step sign-in for %s", me.ID, u.ID)
	g.notifySecurity(u, "Two-step sign-in was turned off", "An admin ("+me.Label()+") turned off two-step sign-in for your Lounge account ("+u.ID+") and signed you out everywhere. Sign in with your password, and set it up again under Your profile.")
	return map[string]any{"id": u.ID, "mfa": false}, nil
}
