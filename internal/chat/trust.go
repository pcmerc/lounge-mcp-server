package chat

import (
	"context"

	"mcpserver/internal/tools"
)

// Who started a bot's turn decides which tools it may use.
//
// Tools beyond the built-in ones and memory (shell tools from -tools, say)
// are admin-only to give to a bot, and also admin-only to set off: a turn
// started by someone who isn't an admin, or by an auto reply, runs without
// them. Callers mark such turns with WithUntrusted; turns from the MCP API
// (which needs the server's key) and from admins are trusted.

type untrustedKey struct{}

// WithUntrusted marks work done for someone who isn't an admin.
func WithUntrusted(ctx context.Context) context.Context {
	return context.WithValue(ctx, untrustedKey{}, true)
}

func untrusted(ctx context.Context) bool {
	v, _ := ctx.Value(untrustedKey{}).(bool)
	return v
}

var safeToolNames = func() map[string]bool {
	m := map[string]bool{"memory_add": true, "memory_search": true}
	for _, t := range tools.Builtins() {
		m[t.Name()] = true
	}
	return m
}()

// IsRestrictedTool reports whether only admins may give a bot this tool (and
// only their turns may use it).
func IsRestrictedTool(name string) bool { return !safeToolNames[name] }

// HasRestrictedTools reports whether a bot can run admin-only tools.
func (b *Bot) HasRestrictedTools() bool {
	for _, t := range b.Tools {
		if IsRestrictedTool(t) {
			return true
		}
	}
	return false
}

// isAutoTurn: a turn nobody asked for (an open turn answers a person's
// message, so it's theirs).
func isAutoTurn(ctx context.Context) bool {
	t, ok := autoTurnFrom(ctx)
	return ok && !t.open
}
