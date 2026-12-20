package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Admin screens: people (create, delete, make admin, reset a password) and
// server settings (feature switches). Every method checks for an admin.
//
// Guard rails: you can't delete yourself or take away your own admin rights,
// the last admin can't be removed, and admins named with -admins at startup
// are fixed (change the flag to change them).

func adminMethod(fn method) method {
	return func(g *Gateway, ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
		if !me.IsAdmin {
			return nil, forbidden("Only admins can do that.")
		}
		return fn(g, ctx, me, raw)
	}
}

func init() {
	for name, fn := range map[string]method{
		"adminUsers":        (*Gateway).adminUsers,
		"adminCreateUser":   (*Gateway).adminCreateUser,
		"adminDeleteUser":   (*Gateway).adminDeleteUser,
		"adminSetAdmin":     (*Gateway).adminSetAdmin,
		"adminSetPassword":  (*Gateway).adminSetPassword,
		"adminSettings":     (*Gateway).adminSettings,
		"adminSaveSettings": (*Gateway).adminSaveSettings,
	} {
		methods[name] = adminMethod(fn)
	}
}

func badParams(msg string) *mcp.Error { return mcp.NewError(mcp.CodeInvalidParams, "%s", msg) }

// allUsers lists every account with admin rights resolved.
func (g *Gateway) allUsers(ctx context.Context) ([]chat.User, *mcp.Error) {
	users, err := g.chat.Store().ListUsers(ctx, 1000)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	for i := range users {
		g.decorate(&users[i])
	}
	return users, nil
}

func (g *Gateway) adminUsers(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	users, e := g.allUsers(ctx)
	if e != nil {
		return nil, e
	}
	sort.Slice(users, func(i, j int) bool { return users[i].ID < users[j].ID })
	withMFA, _ := g.chat.MFAUsers(ctx)
	passkeys := g.chat.PasskeyCounts(ctx)
	out := []map[string]any{}
	for _, u := range users {
		out = append(out, map[string]any{
			"id": u.ID, "display_name": u.DisplayName, "avatar": u.Avatar, "picture": u.Picture, "color": u.Color,
			"is_admin": u.IsAdmin, "fixed_admin": g.admins[u.ID], "is_me": u.ID == me.ID,
			"has_password": u.PasswordHash != "", "created_at": u.CreatedAt,
			"email": u.Email, "email_verified": u.EmailVerified, "mfa": withMFA[u.ID],
			"passkeys": passkeys[u.ID],
		})
	}
	return map[string]any{"users": out}, nil
}

