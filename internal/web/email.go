package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mail"
	"mcpserver/internal/mcp"
)

// Email: an SMTP server set by admins, used for
//   - confirming people's email addresses (a link sent to the address),
//   - invitations (a link that creates an account, even with sign-ups closed),
//   - "Forgot password?" (a link that sets a new password; only to a
//     confirmed address), and
//   - a note when a password changes.
//
// Links carry a random token after # (so it never reaches server logs or
// other sites); only its SHA-256 is stored, and each works once. Links are
// built from the Lounge address in the email settings, never from the
// request, whose Host header anyone can forge.

const (
	tokenVerify = "verify"
	tokenInvite = "invite"
	tokenReset  = "reset"

	settingSMTP = "smtp"
	codeVerify  = -32004 // the person must confirm their email first
)

var tokenTTL = map[string]time.Duration{tokenVerify: 72 * time.Hour, tokenInvite: 7 * 24 * time.Hour, tokenReset: time.Hour}

func init() {
	for name, fn := range map[string]method{
		"adminMailSettings":     (*Gateway).adminMailSettings,
		"adminSaveMailSettings": (*Gateway).adminSaveMailSettings,
		"adminTestMail":         (*Gateway).adminTestMail,
		"adminInvite":           (*Gateway).adminInvite,
		"adminSetEmail":         (*Gateway).adminSetEmail,
	} {
		methods[name] = adminMethod(fn)
	}
	methods["myEmail"] = (*Gateway).myEmail
	methods["setMyEmail"] = (*Gateway).setMyEmail
	methods["resendVerification"] = (*Gateway).resendVerification
}

// verifyAllowed are the methods someone who still has to confirm their email may use.
var verifyAllowed = map[string]bool{"myEmail": true, "setMyEmail": true, "resendVerification": true}

// needsVerify: the server requires a confirmed email and this person hasn't one.
func (g *Gateway) needsVerify(u *chat.User) bool {
	return !u.IsAdmin && !u.EmailVerified && g.chat.FeatureOn(chat.FeatureVerifyEmail)
}

func verifyError() *mcp.Error {
	return mcp.NewError(codeVerify, "Confirm your email address first: open the link we sent you.")
}

// ---------------------------------------------------------------- settings

func (g *Gateway) mailConfig(ctx context.Context) (mail.Config, bool) {
	vals, err := g.chat.Store().Settings(ctx)
	if err != nil || vals[settingSMTP] == "" {
		return mail.Config{}, false
	}
	var c mail.Config
	if json.Unmarshal([]byte(vals[settingSMTP]), &c) != nil || c.Validate() != nil {
		return mail.Config{}, false
	}
	return c, true
}

func (g *Gateway) adminMailSettings(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	c, ok := g.mailConfig(ctx)
	if !ok {
		return map[string]any{"configured": false}, nil
	}
	return map[string]any{"configured": true, "settings": c.Redacted()}, nil
}

// readMailConfig decodes settings from the admin screen, keeping the saved
// password when none is given.
func (g *Gateway) readMailConfig(ctx context.Context, raw json.RawMessage) (mail.Config, *mcp.Error) {
	var c mail.Config
	if e := decode(raw, &c); e != nil {
		return c, e
	}
	if err := c.Validate(); err != nil {
		return c, badParams(sentence(err.Error()))
	}
	if c.Password == "" && c.Username != "" {
		if old, ok := g.mailConfig(ctx); ok && old.Username == c.Username && strings.EqualFold(old.Host, c.Host) && old.Port == c.Port {
			c.Password = old.Password
		}
	}
	return c, nil
}

func (g *Gateway) adminSaveMailSettings(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Clear bool `json:"clear"`
	}
	_ = json.Unmarshal(raw, &p)
	if p.Clear {
		if g.chat.FeatureOn(chat.FeatureVerifyEmail) {
			return nil, badParams("Turn off \"Require a verified email\" in Settings first.")
		}
		if err := g.chat.Store().SetSetting(ctx, settingSMTP, ""); err != nil {
			return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
		}
		return map[string]any{"configured": false}, nil
	}
	c, e := g.readMailConfig(ctx, raw)
	if e != nil {
		return nil, e
	}
	b, _ := json.Marshal(c)
	if err := g.chat.Store().SetSetting(ctx, settingSMTP, string(b)); err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	g.log.Printf("web: %s saved email settings (%s:%d)", me.ID, c.Host, c.Port)
	return map[string]any{"configured": true, "settings": c.Redacted()}, nil
}

