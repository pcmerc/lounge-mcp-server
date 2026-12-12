package chat

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Who can use a bot. A bot is for everyone unless its Access is restricted;
// then only the people listed, members of the groups listed, its creator
// and admins can see it, talk to it directly, add it to rooms or make it
// reply. People in a room with a bot they can't use still see what it says
// there.
//
// Groups are named lists of people, kept as one setting.

// BotAccess limits a bot to some people.
type BotAccess struct {
	Restricted bool     `json:"restricted"`
	Users      []string `json:"users,omitempty"`
	Groups     []string `json:"groups,omitempty"`
}

// Group is a named set of people, for sharing bots.
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

const (
	groupsSetting = "bot_groups"
	maxGroups     = 200
	maxListed     = 1000
)

var groupIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func cleanIDs(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		id = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(id), "@"))
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

func (a *BotAccess) normalize() error {
	if a == nil {
		return nil
	}
	a.Users, a.Groups = cleanIDs(a.Users), cleanIDs(a.Groups)
	if len(a.Users) > maxListed || len(a.Groups) > maxGroups {
		return errors.New("too many people or groups in its access list")
	}
	for _, g := range a.Groups {
		if !groupIDRe.MatchString(g) {
			return errors.New("group ids are lowercase letters, digits, - and _")
		}
	}
	if !a.Restricted {
		a.Users, a.Groups = nil, nil
	}
	return nil
}

// IsRestricted reports whether only some people can use the bot.
func (b *Bot) IsRestricted() bool { return b.Access != nil && b.Access.Restricted }

// CanUseBot: admins, the bot's creator, and anyone the bot is shared with
// (everyone, unless it's restricted).
func (s *Service) CanUseBot(userID string, admin bool, b *Bot) bool {
	if admin || !b.IsRestricted() || (b.Owner != "" && b.Owner == userID) {
		return true
	}
	if userID == "" {
		return false
	}
	if slices.Contains(b.Access.Users, userID) {
		return true
	}
	if len(b.Access.Groups) == 0 {
		return false
	}
	for _, g := range s.cachedGroups() {
		if slices.Contains(b.Access.Groups, g.ID) && slices.Contains(g.Members, userID) {
			return true
		}
	}
	return false
}

var groupsMu sync.Mutex // serializes group changes (read, change, write)

func parseGroups(raw string) []Group {
	var gs []Group
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &gs)
	}
	return gs
}

// cachedGroups reads groups through the short settings cache (hot path).
func (s *Service) cachedGroups() []Group { return parseGroups(s.CachedSetting(groupsSetting)) }

// Groups lists every group, by name.
func (s *Service) Groups(ctx context.Context) ([]Group, error) {
	vals, err := s.store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	gs := parseGroups(vals[groupsSetting])
	sort.Slice(gs, func(i, j int) bool { return strings.ToLower(gs[i].Name) < strings.ToLower(gs[j].Name) })
	return gs, nil
}

func (s *Service) writeGroups(ctx context.Context, gs []Group) error {
	b, err := json.Marshal(gs)
	if err != nil {
		return err
	}
	err = s.store.SetSetting(ctx, groupsSetting, string(b))
	s.forgetSettings()
	return err
}

// SaveGroup creates a group (empty ID: made from the name) or replaces one.
func (s *Service) SaveGroup(ctx context.Context, g Group) (Group, error) {
	g.Name = strings.Join(strings.Fields(g.Name), " ")
	if g.Name == "" || len(g.Name) > 80 {
		return Group{}, inputErr("a group needs a name of up to 80 characters")
	}
	g.Members = cleanIDs(g.Members)
	if len(g.Members) > maxListed {
		return Group{}, inputErr("a group can have up to %d people", maxListed)
	}
	for _, m := range g.Members {
		if _, err := s.store.GetUser(ctx, m); err != nil {
			return Group{}, inputErr("there's no one called %q", m)
		}
	}
	groupsMu.Lock()
	defer groupsMu.Unlock()
	gs, err := s.Groups(ctx)
	if err != nil {
		return Group{}, err
	}
	if g.ID == "" {
		base := slugify(g.Name)
		g.ID = base
		for n := 2; slices.ContainsFunc(gs, func(x Group) bool { return x.ID == g.ID }); n++ {
			g.ID = base + "-" + strconv.Itoa(n)
		}
	} else if !slices.ContainsFunc(gs, func(x Group) bool { return x.ID == g.ID }) {
		return Group{}, ErrNotFound
	}
	if slices.ContainsFunc(gs, func(x Group) bool { return x.ID != g.ID && strings.EqualFold(x.Name, g.Name) }) {
		return Group{}, inputErr("there's already a group called %q", g.Name)
	}
	gs = slices.DeleteFunc(gs, func(x Group) bool { return x.ID == g.ID })
	if len(gs) >= maxGroups {
		return Group{}, inputErr("there can be up to %d groups", maxGroups)
	}
	gs = append(gs, g)
	return g, s.writeGroups(ctx, gs)
}

// DeleteGroup removes a group and takes it off bots' access lists. A bot
// shared only with that group is left for its creator and admins.
func (s *Service) DeleteGroup(ctx context.Context, id string) error {
	groupsMu.Lock()
	gs, err := s.Groups(ctx)
	if err != nil {
		groupsMu.Unlock()
		return err
	}
	n := len(gs)
	gs = slices.DeleteFunc(gs, func(x Group) bool { return x.ID == id })
	if len(gs) == n {
		groupsMu.Unlock()
		return ErrNotFound
	}
	err = s.writeGroups(ctx, gs)
	groupsMu.Unlock()
	if err != nil {
		return err
	}
	bots, err := s.store.ListBots(ctx)
	if err != nil {
		return err
	}
	for _, b := range bots {
		if b.IsRestricted() && slices.Contains(b.Access.Groups, id) {
			b.Access.Groups = slices.DeleteFunc(b.Access.Groups, func(g string) bool { return g == id })
			if _, err := s.store.UpsertBot(ctx, b); err != nil {
				return err
			}
		}
	}
	return nil
}

// forgetUserAccess takes a deleted account out of groups and bots' lists.
func (s *Service) forgetUserAccess(ctx context.Context, id string) {
	groupsMu.Lock()
	if gs, err := s.Groups(ctx); err == nil {
		changed := false
		for i := range gs {
			if slices.Contains(gs[i].Members, id) {
				gs[i].Members = slices.DeleteFunc(gs[i].Members, func(m string) bool { return m == id })
				changed = true
			}
		}
		if changed {
			_ = s.writeGroups(ctx, gs)
		}
	}
	groupsMu.Unlock()
	if bots, err := s.store.ListBots(ctx); err == nil {
		for _, b := range bots {
			if b.IsRestricted() && slices.Contains(b.Access.Users, id) {
				b.Access.Users = slices.DeleteFunc(b.Access.Users, func(u string) bool { return u == id })
				_, _ = s.store.UpsertBot(ctx, b)
			}
		}
	}
}

func slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	if out == "" {
		out = "group"
	}
	return out
}

// ---------------------------------------------------------------- who asked

type botFilterKey struct{}

// WithBotFilter limits which bots may reply to this request: the person
// sending can only make bots they can use reply.
func WithBotFilter(ctx context.Context, ok func(*Bot) bool) context.Context {
	return context.WithValue(ctx, botFilterKey{}, ok)
}

func botAllowed(ctx context.Context, b *Bot) bool {
	if ok, _ := ctx.Value(botFilterKey{}).(func(*Bot) bool); ok != nil {
		return ok(b)
	}
	return true
}
