package web

// Admin → Dashboard: the Lounge at a glance. Who's here, how busy it's been,
// the bots, and whether the server is healthy (backups, disk, models, mail).
// Counts come from chat/stats.go; people who keep being online private are
// counted but not named.

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["adminDashboard"] = adminMethod((*Gateway).adminDashboard)
	methods["adminSetDashboardHidden"] = adminMethod((*Gateway).adminSetDashboardHidden)
	methods["adminDashboardHidden"] = adminMethod(func(g *Gateway, _ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
		names := []string{}
		for n := range g.chat.DashboardHidden() {
			names = append(names, n)
		}
		return map[string]any{"bots": names}, nil
	})
}

func (g *Gateway) adminDashboard(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	days := g.chat.Stats(30)
	leftOut := g.chat.DashboardHidden()
	leaveOut(days, leftOut) // bots an admin left out: their replies, rooms' counts of them
	today := days[len(days)-1]
	distinct := func(n int) int {
		set := map[string]bool{}
		for _, d := range days[len(days)-n:] {
			for _, u := range d.Users {
				set[u] = true
			}
		}
		return len(set)
	}
	sum := func(n int, f func(chat.DayStats) int) int {
		t := 0
		for _, d := range days[len(days)-n:] {
			t += f(d)
		}
		return t
	}
	series := make([]map[string]any, len(days))
	for i, d := range days {
		series[i] = map[string]any{"day": d.Day, "messages": d.Messages, "bot_messages": d.BotMessages, "people": len(d.Users),
			"agent_messages": d.AgentMessages, "api_requests": d.APIRequests}
	}

	// People.
	users, _ := g.chat.Store().ListUsers(ctx, 100000)
	admins, online, hidden, agentAccounts := 0, []string{}, 0, 0
	for _, u := range users {
		if g.chat.IsAgent(u.ID) {
			agentAccounts++ // counted apart from people
			continue
		}
		if u.IsAdmin {
			admins++
		}
		if g.notify.seenWithin(u.ID, onlineFor) {
			if g.chat.Private(u.ID) {
				hidden++
			} else {
				online = append(online, u.ID)
			}
		}
	}

	// Conversations and bots.
	convs, _ := g.chat.Store().ListConversations(ctx, chat.ConversationFilter{Limit: 100000})
	rooms, directs, encrypted, archived := 0, 0, 0, 0
	titles := map[string]string{}
	for _, c := range convs {
		switch c.Kind {
		case chat.ConvRoom:
			rooms++
			titles[c.ID] = c.Title
		case chat.ConvDirect:
			directs++
			if g.chat.EncryptedConversation(c.ID) {
				encrypted++
			}
		}
		if c.ArchivedAt != nil {
			archived++
		}
	}
	week := days[len(days)-7:]
	topRooms := []map[string]any{}
	for _, c := range chat.TopCounts(week, func(d chat.DayStats) map[string]int { return d.Convs }, 12) {
		if t, ok := titles[c.ID]; ok && len(topRooms) < 5 { // rooms only: direct chats stay private
			topRooms = append(topRooms, map[string]any{"id": c.ID, "title": t, "messages": c.N})
		}
	}
	bots, _ := g.chat.Store().ListBots(ctx)
	exists := map[string]bool{}
	hiddenBots := []map[string]any{}
	backendOf := map[string]string{}
	for _, b := range bots {
		backendOf[b.Name] = b.Backend
		if leftOut[b.Name] {
			hiddenBots = append(hiddenBots, map[string]any{"name": b.Name, "display_name": b.Label()})
			continue
		}
		exists[b.Name] = true
	}
	topBots := []chat.Count{} // only bots that still exist (deleting one also drops its counts)
	for _, c := range chat.TopCounts(week, func(d chat.DayStats) map[string]int { return d.Bots }, 1000) {
		if exists[c.ID] && len(topBots) < 5 {
			topBots = append(topBots, c)
		}
	}

	// Health.
	health := map[string]any{
		"version": g.version, "started": g.started, "store": g.storeKind, "test_copy": g.testCopy,
		"providers": len(g.chat.Backends()), "model_warnings": orEmpty(g.chat.RanOnNotes()),
		"semantic": g.chat.SemanticOn(), "encrypted_chats": encrypted,
	}
	_, health["mail"] = g.mailConfig(ctx)
	_, health["web_search"] = g.chat.WebSearchConfig(ctx)
	if g.media != nil {
		if free, total, ok := g.media.Space(); ok {
			health["disk_free"], health["disk_total"] = free, total
		}
	}
	if g.backups != nil {
		running, lastAt, lastErr := g.backups.Status()
		b := map[string]any{"running": running, "every": g.backups.Every.String()}
		if list, err := g.backups.List(); err == nil {
			b["count"] = len(list)
			for _, x := range list {
				if t, ok := b["last"].(time.Time); !ok || x.Made.After(t) {
					b["last"] = x.Made
				}
			}
		}
		if lastErr != nil {
			b["error"], b["error_at"] = lastErr.Error(), lastAt
		}
		health["backups"] = b
	}

	usage, _ := g.chat.Usage(ctx)
	tokens := func(lines []chat.UsageLine) (in, out int64, cost float64) {
		for _, l := range lines {
			if len(l.Scope) > 9 && l.Scope[:9] == "provider:" {
				in += l.InputTokens
				out += l.OutputTokens
				cost += l.Cost
			}
		}
		return
	}
	tin, tout, tcost := tokens(usage.Today)
	monIn, monOut, monCost := tokens(usage.ThisMon)
	// Hidden bots' tokens (and their cost, at their provider's prices) come off.
	prices := map[string]chat.Provider{}
	for _, p := range g.chat.Providers() {
		prices[p.Name] = p
	}
	minus := func(lines []chat.UsageLine) (in, out int64, cost float64) {
		for _, l := range lines {
			name, ok := strings.CutPrefix(l.Scope, "bot:")
			if !ok || !leftOut[name] {
				continue
			}
			in += l.InputTokens
			out += l.OutputTokens
			if p, ok := prices[backendOf[name]]; ok {
				cost += (float64(l.InputTokens)*p.PriceIn + float64(l.OutputTokens)*p.PriceOut) / 1e6
			}
		}
		return
	}
	hin, hout, hcost := minus(usage.Today)
	tin, tout, tcost = max(0, tin-hin), max(0, tout-hout), max(0, tcost-hcost)
	hin, hout, hcost = minus(usage.ThisMon)
	monIn, monOut, monCost = max(0, monIn-hin), max(0, monOut-hout), max(0, monCost-hcost)

	return map[string]any{
		"now":    map[string]any{"online": online, "online_hidden": hidden},
		"people": map[string]any{"total": len(users) - agentAccounts, "agents": agentAccounts, "admins": admins, "active_today": len(today.Users), "active_week": distinct(7), "active_month": distinct(30)},
		"messages": map[string]any{"today": today.Messages, "bot_today": today.BotMessages,
			"week": sum(7, func(d chat.DayStats) int { return d.Messages }), "bot_week": sum(7, func(d chat.DayStats) int { return d.BotMessages })},
		"conversations": map[string]any{"rooms": rooms, "directs": directs, "archived": archived, "busiest_rooms": topRooms},
		"bots":          map[string]any{"total": len(bots) - len(hiddenBots), "busiest": topBots, "hidden": hiddenBots},
		"tokens":        map[string]any{"today_in": tin, "today_out": tout, "today_cost": tcost, "month_in": monIn, "month_out": monOut, "month_cost": monCost},
		"series":        series,
		"health":        health,
		"api":           g.apiDashboard(days),
	}, nil
}

