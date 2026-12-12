package web

import (
	"context"
	"testing"

	"mcpserver/internal/chat"
)

func TestClearAndPruneUsage(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	ctx := context.Background()
	st := r.svc.Store()
	ann.must("saveBot", map[string]any{"is_new": true, "bot": map[string]any{"name": "kai", "backend": "echo"}})
	day, month := "2026-11-06", "2026-11"
	for _, sc := range []string{"provider:claude", "bot:kai", "bot:ghost", "user:bo", "user:nobody"} {
		if err := st.AddUsage(ctx, sc, day, chat.TokenCount{In: 10, Out: 5}); err != nil {
			t.Fatalf("st.AddUsage: %v", err)
		}
		if err := st.AddUsage(ctx, sc, month, chat.TokenCount{In: 10, Out: 5}); err != nil {
			t.Fatalf("st.AddUsage: %v", err)
		}
	}
	if _, e := bo.rpc("adminClearUsage", map[string]any{"scope": "provider:claude"}); e == nil {
		t.Fatal("non-admin cleared usage")
	}
	// Viewing the report drops bots and people that don't exist.
	ann.must("adminUsage", nil)
	scopes := func() map[string]bool {
		out := map[string]bool{}
		list, _ := st.UsageScopes(ctx)
		for _, s := range list {
			out[s] = true
		}
		return out
	}
	if s := scopes(); s["bot:ghost"] || s["user:nobody"] || !s["bot:kai"] || !s["user:bo"] || !s["provider:claude"] {
		t.Fatalf("after pruning: %v", s)
	}
	// Clearing one provider, then deleting a bot and a person.
	ann.must("adminClearUsage", map[string]any{"scope": "provider:claude"})
	if u, _ := st.GetUsage(ctx, "provider:claude", month); u.InputTokens != 0 {
		t.Fatal("provider counts not cleared")
	}
	ann.must("deleteBot", map[string]any{"name": "kai"})
	ann.must("adminDeleteUser", map[string]any{"id": "bo"})
	if s := scopes(); s["bot:kai"] || s["user:bo"] {
		t.Fatalf("deleted bot or person kept counts: %v", s)
	}
	if _, e := ann.rpc("adminClearUsage", map[string]any{"scope": "everything"}); e == nil {
		t.Fatal("bad scope accepted")
	}
	if err := st.AddUsage(ctx, "provider:x", day, chat.TokenCount{In: 1, Out: 1}); err != nil {
		t.Fatalf("st.AddUsage: %v", err)
	}
	ann.must("adminClearUsage", map[string]any{"scope": ""})
	if s := scopes(); len(s) != 0 {
		t.Fatalf("clear all left %v", s)
	}
}