// adminTestMail sends a test message with the settings on screen (saved or not).
func (g *Gateway) adminTestMail(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		To string `json:"to"`
	}
	_ = json.Unmarshal(raw, &p)
	c, e := g.readMailConfig(ctx, raw)
	if e != nil {
		return nil, e
	}
	to, ok := mail.ValidAddress(p.To)
	if !ok {
		return nil, badParams("Enter the address to send the test to.")
	}
	if g.testCopy {
		return map[string]any{"ok": false, "error": errTestCopy.Error()}, nil
	}
	err := mail.Send(ctx, c, mail.Message{To: to, ToName: me.Label(), Subject: "Test message from the Lounge",
		Text: "This is a test message from the Lounge at " + c.BaseURL + ".\n\nIf you're reading it, email works: invitations, email confirmations and password resets can be sent.\n"})
	if err != nil {
		return map[string]any{"ok": false, "error": sentence(err.Error())}, nil
	}
	return map[string]any{"ok": true}, nil
}

// ---------------------------------------------------------------- tokens and messages

func newToken() (raw, hash string) {
	b := make([]byte, 32)
	rand.Read(b)
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashToken(raw)
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// issueToken saves a token and returns the link for it.
func (g *Gateway) issueToken(ctx context.Context, c mail.Config, t chat.Token) (string, error) {
	raw, hash := newToken()
	t.Hash = hash
	if t.ExpiresAt.IsZero() {
		t.ExpiresAt = time.Now().Add(tokenTTL[t.Kind])
	}
	if err := g.chat.Store().SaveToken(ctx, t); err != nil {
		return "", err
	}
	return c.BaseURL + "/#" + t.Kind + "=" + raw, nil
}

// takeToken uses up a token: it works once.
func (g *Gateway) takeToken(ctx context.Context, raw, kind string) (chat.Token, bool) {
	if raw == "" || len(raw) > 100 {
		return chat.Token{}, false
	}
	t, err := g.chat.Store().GetToken(ctx, hashToken(raw))
	if err != nil || t.Kind != kind {
		return chat.Token{}, false
	}
	if g.chat.Store().DeleteToken(ctx, t.Hash) != nil {
		return chat.Token{}, false // used a moment ago
	}
	return t, true
}

func (g *Gateway) sendMail(ctx context.Context, c mail.Config, to, name, subject, text string) error {
	if g.testCopy {
		g.log.Printf("web: test copy: not emailing %s (%s)", maskEmail(to), subject)
		return errTestCopy
	}
	err := mail.Send(ctx, c, mail.Message{To: to, ToName: name, Subject: subject, Text: text})
	if err != nil {
		g.log.Printf("web: email to %s (%s): %v", maskEmail(to), subject, err)
	}
	return err
}

func maskEmail(s string) string {
	at := strings.LastIndexByte(s, '@')
	if at < 1 {
		return "?"
	}
	return s[:1] + "…" + s[at:]
}

const signature = "\n\n— The Lounge\n"

// sendVerification emails a confirmation link to a person's (unconfirmed) address.
func (g *Gateway) sendVerification(ctx context.Context, u *chat.User) error {
	c, ok := g.mailConfig(ctx)
	if !ok {
		return errors.New("email isn't set up on this server yet; ask an admin")
	}
	if u.Email == "" {
		return errors.New("add an email address first")
	}
	_ = g.chat.Store().DeleteUserTokens(ctx, tokenVerify, u.ID) // only the newest link works
	link, err := g.issueToken(ctx, c, chat.Token{Kind: tokenVerify, UserID: u.ID, Email: u.Email})
	if err != nil {
		return err
	}
	return g.sendMail(ctx, c, u.Email, u.Label(), "Confirm your email for the Lounge",
		fmt.Sprintf("Hi %s,\n\nPlease confirm that this is your email address for the Lounge (username: %s) by opening this link:\n\n%s\n\nThe link works once, for 3 days. If you didn't ask for this, you can ignore this message.%s",
			u.Label(), u.ID, link, signature))
}

// notifyPasswordChanged tells someone, at their confirmed address, that their password changed.
func (g *Gateway) notifyPasswordChanged(u chat.User, how string, tokens int) {
	if u.Email == "" || !u.EmailVerified {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		c, ok := g.mailConfig(ctx)
		if !ok {
			return
		}
		revoked := ""
		switch {
		case tokens == 1:
			revoked = " Your API token was revoked: make a new one under Your profile → API access if you still need it."
		case tokens > 1:
			revoked = fmt.Sprintf(" Your %d API tokens were revoked: make new ones under Your profile → API access if you still need them.", tokens)
		}
		_ = g.sendMail(ctx, c, u.Email, u.Label(), "Your Lounge password was changed",
			fmt.Sprintf("Hi %s,\n\nThe password for your Lounge account (%s) was just changed %s. You've been signed out everywhere else.%s\n\nIf this wasn't you, use \"Forgot password?\" on the sign-in page at %s, or ask an admin.%s",
				u.Label(), u.ID, how, revoked, c.BaseURL, signature))
	}()
}

// ---------------------------------------------------------------- your own email

func (g *Gateway) myEmail(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	_, ready := g.mailConfig(ctx)
	return map[string]any{"email": me.Email, "verified": me.EmailVerified, "mail_ready": ready,
		"required": g.chat.FeatureOn(chat.FeatureVerifyEmail) && !me.IsAdmin}, nil
}

// setMyEmail changes your address (it then needs confirming) and sends the link.
func (g *Gateway) setMyEmail(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Email    string `json:"email"`
		Password string `json:"password"` // the current one: a borrowed session can't move the account (audit M5)
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	email := ""
	if strings.TrimSpace(p.Email) != "" {
		var ok bool
		if email, ok = mail.ValidAddress(p.Email); !ok {
			return nil, badParams("That doesn't look like an email address.")
		}
	} else if g.chat.FeatureOn(chat.FeatureVerifyEmail) && !me.IsAdmin {
		return nil, badParams("This server needs an email address for every account.")
	}
	if strings.EqualFold(email, me.Email) {
		return g.myEmail(ctx, me, nil)
	}
	if g.limiter.blocked("pw:" + me.ID) {
		return nil, badParams("Too many wrong passwords. Try again in 15 minutes.")
	}
	if me.PasswordHash == "" || !checkPassword(p.Password, me.PasswordHash) {
		g.limiter.fail("pw:" + me.ID)
		return nil, mcp.NewError(codeForbidden, "Enter your current password to change your email address.")
	}
	if g.mails.blocked(me.ID) {
		return nil, badParams("That's a lot of email changes for one hour; try again later.")
	}
	g.mails.fail(me.ID)
	old, oldVerified := me.Email, me.EmailVerified
	if e := g.setEmail(ctx, me.ID, email, false); e != nil {
		return nil, e
	}
	if old != "" && oldVerified { // tell the address it moved away from
		g.notifyEmailChanged(*me, old, email)
	}
	me.Email, me.EmailVerified = email, false
	sent := false
	if email != "" {
		sent = g.sendVerification(ctx, me) == nil
	}
	res, _ := g.myEmail(ctx, me, nil)
	res.(map[string]any)["sent"] = sent
	return res, nil
}

// setEmail gives an account an address. Only confirmed addresses are
// protected: an unconfirmed one held by another account moves to this one,
// so nobody can block someone's address by typing it first (audit L3).
func (g *Gateway) setEmail(ctx context.Context, id, email string, verified bool) *mcp.Error {
	err := g.chat.Store().SetUserEmail(ctx, id, email, verified)
	if errors.Is(err, chat.ErrExists) && email != "" {
		if other, oerr := g.chat.Store().UserByEmail(ctx, email); oerr == nil && other.ID != id && !other.EmailVerified {
			if cerr := g.chat.Store().SetUserEmail(ctx, other.ID, "", false); cerr == nil {
				g.log.Printf("web: unconfirmed address moved from %s to %s", other.ID, id)
				err = g.chat.Store().SetUserEmail(ctx, id, email, verified)
			}
		}
	}
	switch {
	case errors.Is(err, chat.ErrExists):
		return badParams("That email address can't be used. If it's yours, sign in to that account or reset its password.")
	case err != nil:
		return mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return nil
}

// emailTaken: a confirmed account already has this address.
func (g *Gateway) emailTaken(ctx context.Context, email string) bool {
	u, err := g.chat.Store().UserByEmail(ctx, email)
	return err == nil && u.EmailVerified
}

func (g *Gateway) resendVerification(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if me.EmailVerified {
		return map[string]any{"verified": true}, nil
	}
	if g.mails.blocked(me.ID) {
		return nil, badParams("That's a lot of emails for one hour; try again later.")
	}
	g.mails.fail(me.ID)
	if err := g.sendVerification(ctx, me); err != nil {
		return nil, badParams(sentence(err.Error()))
	}
	return map[string]any{"sent": true}, nil
}

// handleVerify confirms an address from the emailed link. No sign-in needed:
// the link itself is the proof.
func (g *Gateway) handleVerify(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	t, ok := g.takeToken(r.Context(), p.Token, tokenVerify)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That link has expired or was already used. Sign in and ask for a new one under Your profile."})
		return
	}
	u, err := g.chat.Store().GetUser(r.Context(), t.UserID)
	if err != nil || !strings.EqualFold(u.Email, t.Email) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That link is for an email address the account no longer uses."})
		return
	}
	if err := g.chat.Store().SetUserEmail(r.Context(), u.ID, u.Email, true); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't confirm the address; try the link again."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "email": u.Email})
}

