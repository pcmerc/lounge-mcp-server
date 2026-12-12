package web

import (
	"net/http"
	"net/http/cookiejar"
	"testing"
)

func (r *rig) login(t *testing.T, user, pass string) (*client, int) {
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, c: &http.Client{Jar: jar}, ts: r.ts}
	status, _ := c.post("/ui/auth/login", map[string]string{"username": user, "password": pass})
	return c, status
}

func TestAdminUsersAndSettings(t *testing.T) {
	r := newRig(t)
	ann, bo := r.signup(t, "ann"), r.signup(t, "bo") // ann is admin (first account)

	if _, e := bo.rpc("adminUsers", nil); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin listed users: %+v", e)
	}
	list := ann.must("adminUsers", nil)["users"].([]any)
	if len(list) != 2 {
		t.Fatalf("users %v", list)
	}

	// Create an account, make it admin, reset its password.
	ann.must("adminCreateUser", map[string]any{"username": "Cy", "display_name": "Cy Park", "password": "temporary1"})
	if _, e := ann.rpc("adminCreateUser", map[string]any{"username": "cy", "password": "temporary1"}); e == nil {
		t.Fatal("created a duplicate")
	}
	if _, e := ann.rpc("adminCreateUser", map[string]any{"username": "dee", "password": "short"}); e == nil {
		t.Fatal("accepted a short password")
	}
	cy, status := r.login(t, "cy", "temporary1")
	if status != 200 {
		t.Fatalf("cy can't sign in: %d", status)
	}
	ann.must("adminSetAdmin", map[string]any{"id": "cy", "admin": true})
	cy.must("adminUsers", nil) // now allowed
	ann.must("adminSetPassword", map[string]any{"id": "cy", "password": "brand-new-pass"})
	if status, _ := cy.post("/ui/rpc", map[string]any{"id": 1, "method": "bootstrap"}); status != http.StatusUnauthorized {
		t.Fatalf("cy's old session survived a password reset: %d", status)
	}
	if _, status := r.login(t, "cy", "temporary1"); status == 200 {
		t.Fatal("old password still works")
	}
	cy, _ = r.login(t, "cy", "brand-new-pass")

	// Guard rails.
	if _, e := ann.rpc("adminSetAdmin", map[string]any{"id": "ann", "admin": false}); e == nil {
		t.Fatal("ann removed her own admin rights")
	}
	if _, e := ann.rpc("adminDeleteUser", map[string]any{"id": "ann"}); e == nil {
		t.Fatal("ann deleted herself")
	}
	cy.must("adminSetAdmin", map[string]any{"id": "ann", "admin": false}) // another admin may
	if _, e := cy.rpc("adminDeleteUser", map[string]any{"id": "cy"}); e == nil {
		t.Fatal("cy deleted herself")
	}
	if _, e := ann.rpc("adminUsers", nil); e == nil {
		t.Fatal("ann is still admin")
	}

	// Delete an account: they're signed out and the name stays taken.
	cy.must("adminDeleteUser", map[string]any{"id": "bo"})
	if status, _ := bo.post("/ui/rpc", map[string]any{"id": 1, "method": "bootstrap"}); status != http.StatusUnauthorized {
		t.Fatalf("deleted account still signed in: %d", status)
	}
	if status, _ := (&client{t: t, c: &http.Client{}, ts: r.ts}).post("/ui/auth/signup", map[string]string{"username": "bo", "password": "correct horse"}); status != http.StatusConflict {
		t.Fatalf("re-registered a deleted name: %d", status)
	}

	// Settings: switch sign-up off, and creating bots for non-admins.
	set := cy.must("adminSaveSettings", map[string]any{"values": map[string]bool{"signup": false, "user_bots": false}})
	if set["values"].(map[string]any)["signup"] != false {
		t.Fatalf("settings %v", set)
	}
	if _, e := cy.rpc("adminSaveSettings", map[string]any{"values": map[string]bool{"teleport": true}}); e == nil {
		t.Fatal("accepted an unknown setting")
	}
	anon := &client{t: t, c: &http.Client{}, ts: r.ts}
	if status, _ := anon.post("/ui/auth/signup", map[string]string{"username": "eve", "password": "correct horse"}); status != http.StatusForbidden {
		t.Fatalf("signed up while closed: %d", status)
	}
	if _, e := ann.rpc("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "annbot", "backend": "echo"}}); e == nil || e.Code != codeForbidden {
		t.Fatalf("non-admin created a bot while switched off: %+v", e)
	}
	cy.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "cybot", "backend": "echo"}}) // admins still can
	if f := ann.must("bootstrap", nil)["features"].(map[string]any); f["user_bots"] != false || f["pictures"] != true {
		t.Fatalf("bootstrap features %v", f)
	}

	// Changing your own password keeps you signed in.
	status, _ = ann.post("/ui/auth/password", map[string]string{"current": "wrong", "new": "another-pass"})
	if status != http.StatusBadRequest {
		t.Fatalf("wrong current password: %d", status)
	}
	if status, _ := ann.post("/ui/auth/password", map[string]string{"current": "correct horse", "new": "another-pass"}); status != 200 {
		t.Fatalf("change password: %d", status)
	}
	ann.must("bootstrap", nil)
	if _, status := r.login(t, "ann", "another-pass"); status != 200 {
		t.Fatal("new password doesn't work")
	}
}
