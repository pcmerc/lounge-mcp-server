package web

// Passkeys in the browser: adding them (Your profile → Passkeys), signing in
// with one instead of a password, and confirming it's you with one instead
// of typing the password again.
//
// A passkey is two factors in one (the device, and the PIN, fingerprint or
// face that unlocks it), so signing in with one skips two-step sign-in. The
// server insists the device checked the person (the UV flag).
//
// Challenges are random, kept here for 5 minutes, and work once. Each is
// tied to what it's for (sign-in, confirming, adding), to the site's
// address, and (for adding and confirming) to the person.
//
// Passkeys belong to a host name (the "RP id"): they work at the address
// they were made on, and need HTTPS (or localhost). Browsers don't allow them
// on IP addresses. -passkey-origin fixes the address when the Lounge is
// reached under several names or behind a proxy that rewrites Host.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

const (
	passkeyTTL      = 5 * time.Minute
	pkLogin         = "login"
	pkConfirm       = "confirm"
	pkRegister      = "register"
	maxPkChallenges = 20000
)

func init() {
	methods["passkeyStatus"] = (*Gateway).passkeyStatus
	methods["passkeyRename"] = (*Gateway).passkeyRename
	methods["passkeyRemove"] = (*Gateway).passkeyRemove
	methods["adminRemovePasskeys"] = adminMethod((*Gateway).adminRemovePasskeys)
	sensitiveMethods["passkeyRemove"] = true
	sensitiveMethods["adminRemovePasskeys"] = true
}

// ---------------------------------------------------------------- challenges

type pkChallenge struct {
	purpose, userID, handle, rpID, origin string
	exp                                   time.Time
}

type passkeyChallenges struct {
	mu sync.Mutex
	m  map[string]pkChallenge
}

func (p *passkeyChallenges) issue(c pkChallenge) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := b64u.EncodeToString(b)
	c.exp = time.Now().Add(passkeyTTL)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]pkChallenge{}
	}
	if len(p.m) >= maxPkChallenges {
		now := time.Now()
		for k, v := range p.m {
			if now.After(v.exp) {
				delete(p.m, k)
			}
		}
		if len(p.m) >= maxPkChallenges {
			return "", errors.New("too many passkey sign-ins at once; try again in a few minutes")
		}
	}
	p.m[id] = c
	return id, nil
}

// take uses a challenge up: right or wrong, it doesn't work again.
func (p *passkeyChallenges) take(id string) (pkChallenge, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.m[id]
	delete(p.m, id)
	return c, ok && time.Now().Before(c.exp)
}

// ---------------------------------------------------------------- where

var errPasskeyAddress = errors.New("passkeys need the Lounge opened by its name over HTTPS (not an IP address or plain HTTP)")

// passkeySite is the RP id and origin for a request.
func (g *Gateway) passkeySite(r *http.Request) (rpID, origin string, err error) {
	if g.passkeyOrigin != "" {
		u, _ := url.Parse(g.passkeyOrigin)
		return u.Hostname(), g.passkeyOrigin, nil
	}
	host := strings.ToLower(r.Host)
	name, port, splitErr := net.SplitHostPort(host)
	if splitErr != nil {
		name, port = strings.Trim(host, "[]"), ""
	}
	if name == "" || net.ParseIP(name) != nil {
		return "", "", errPasskeyAddress
	}
	scheme := "http"
	if g.requestIsHTTPS(r) {
		scheme = "https"
	} else if name != "localhost" && !strings.HasSuffix(name, ".localhost") {
		return "", "", errPasskeyAddress
	}
	if port == "" || scheme == "https" && port == "443" || scheme == "http" && port == "80" {
		return name, scheme + "://" + name, nil
	}
	return name, scheme + "://" + name + ":" + port, nil
}