// ---------------------------------------------------------------- forgot password

// handleForgot sends a reset link to an account's confirmed address. The
// answer is the same whether or not the account exists.
func (g *Gateway) handleForgot(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Login string `json:"login"` // username or email
	}
	if !readJSON(w, r, &p) {
		return
	}
	c, ok := g.mailConfig(r.Context())
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Password reset by email isn't set up on this server. Ask an admin to set a new password."})
		return
	}
	login := strings.ToLower(strings.TrimSpace(p.Login))
	ip := g.limitKey(r)
	if login == "" || g.resets.blocked("ip:"+ip) || g.resets.blocked("login:"+login) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many reset requests. Try again later."})
		return
	}
	g.resets.fail("ip:" + ip)
	g.resets.fail("login:" + login)
	done := map[string]any{"ok": true, "message": "If that account has a confirmed email address, a link to set a new password is on its way. It works for an hour."}
	u, err := g.chat.Store().GetUser(r.Context(), login)
	if err != nil && strings.Contains(login, "@") {
		u, err = g.chat.Store().UserByEmail(r.Context(), login)
	}
	if err != nil || u.Email == "" || !u.EmailVerified || g.ssoBlocks(&u) { // (with SSO required, only admins have passwords to reset)
		writeJSON(w, http.StatusOK, done)
		return
	}
	_ = g.chat.Store().DeleteUserTokens(r.Context(), tokenReset, u.ID)
	link, err := g.issueToken(r.Context(), c, chat.Token{Kind: tokenReset, UserID: u.ID, Email: u.Email})
	if err == nil {
		go func() { // don't let the timing tell whether the account exists
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			_ = g.sendMail(ctx, c, u.Email, u.Label(), "Set a new Lounge password",
				fmt.Sprintf("Hi %s,\n\nSomeone (hopefully you) asked to reset the password for your Lounge account (%s). To choose a new one, open:\n\n%s\n\nThe link works once, for one hour. If you didn't ask, ignore this message; your password stays as it is.%s",
					u.Label(), u.ID, link, signature))
		}()
	}
	writeJSON(w, http.StatusOK, done)
}

