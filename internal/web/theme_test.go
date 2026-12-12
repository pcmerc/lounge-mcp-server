package web

import "testing"

func TestMyTheme(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	ann.must("setMyTheme", map[string]any{"theme": "dark", "palette": "ocean"})
	if me := ann.must("bootstrap", nil)["me"].(map[string]any); me["theme"] != "dark" || me["palette"] != "ocean" {
		t.Fatalf("me: %v", me)
	}
	// The profile form doesn't touch it.
	ann.must("updateMe", map[string]any{"display_name": "Ann R", "bio": "hi"})
	if me := ann.must("bootstrap", nil)["me"].(map[string]any); me["theme"] != "dark" || me["palette"] != "ocean" {
		t.Fatalf("after profile save: %v", me)
	}
	// Others don't see it.
	for _, u := range bo.must("listUsers", nil)["users"].([]any) {
		if m := u.(map[string]any); m["id"] == "ann" && (m["theme"] != nil || m["palette"] != nil) {
			t.Fatalf("bo sees ann's theme: %v", m)
		}
	}
	for _, bad := range []map[string]any{{"theme": "neon"}, {"palette": "rainbow"}} {
		if _, e := ann.rpc("setMyTheme", bad); e == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	ann.must("setMyTheme", map[string]any{"theme": "system", "palette": "linen"}) // the defaults store as nothing
	if me := ann.must("bootstrap", nil)["me"].(map[string]any); me["theme"] != nil || me["palette"] != nil {
		t.Fatalf("defaults: %v", me)
	}
}