// PasskeyOrigin checks a -passkey-origin value.
func PasskeyOrigin(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(strings.TrimRight(s, "/"))
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || (u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "localhost")) {
		return "", fmt.Errorf("-passkey-origin should look like https://lounge.example.com")
	}
	if net.ParseIP(u.Hostname()) != nil {
		return "", errors.New("-passkey-origin needs a host name; browsers don't allow passkeys on IP addresses")
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

func (g *Gateway) passkeysOn(w http.ResponseWriter) bool {
	if !g.chat.FeatureOn(chat.FeaturePasskeys) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Passkeys are turned off on this server."})
		return false
	}
	return true
}

// ---------------------------------------------------------------- what browsers send

type credentialJSON struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string   `json:"clientDataJSON"`
		AuthenticatorData string   `json:"authenticatorData"`
		Signature         string   `json:"signature"`
		UserHandle        string   `json:"userHandle"`
		AttestationObject string   `json:"attestationObject"`
		Transports        []string `json:"transports"`
	} `json:"response"`
}

// challengeOf reads which challenge the browser answered.
func challengeOf(clientDataJSON []byte) string {
	var c clientData
	_ = json.Unmarshal(clientDataJSON, &c)
	return c.Challenge
}

// checkAssertion verifies a sign-in answer. It returns the account it signs
// in to.
func (g *Gateway) checkAssertion(ctx context.Context, r *http.Request, cred credentialJSON, purpose string) (chat.User, error) {
	if cred.Type != "" && cred.Type != "public-key" {
		return chat.User{}, errors.New("not a passkey")
	}
	cdj, err1 := decodeB64u(cred.Response.ClientDataJSON)
	ad, err2 := decodeB64u(cred.Response.AuthenticatorData)
	sig, err3 := decodeB64u(cred.Response.Signature)
	if err1 != nil || err2 != nil || err3 != nil || len(cdj) > 4096 || len(ad) > 4096 || len(sig) > 1024 {
		return chat.User{}, errors.New("malformed answer")
	}
	chID := challengeOf(cdj)
	ch, ok := g.pkChallenges.take(chID)
	if !ok || ch.purpose != purpose {
		return chat.User{}, errors.New("took too long, or already used")
	}
	rpID, origin, err := g.passkeySite(r)
	if err != nil || rpID != ch.rpID || origin != ch.origin {
		return chat.User{}, errors.New("answered on another address")
	}
	userID, handle, key, ok := g.chat.FindPasskey(ctx, cred.ID)
	if !ok {
		return chat.User{}, errUnknownPasskey
	}
	if cred.Response.UserHandle != "" && strings.TrimRight(cred.Response.UserHandle, "=") != handle {
		return chat.User{}, errors.New("passkey and account don't match")
	}
	if ch.userID != "" && ch.userID != userID {
		return chat.User{}, errors.New("that's someone else's passkey")
	}
	if key.RPID != rpID {
		return chat.User{}, fmt.Errorf("that passkey was made for %s", key.RPID)
	}
	a, err := verifyAssertion(cdj, ad, sig, key.PublicKey, chID, origin, rpID)
	if err != nil {
		return chat.User{}, err
	}
	if err := g.chat.UsePasskey(ctx, userID, cred.ID, a.signCount, a.flags&flagBS != 0); err != nil {
		return chat.User{}, err
	}
	return g.chat.Store().GetUser(ctx, userID)
}

var errUnknownPasskey = errors.New("this passkey isn't registered here (any more)")

func passkeyFailed(err error) string {
	if errors.Is(err, errUnknownPasskey) {
		return "That passkey isn't set up for this Lounge (any more). Sign in with your password, then add it again under Your profile → Passkeys."
	}
	return "That passkey didn't work: " + err.Error() + ". Try again."
}

// ---------------------------------------------------------------- signing in