// leaveOut takes bots an admin left out of the dashboard out of each day's
// counts (the days are copies).
func leaveOut(days []chat.DayStats, hidden map[string]bool) {
	if len(hidden) == 0 {
		return
	}
	for i := range days {
		d := &days[i]
		for name := range hidden {
			d.BotMessages = max(0, d.BotMessages-d.Bots[name])
			delete(d.Bots, name)
		}
		for k, n := range d.BotConvs {
			name, conv, _ := strings.Cut(k, "/")
			if hidden[name] {
				d.Convs[conv] = max(0, d.Convs[conv]-n)
			}
		}
	}
}

// apiDashboard: API access at a glance (nil while it's off and unused).
func (g *Gateway) apiDashboard(days []chat.DayStats) map[string]any {
	today, week := days[len(days)-1], days[len(days)-7:]
	tokens := g.chat.AllAPITokens()
	weekSum := func(f func(chat.DayStats) int) int {
		t := 0
		for _, d := range week {
			t += f(d)
		}
		return t
	}
	requestsWeek := weekSum(func(d chat.DayStats) int { return d.APIRequests })
	if !g.apiOn() && requestsWeek == 0 && len(tokens) == 0 {
		return nil
	}
	byID := map[string]chat.APIToken{}
	for _, t := range tokens {
		byID[t.ID] = t
	}
	active := 0
	for _, c := range chat.TopCounts(week, func(d chat.DayStats) map[string]int { return d.APITokens }, 100000) {
		if c.N > 0 {
			active++
		}
	}
	posts := map[string]int{}
	for _, c := range chat.TopCounts(week, func(d chat.DayStats) map[string]int { return d.APIPosts }, 100000) {
		posts[c.ID] = c.N
	}
	busiest := []map[string]any{}
	for _, c := range chat.TopCounts(week, func(d chat.DayStats) map[string]int { return d.APITokens }, 5) {
		v := map[string]any{"id": c.ID, "requests": c.N, "posts": posts[c.ID]}
		if t, ok := byID[c.ID]; ok {
			v["name"], v["user"], v["agent"] = t.Name, t.User, g.chat.IsAgent(t.User)
		} else {
			v["revoked"] = true
		}
		busiest = append(busiest, v)
	}
	fails := map[string]int{}
	for _, c := range chat.TopCounts(week, func(d chat.DayStats) map[string]int { return d.WebhookFails }, 100000) {
		fails[c.ID] = c.N
	}
	agentMsgs := map[string]int{}
	for _, c := range chat.TopCounts(week, func(d chat.DayStats) map[string]int { return d.Agents }, 100000) {
		agentMsgs[c.ID] = c.N
	}
	agents := []map[string]any{}
	for _, a := range g.chat.Agents() {
		agents = append(agents, map[string]any{"user": a.User, "messages": agentMsgs[a.User], "webhook": a.Webhook != "", "webhook_fails": fails[a.User]})
	}
	return map[string]any{
		"on": g.apiOn(), "tokens": len(tokens), "active_week": active,
		"requests_today": today.APIRequests, "requests_week": requestsWeek,
		"completions_today": today.APICompletions, "completions_week": weekSum(func(d chat.DayStats) int { return d.APICompletions }),
		"agent_messages_today": today.AgentMessages, "agent_messages_week": weekSum(func(d chat.DayStats) int { return d.AgentMessages }),
		"limited_today": today.APILimited, "bad_auth_today": today.APIBadAuth,
		"bad_auth_week":   weekSum(func(d chat.DayStats) int { return d.APIBadAuth }),
		"webhook_ok_week": weekSum(func(d chat.DayStats) int { return d.WebhookOK }),
		"busiest":         busiest, "agents": agents,
	}
}

// adminSetDashboardHidden leaves a bot out of the dashboard, or puts it back.
func (g *Gateway) adminSetDashboardHidden(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot    string `json:"bot"`
		Hidden bool   `json:"hidden"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SetDashboardHidden(ctx, p.Bot, p.Hidden); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"bot": p.Bot, "hidden": p.Hidden}, nil
}