// handleReset sets a new password from an emailed link and signs the person in.
func (g *Gateway) handleReset(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	if len(p.Password) < 8 || len(p.Password) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Passwords need at least 8 characters."})
		return
	}
	t, ok := g.takeToken(r.Context(), p.Token, tokenReset)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That link has expired or was already used. Ask for a new one with \"Forgot password?\"."})
		return
	}
	u, err := g.chat.Store().GetUser(r.Context(), t.UserID)
	if err != nil || !strings.EqualFold(u.Email, t.Email) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That link no longer matches the account's email address."})
		return
	}
	if g.ssoBlocks(&u) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": ssoRequiredMsg})
		return
	}
	hash, err := hashPassword(p.Password)
	if err == nil {
		err = g.chat.Store().SetUserPassword(r.Context(), u.ID, hash)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't set the password."})
		return
	}
	g.limiter.resetPrefix(u.ID + "|")
	g.userGuard.reset(u.ID)
	u.PasswordHash = hash
	g.notifyPasswordChanged(u, "with a reset link", g.revokeTokensFor(r.Context(), u.ID, "password reset by email"))
	// With two-step sign-in on, a reset link proves the email, not the
	// second step: sign in normally with the new password.
	if st, err := g.chat.MFA(r.Context(), u.ID); err != nil || st.On() {
		writeJSON(w, http.StatusOK, map[string]any{"password_set": true, "sign_in": true})
		return
	}
	g.note(r, u.ID, "password-reset", "", true, "", "how", "email link")
	g.startSession(w, r, u.ID, hash, time.Now(), "reset link")
	writeJSON(w, http.StatusOK, map[string]any{"user": g.decorate(&u)})
}