// handlePasskeyOptions starts a passkey sign-in (POST /ui/auth/passkey/options).
// No username: the browser offers the passkeys it has for this site.
func (g *Gateway) handlePasskeyOptions(w http.ResponseWriter, r *http.Request) {
	if !g.passkeysOn(w) {
		return
	}
	rpID, origin, err := g.passkeySite(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": sentence(err.Error()) + "."})
		return
	}
	id, err := g.pkChallenges.issue(pkChallenge{purpose: pkLogin, rpID: rpID, origin: origin})
	if err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": sentence(err.Error()) + "."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": map[string]any{
		"challenge": id, "rpId": rpID, "timeout": passkeyTTL.Milliseconds(), "userVerification": "required"}})
}

// handlePasskeyLogin signs in with a passkey (POST /ui/auth/passkey/login).
func (g *Gateway) handlePasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Credential credentialJSON `json:"credential"`
	}
	if !readJSON(w, r, &p) || !g.passkeysOn(w) {
		return
	}
	u, err := g.checkAssertion(r.Context(), r, p.Credential, pkLogin)
	if err != nil {
		g.log.Printf("web: passkey sign-in refused from %s: %v", g.clientIP(r), err)
		g.note(r, "", "sign-in", "", false, err.Error(), "how", "passkey")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": passkeyFailed(err)})
		return
	}
	g.log.Printf("web: %s signed in with a passkey", u.ID)
	if g.ssoBlocks(&u) {
		g.note(r, u.ID, "sign-in", "", false, "single sign-on is required", "how", "passkey")
		writeJSON(w, http.StatusForbidden, map[string]any{"error": ssoRequiredMsg, "sso": true})
		return
	}
	g.note(r, u.ID, "sign-in", "", true, "", "how", "passkey")
	g.startSession(w, r, u.ID, u.PasswordHash, time.Now(), "passkey")
	writeJSON(w, http.StatusOK, map[string]any{"user": g.decorate(&u)})
}

// ---------------------------------------------------------------- confirming it's you

// handlePasskeyConfirmOptions (POST /ui/auth/passkey/confirm-options): like
// typing the password again, for sensitive changes.
func (g *Gateway) handlePasskeyConfirmOptions(w http.ResponseWriter, r *http.Request, me *chat.User) {
	if !g.passkeysOn(w) {
		return
	}
	rpID, origin, err := g.passkeySite(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": sentence(err.Error()) + "."})
		return
	}
	set, err := g.chat.Passkeys(r.Context(), me.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't read your passkeys."})
		return
	}
	allow := []map[string]any{}
	for _, k := range set.Keys {
		if k.RPID == rpID {
			allow = append(allow, map[string]any{"type": "public-key", "id": k.ID, "transports": k.Transports})
		}
	}
	if len(allow) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "You have no passkey for this address; use your password."})
		return
	}
	id, err := g.pkChallenges.issue(pkChallenge{purpose: pkConfirm, userID: me.ID, rpID: rpID, origin: origin})
	if err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": sentence(err.Error()) + "."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": map[string]any{
		"challenge": id, "rpId": rpID, "timeout": passkeyTTL.Milliseconds(), "userVerification": "required", "allowCredentials": allow}})
}

