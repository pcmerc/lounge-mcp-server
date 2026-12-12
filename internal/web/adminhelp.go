package web

// The admin guide (Admin → Admin help). It describes how the server is run
// and secured, so it isn't in the public static files: only admins get it,
// through adminHelp.

import (
	"context"
	"embed"
	"encoding/json"
	"net/http"
	"regexp"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

//go:embed adminhelp.json
var adminHelpJSON []byte

// Admin help's screenshots: embedded, and like the guide itself only for
// admins (GET /ui/adminhelp/img/{name}).
//
//go:embed adminhelp-img
var adminHelpImages embed.FS

var helpImageName = regexp.MustCompile(`^[a-z0-9-]{1,80}\.webp$`)

func (g *Gateway) handleAdminHelpImage(w http.ResponseWriter, r *http.Request, me *chat.User) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=3600")
	name := r.PathValue("name")
	if !me.IsAdmin || !helpImageName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	data, err := adminHelpImages.ReadFile("adminhelp-img/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.Set("Content-Type", "image/webp")
	h.Set("Content-Disposition", "inline")
	_, _ = w.Write(data)
}

type helpSection struct {
	ID    string `json:"id"`
	Group string `json:"group,omitempty"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

var adminHelpSections = func() []helpSection {
	var s []helpSection
	if err := json.Unmarshal(adminHelpJSON, &s); err != nil {
		panic("adminhelp.json: " + err.Error())
	}
	return s
}()

func init() {
	methods["adminHelp"] = adminMethod((*Gateway).adminHelp)
}

func (g *Gateway) adminHelp(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"sections": adminHelpSections}, nil
}