func (g *Gateway) adminCreateUser(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		credentials
		Admin bool `json:"admin"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	u, _, msg := g.createAccount(ctx, p.credentials, p.Admin)
	if msg != "" {
		return nil, badParams(msg)
	}
	g.log.Printf("web: %s created account %s (admin=%v)", me.ID, u.ID, p.Admin)
	out := map[string]any{"user": g.decorate(&u), "confirmation_sent": false}
	if u.Email != "" {
		if err := g.sendVerification(ctx, &u); err == nil {
			out["confirmation_sent"] = true
		}
	}
	return out, nil
}

type userParams struct {
	ID       string `json:"id"`
	Admin    bool   `json:"admin"`
	Password string `json:"password"`
}

// target loads the account an admin acts on.
func (g *Gateway) target(ctx context.Context, raw json.RawMessage) (userParams, chat.User, *mcp.Error) {
	var p userParams
	if e := decode(raw, &p); e != nil {
		return p, chat.User{}, e
	}
	u, err := g.chat.Store().GetUser(ctx, strings.TrimSpace(p.ID))
	if errors.Is(err, chat.ErrNotFound) {
		return p, u, mcp.NewError(mcp.CodeNotFound, "There's no one called %q.", p.ID)
	} else if err != nil {
		return p, u, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	return p, *g.decorate(&u), nil
}

// otherAdmins counts admins besides id.
func (g *Gateway) otherAdmins(ctx context.Context, id string) (int, *mcp.Error) {
	users, e := g.allUsers(ctx)
	if e != nil {
		return 0, e
	}
	n := 0
	for _, u := range users {
		if u.IsAdmin && u.ID != id {
			n++
		}
	}
	return n, nil
}

func (g *Gateway) adminSetAdmin(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	p, u, e := g.target(ctx, raw)
	if e != nil {
		return nil, e
	}
	if !p.Admin {
		switch {
		case u.ID == me.ID:
			return nil, badParams("You can't take away your own admin rights. Ask another admin.")
		case g.admins[u.ID]:
			return nil, badParams(u.Label() + " is an admin from the server's -admins setting; change it there.")
		}
		if n, e := g.otherAdmins(ctx, u.ID); e != nil {
			return nil, e
		} else if n == 0 {
			return nil, badParams("There has to be at least one admin.")
		}
	}
	if err := g.chat.Store().SetUserAdmin(ctx, u.ID, p.Admin); err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	g.log.Printf("web: %s set admin=%v for %s", me.ID, p.Admin, u.ID)
	u.IsAdmin = p.Admin || g.admins[u.ID]
	return map[string]any{"id": u.ID, "is_admin": u.IsAdmin}, nil
}

func (g *Gateway) adminSetPassword(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	p, u, e := g.target(ctx, raw)
	if e != nil {
		return nil, e
	}
	if len(p.Password) < 8 || len(p.Password) > 200 {
		return nil, badParams("Passwords need at least 8 characters.")
	}
	hash, err := hashPassword(p.Password)
	if err == nil {
		err = g.chat.Store().SetUserPassword(ctx, u.ID, hash)
	}
	if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	g.limiter.resetPrefix(u.ID + "|")
	g.userGuard.reset(u.ID) // let them sign in right away
	g.log.Printf("web: %s set a new password for %s", me.ID, u.ID)
	n := g.revokeTokensFor(ctx, u.ID, "new password set by "+me.ID)
	g.notifyPasswordChanged(u, "by an admin", n)
	return map[string]any{"id": u.ID, "password_set": true, "tokens_revoked": n}, nil
}

func (g *Gateway) adminDeleteUser(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	_, u, e := g.target(ctx, raw)
	if e != nil {
		return nil, e
	}
	switch {
	case u.ID == me.ID:
		return nil, badParams("You can't delete your own account here.")
	case g.admins[u.ID]:
		return nil, badParams(u.Label() + " is an admin from the server's -admins setting; remove them there first.")
	}
	if u.IsAdmin {
		if n, e := g.otherAdmins(ctx, u.ID); e != nil {
			return nil, e
		} else if n == 0 {
			return nil, badParams("There has to be at least one admin.")
		}
	}
	res, err := g.chat.DeleteUser(ctx, u.ID, me.ID)
	if err != nil {
		return nil, inputOrInternal(err) // (a legal hold: datacontrols.go)
	}
	g.dropPicture(ctx, res.Picture)
	return res, nil
}

func (g *Gateway) adminSettings(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"features": chat.Features, "values": g.chat.FeatureStates()}, nil
}

func (g *Gateway) adminSaveSettings(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Values map[string]bool `json:"values"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Values[chat.FeatureVerifyEmail] && !g.chat.FeatureOn(chat.FeatureVerifyEmail) {
		if _, ok := g.mailConfig(ctx); !ok {
			return nil, badParams("Set up email first (Admin → Email): confirming addresses needs it.")
		}
	}
	vals, err := g.chat.SetFeatures(ctx, p.Values)
	var ie *chat.InputError
	if errors.As(err, &ie) {
		return nil, badParams(ie.Msg)
	} else if err != nil {
		return nil, mcp.NewError(mcp.CodeInternal, "%v", err)
	}
	g.log.Printf("web: %s changed settings: %v", me.ID, p.Values)
	return map[string]any{"features": chat.Features, "values": vals}, nil
}

// handleChangePassword lets anyone change their own password. Other
// sessions end; this one gets a fresh cookie.
func (g *Gateway) handleChangePassword(w http.ResponseWriter, r *http.Request, me *chat.User) {
	var p struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !readJSON(w, r, &p) {
		return
	}
	if g.limiter.blocked("pw:" + me.ID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many wrong passwords. Try again in 15 minutes."})
		return
	}
	if me.PasswordHash == "" || !checkPassword(p.Current, me.PasswordHash) {
		g.limiter.fail("pw:" + me.ID)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Your current password isn't right."})
		return
	}
	if len(p.New) < 8 || len(p.New) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Passwords need at least 8 characters."})
		return
	}
	hash, err := hashPassword(p.New)
	if err == nil {
		err = g.chat.Store().SetUserPassword(r.Context(), me.ID, hash)
	}
	if err != nil {
		g.log.Printf("web: changing password for %s: %v", me.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Couldn't change the password."})
		return
	}
	g.limiter.reset("pw:" + me.ID)
	g.note(r, me.ID, "password-changed", "", true, "")
	g.startSession(w, r, me.ID, hash, time.Now())
	n := g.revokeTokensFor(r.Context(), me.ID, "password changed")
	g.notifyPasswordChanged(*me, "from your profile", n)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tokens_revoked": n})
}