func (g *Gateway) handlePasskeyConfirm(w http.ResponseWriter, r *http.Request, me *chat.User) {
	var p struct {
		Credential credentialJSON `json:"credential"`
	}
	if !readJSON(w, r, &p) || !g.passkeysOn(w) {
		return
	}
	if g.limiter.blocked("pw:" + me.ID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many tries. Try again in 15 minutes."})
		return
	}
	u, err := g.checkAssertion(r.Context(), r, p.Credential, pkConfirm)
	if err != nil || u.ID != me.ID {
		g.limiter.fail("pw:" + me.ID)
		if err == nil {
			err = errors.New("that's someone else's passkey")
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": passkeyFailed(err)})
		return
	}
	g.startSession(w, r, me.ID, me.PasswordHash, time.Now())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- adding one

// handlePasskeyRegisterOptions (POST /ui/auth/passkey/register-options)
// starts adding a passkey. Like other changes to how you sign in, it needs
// your password (or a passkey) from the last 15 minutes.
func (g *Gateway) handlePasskeyRegisterOptions(w http.ResponseWriter, r *http.Request, me *chat.User) {
	if !g.passkeysOn(w) {
		return
	}
	if !recentlyAuthenticated(r.Context()) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Enter your password again to do this.", "reauth": true})
		return
	}
	rpID, origin, err := g.passkeySite(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": sentence(err.Error()) + "."})
		return
	}
	set, err := g.chat.Passkeys(r.Context(), me.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't read your passkeys."})
		return
	}
	if len(set.Keys) >= chat.MaxPasskeys {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("You have %d passkeys already; remove one first.", chat.MaxPasskeys)})
		return
	}
	exclude := []map[string]any{}
	for _, k := range set.Keys {
		exclude = append(exclude, map[string]any{"type": "public-key", "id": k.ID, "transports": k.Transports})
	}
	id, err := g.pkChallenges.issue(pkChallenge{purpose: pkRegister, userID: me.ID, handle: set.Handle, rpID: rpID, origin: origin})
	if err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": sentence(err.Error()) + "."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": map[string]any{
		"challenge": id,
		"rp":        map[string]string{"id": rpID, "name": "Lounge"},
		"user":      map[string]string{"id": set.Handle, "name": me.ID, "displayName": me.Label()},
		"pubKeyCredParams": []map[string]any{
			{"type": "public-key", "alg": coseEdDSA}, {"type": "public-key", "alg": coseES256}, {"type": "public-key", "alg": coseRS256}},
		"timeout":                passkeyTTL.Milliseconds(),
		"attestation":            "none",
		"excludeCredentials":     exclude,
		"authenticatorSelection": map[string]any{"residentKey": "required", "requireResidentKey": true, "userVerification": "required"},
	}})
}

func (g *Gateway) handlePasskeyRegister(w http.ResponseWriter, r *http.Request, me *chat.User) {
	var p struct {
		Name       string         `json:"name"`
		Credential credentialJSON `json:"credential"`
	}
	if !readJSON(w, r, &p) || !g.passkeysOn(w) {
		return
	}
	fail := func(msg string) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
	}
	cdj, err1 := decodeB64u(p.Credential.Response.ClientDataJSON)
	att, err2 := decodeB64u(p.Credential.Response.AttestationObject)
	if err1 != nil || err2 != nil || len(cdj) > 4096 || len(att) > 16384 {
		fail("The browser's answer was malformed. Try again.")
		return
	}
	chID := challengeOf(cdj)
	ch, ok := g.pkChallenges.take(chID)
	if !ok || ch.purpose != pkRegister || ch.userID != me.ID {
		fail("That took too long. Try again.")
		return
	}
	rpID, origin, err := g.passkeySite(r)
	if err != nil || rpID != ch.rpID || origin != ch.origin {
		fail("That was answered on another address. Try again.")
		return
	}
	pk, err := verifyRegistration(cdj, att, chID, origin, rpID)
	if err != nil {
		g.log.Printf("web: passkey for %s refused: %v", me.ID, err)
		fail("That passkey couldn't be added: " + err.Error() + ".")
		return
	}
	credID := b64u.EncodeToString(pk.credID)
	if strings.TrimRight(p.Credential.ID, "=") != credID {
		fail("The browser's answer didn't add up. Try again.")
		return
	}
	var transports []string
	for _, t := range p.Credential.Response.Transports {
		if len(transports) < 6 && len(t) <= 16 {
			transports = append(transports, t)
		}
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = passkeyNameFor(pk.aaguid, r.UserAgent())
	}
	err = g.chat.AddPasskey(r.Context(), me.ID, ch.handle, chat.Passkey{ID: credID, PublicKey: pk.coseKey, Alg: pk.alg, SignCount: pk.signCount,
		Name: name, AAGUID: pk.aaguid, Synced: pk.synced, Transports: transports, RPID: rpID})
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			fail(sentence(ie.Msg) + ".")
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't save the passkey."})
		return
	}
	g.log.Printf("web: %s added a passkey (%s)", me.ID, name)
	g.notifySecurity(*me, "A passkey was added", fmt.Sprintf("A passkey (%q) was added to your Lounge account (%s). It can sign in without your password.", name, me.ID))
	writeJSON(w, http.StatusOK, map[string]any{"added": credID})
}