// ---------------------------------------------------------------- invitations

type inviteData struct {
	DisplayName string `json:"display_name,omitempty"`
	Admin       bool   `json:"admin,omitempty"`
}

// adminInvite creates an invitation link and emails it if email is set up.
func (g *Gateway) adminInvite(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Admin       bool   `json:"admin"`
		Send        bool   `json:"send"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	email, ok := mail.ValidAddress(p.Email)
	if !ok {
		return nil, badParams("Enter the email address to invite.")
	}
	if g.emailTaken(ctx, email) {
		return nil, badParams("Someone already has an account with that email address.")
	}
	c, configured := g.mailConfig(ctx)
	if !configured {
		return nil, badParams("Set up email first (Admin → Email): invitation links need the Lounge's address.")
	}
	data, _ := json.Marshal(inviteData{DisplayName: strings.TrimSpace(p.DisplayName), Admin: p.Admin})
	ttl := tokenTTL[tokenInvite]
	if p.Admin {
		ttl = 24 * time.Hour // a link that makes an admin: short-lived (audit L10)
	}
	link, err := g.issueToken(ctx, c, chat.Token{Kind: tokenInvite, Email: email, Data: string(data), CreatedBy: me.ID, ExpiresAt: time.Now().Add(ttl)})
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	out := map[string]any{"link": link, "email": email, "sent": false, "expires_in_hours": int(ttl.Hours())}
	if p.Send {
		name := strings.TrimSpace(p.DisplayName)
		greet := "Hi"
		if name != "" {
			greet = "Hi " + name
		}
		err := g.sendMail(ctx, c, email, name, me.Label()+" invited you to the Lounge",
			fmt.Sprintf("%s,\n\n%s invited you to the Lounge, a place for rooms and conversations with people and bots. To create your account, open:\n\n%s\n\nThe link works once, for %s.%s",
				greet, me.Label(), link, map[bool]string{true: "24 hours", false: "7 days"}[p.Admin], signature))
		if err != nil {
			out["error"] = "The invitation was created, but the email couldn't be sent: " + err.Error()
		} else {
			out["sent"] = true
		}
	}
	g.log.Printf("web: %s invited %s", me.ID, maskEmail(email))
	return out, nil
}

// handleInviteInfo shows an invitation before it's accepted (it isn't used up).
func (g *Gateway) handleInviteInfo(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	t, err := g.chat.Store().GetToken(r.Context(), hashToken(p.Token))
	if err != nil || t.Kind != tokenInvite || len(p.Token) > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That invitation has expired or was already used. Ask for a new one."})
		return
	}
	var d inviteData
	_ = json.Unmarshal([]byte(t.Data), &d)
	writeJSON(w, http.StatusOK, map[string]any{"email": t.Email, "display_name": d.DisplayName, "expires_at": t.ExpiresAt})
}

// handleAcceptInvite creates the account from an invitation (sign-ups may be
// closed) with its email already confirmed, and signs the person in.
func (g *Gateway) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Token string `json:"token"`
		credentials
	}
	if !readJSON(w, r, &p) {
		return
	}
	t, ok := g.takeToken(r.Context(), p.Token, tokenInvite)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That invitation has expired or was already used. Ask for a new one."})
		return
	}
	var d inviteData
	_ = json.Unmarshal([]byte(t.Data), &d)
	if g.chat.SSORequired() && !d.Admin {
		_ = g.chat.Store().SaveToken(r.Context(), t)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": ssoRequiredMsg})
		return
	}
	var u chat.User
	status, msg := http.StatusConflict, ""
	if g.emailTaken(r.Context(), t.Email) {
		msg = "Someone already has an account with this invitation's email address."
	} else {
		p.credentials.Email = "" // the invitation's address is used, already confirmed
		u, status, msg = g.createAccount(r.Context(), p.credentials, d.Admin)
	}
	if msg == "" {
		if e := g.setEmail(r.Context(), u.ID, t.Email, true); e != nil {
			g.log.Printf("web: invited account %s: setting email: %s", u.ID, e.Message) // rare race; they can add it in their profile
		}
	}
	if msg != "" {
		_ = g.chat.Store().SaveToken(r.Context(), t) // give the invitation back, so they can fix the form
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	u.Email, u.EmailVerified = t.Email, true
	g.note(r, u.ID, "account-created", "", true, "", "how", "invitation")
	g.startSession(w, r, u.ID, u.PasswordHash, time.Now(), "invitation")
	writeJSON(w, http.StatusOK, map[string]any{"user": g.decorate(&u)})
}

// adminSetEmail sets or clears someone's address; with send, a confirmation link goes to it.
func (g *Gateway) adminSetEmail(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	_, u, e := g.target(ctx, raw)
	if e != nil {
		return nil, e
	}
	var p struct {
		Email    string `json:"email"`
		Verified bool   `json:"verified"`
		Send     bool   `json:"send"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	email := ""
	if strings.TrimSpace(p.Email) != "" {
		var ok bool
		if email, ok = mail.ValidAddress(p.Email); !ok {
			return nil, badParams("That doesn't look like an email address.")
		}
	}
	if e := g.setEmail(ctx, u.ID, email, p.Verified); e != nil {
		return nil, e
	}
	u.Email, u.EmailVerified = email, p.Verified && email != ""
	out := map[string]any{"id": u.ID, "email": u.Email, "email_verified": u.EmailVerified, "sent": false}
	if p.Send && email != "" && !u.EmailVerified {
		if err := g.sendVerification(ctx, &u); err != nil {
			out["error"] = sentence(err.Error())
		} else {
			out["sent"] = true
		}
	}
	g.log.Printf("web: %s set the email for %s (verified=%v)", me.ID, u.ID, u.EmailVerified)
	return out, nil
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// KnownHosts are names this Lounge is reached by that an admin configured
// here (the address in email links), for the server's host check.
func (g *Gateway) KnownHosts() []string {
	raw := g.chat.CachedSetting(settingSMTP)
	if raw == "" {
		return nil
	}
	var c mail.Config
	if json.Unmarshal([]byte(raw), &c) != nil {
		return nil
	}
	if u, err := url.Parse(c.BaseURL); err == nil && u.Host != "" {
		return []string{u.Host}
	}
	return nil
}

// notifyEmailChanged tells someone's previous confirmed address that the
// account's email changed, in case it wasn't them.
func (g *Gateway) notifyEmailChanged(u chat.User, old, now string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		c, ok := g.mailConfig(ctx)
		if !ok {
			return
		}
		to := "removed"
		if now != "" {
			to = "changed to " + maskEmail(now)
		}
		_ = g.sendMail(ctx, c, old, u.Label(), "Your Lounge email address was changed",
			fmt.Sprintf("Hi %s,\n\nThe email address for your Lounge account (%s) was just %s. Messages about the account no longer come here.\n\nIf this wasn't you, change your password at %s and ask an admin to set your email back.%s",
				u.Label(), u.ID, to, c.BaseURL, signature))
	}()
}
