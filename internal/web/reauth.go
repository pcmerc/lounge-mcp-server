package web

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Asking for the password again (audit L2). Actions that hand out power or
// touch secrets need the password typed within the last few minutes, so an
// unattended signed-in browser isn't enough to take over the server.

const codeReauth = -32011

var sensitiveMethods = map[string]bool{
	"adminCreateUser": true, "adminDeleteUser": true, "adminSetAdmin": true, "adminSetPassword": true,
	"adminSetEmail": true, "adminInvite": true, "adminEndSessions": true, "adminSaveSettings": true,
	"adminSaveProvider": true, "adminDeleteProvider": true, "adminSaveMailSettings": true, "adminSaveWebSearch": true,
	"saveImageBackend": true, "saveVideoBackend": true, "saveTTSBackend": true, "saveSTTBackend": true,
}

func reauthError() *mcp.Error {
	return mcp.NewError(codeReauth, "Enter your password again to do this.")
}

// handleConfirmPassword records that the password was just typed.
func (g *Gateway) handleConfirmPassword(w http.ResponseWriter, r *http.Request, me *chat.User) {
	var p struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	if g.limiter.blocked("pw:" + me.ID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many wrong passwords. Try again in 15 minutes."})
		return
	}
	if me.PasswordHash == "" || !checkPassword(p.Password, me.PasswordHash) {
		g.limiter.fail("pw:" + me.ID)
		g.note(r, me.ID, "confirm-password", "", false, "wrong password")
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "That isn't your password."})
		return
	}
	g.limiter.reset("pw:" + me.ID)
	g.startSession(w, r, me.ID, me.PasswordHash, time.Now())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleLogoutOthers signs you out on every other device (audit L1).
func (g *Gateway) handleLogoutOthers(w http.ResponseWriter, r *http.Request, me *chat.User) {
	g.chat.LockSpending(me.ID)
	tokens := g.ownTokens(me.ID) // EndSessions revokes them
	if err := g.chat.EndSessions(r.Context(), me.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't sign out the other devices."})
		return
	}
	g.note(r, me.ID, "sign-out-everywhere", "", true, "")
	authAt, _ := r.Context().Value(authAtKey{}).(time.Time)
	g.startSession(w, r, me.ID, me.PasswordHash, authAt) // this device stays signed in
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tokens_revoked": tokens})
}

func init() {
	methods["adminEndSessions"] = adminMethod(func(g *Gateway, ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
		_, u, e := g.target(ctx, raw)
		if e != nil {
			return nil, e
		}
		tokens := g.ownTokens(u.ID) // EndSessions revokes them
		if err := g.chat.EndSessions(ctx, u.ID); err != nil {
			return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
		}
		g.log.Printf("web: %s signed %s out everywhere (%d API tokens revoked)", me.ID, u.ID, tokens)
		return map[string]any{"id": u.ID, "signed_out": true, "tokens_revoked": tokens}, nil
	})
}