// passkeyNameFor guesses a name from the kind of authenticator, or the browser.
func passkeyNameFor(aaguid, ua string) string {
	known := map[string]string{
		"ea9b8d664d011d213ce4b6b48cb575d4": "Google Password Manager",
		"adce000235bcc60a648b0b25f1f05503": "Chrome on Mac",
		"08987058cadc4b81b6e130de50dcbe96": "Windows Hello",
		"9ddd1817af5a4672a2b93e3dd95000a9": "Windows Hello",
		"6028b017b1d44c02b4b3afcdafc96bb2": "Windows Hello",
		"fbfc3007154e4ecc8c0b6e020557d7bd": "iCloud Keychain",
		"dd4ec289e01d41c9bb8970fa845d4bf2": "iCloud Keychain",
		"d548826e79b4db40a3d811116f7e8349": "Bitwarden",
	}
	if n, ok := known[aaguid]; ok {
		return n
	}
	switch {
	case strings.Contains(ua, "iPhone"):
		return "iPhone"
	case strings.Contains(ua, "iPad"):
		return "iPad"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "Macintosh"):
		return "Mac"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "Linux"):
		return "Linux"
	}
	return "Passkey"
}

// ---------------------------------------------------------------- your list

func (g *Gateway) passkeyStatus(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	set, err := g.chat.Passkeys(ctx, me.ID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	keys := []map[string]any{}
	for _, k := range set.Keys {
		v := map[string]any{"id": k.ID, "name": k.Name, "created_at": k.CreatedAt, "synced": k.Synced, "rp_id": k.RPID}
		if !k.LastUsed.IsZero() {
			v["last_used"] = k.LastUsed
		}
		keys = append(keys, v)
	}
	return map[string]any{"available": g.chat.FeatureOn(chat.FeaturePasskeys), "keys": keys, "max": chat.MaxPasskeys}, nil
}

func (g *Gateway) passkeyRename(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.RenamePasskey(ctx, me.ID, p.ID, p.Name); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That passkey isn't there any more.")
	}
	return g.passkeyStatus(ctx, me, nil)
}

func (g *Gateway) passkeyRemove(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.ID == "" {
		return nil, badParams("Say which passkey to remove.")
	}
	_, _, key, _ := g.chat.FindPasskey(ctx, p.ID)
	if err := g.chat.RemovePasskey(ctx, me.ID, p.ID); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That passkey isn't there any more.")
	}
	g.log.Printf("web: %s removed a passkey (%s)", me.ID, key.Name)
	g.notifySecurity(*me, "A passkey was removed", fmt.Sprintf("A passkey (%q) was removed from your Lounge account (%s).", key.Name, me.ID))
	return g.passkeyStatus(ctx, me, nil)
}

// adminRemovePasskeys removes all of someone's passkeys (a lost or stolen
// device) and signs them out everywhere.
func (g *Gateway) adminRemovePasskeys(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	_, u, e := g.target(ctx, raw)
	if e != nil {
		return nil, e
	}
	if err := g.chat.RemovePasskey(ctx, u.ID, ""); err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	_ = g.chat.EndSessions(ctx, u.ID)
	g.log.Printf("web: %s removed every passkey of %s", me.ID, u.ID)
	g.notifySecurity(u, "Your passkeys were removed", "An admin ("+me.Label()+") removed every passkey from your Lounge account ("+u.ID+") and signed you out everywhere. Sign in with your password, and add passkeys again under Your profile.")
	return map[string]any{"id": u.ID, "passkeys": 0}, nil
}
