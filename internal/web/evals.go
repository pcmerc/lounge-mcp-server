package web

// Bot evaluations (chat/evals.go): only a bot's creator and admins see,
// change and run its test sets.

import (
	"context"
	"encoding/json"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

func init() {
	methods["evalSets"] = (*Gateway).evalSets
	methods["evalSet"] = (*Gateway).evalSet
	methods["saveEvalSet"] = (*Gateway).saveEvalSet
	methods["deleteEvalSet"] = (*Gateway).deleteEvalSet
	methods["runEvalSet"] = (*Gateway).runEvalSet
	methods["stopEvalRun"] = (*Gateway).stopEvalRun
	methods["evalRuns"] = (*Gateway).evalRuns
	methods["evalRun"] = (*Gateway).evalRun
	setLimit("runEvalSet", 30, time.Hour)
	setLimit("saveEvalSet", 120, time.Hour)
}

// evalBot: the bot, if I may manage its evaluations.
func (g *Gateway) evalBot(ctx context.Context, me *chat.User, name string) (chat.Bot, *mcp.Error) {
	b, err := g.chat.Store().GetBot(ctx, name)
	if err != nil || !g.canManageBot(me, &b) {
		return chat.Bot{}, mcp.NewError(mcp.CodeNotFound, "There's no bot like that whose evaluations you can see.")
	}
	return b, nil
}

// evalSetFor: the set, if I may manage its bot.
func (g *Gateway) evalSetFor(ctx context.Context, me *chat.User, id string) (chat.EvalSet, *mcp.Error) {
	e, err := g.chat.EvalSet(id)
	if err != nil {
		return chat.EvalSet{}, mcp.NewError(mcp.CodeNotFound, "That evaluation set doesn't exist.")
	}
	if _, me2 := g.evalBot(ctx, me, e.Bot); me2 != nil {
		return chat.EvalSet{}, mcp.NewError(mcp.CodeNotFound, "That evaluation set doesn't exist.")
	}
	return e, nil
}

type evalSetRow struct {
	chat.EvalSet
	Last *chat.EvalRun `json:"last,omitempty"`
	Prev *chat.EvalRun `json:"prev,omitempty"`
}

func (g *Gateway) evalSets(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Bot string `json:"bot"`
	}
	_ = decode(raw, &p)
	if p.Bot != "" {
		if _, e := g.evalBot(ctx, me, p.Bot); e != nil {
			return nil, e
		}
	}
	bots := map[string]bool{} // which bots I may manage
	list, _ := g.chat.Store().ListBots(ctx)
	var mine []string
	for i := range list {
		if g.canManageBot(me, &list[i]) {
			bots[list[i].Name] = true
			mine = append(mine, list[i].Name)
		}
	}
	rows := []evalSetRow{}
	for _, e := range g.chat.EvalSets(p.Bot) {
		if !bots[e.Bot] {
			continue
		}
		row := evalSetRow{EvalSet: e}
		runs := g.chat.EvalRuns(e.ID, false)
		if len(runs) > 0 {
			row.Last = &runs[0]
		}
		if len(runs) > 1 {
			row.Prev = &runs[1]
		}
		rows = append(rows, row)
	}
	if mine == nil {
		mine = []string{}
	}
	return map[string]any{"sets": rows, "bots": mine}, nil
}

func (g *Gateway) evalSet(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	e, me2 := g.evalSetFor(ctx, me, p.ID)
	if me2 != nil {
		return nil, me2
	}
	return map[string]any{"set": e}, nil
}

func (g *Gateway) saveEvalSet(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Set chat.EvalSet `json:"set"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Set.ID != "" {
		old, e := g.evalSetFor(ctx, me, p.Set.ID)
		if e != nil {
			return nil, e
		}
		p.Set.Bot = old.Bot
	}
	if _, e := g.evalBot(ctx, me, p.Set.Bot); e != nil {
		return nil, e
	}
	if p.Set.Judge != "" { // a grader I can use (its model reads the replies)
		j, err := g.chat.Store().GetBot(ctx, p.Set.Judge)
		if err != nil || !g.chat.CanUseBot(me.ID, me.IsAdmin, &j) {
			return nil, badParams("Choose a bot you can use to grade the replies.")
		}
		if e := g.usableBot(ctx, me, j.Name); e != nil {
			return nil, e
		}
	}
	e, err := g.chat.SaveEvalSet(ctx, p.Set, me.ID)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"set": e}, nil
}

func (g *Gateway) deleteEvalSet(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.evalSetFor(ctx, me, p.ID); e != nil {
		return nil, e
	}
	if err := g.chat.DeleteEvalSet(ctx, p.ID); err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"ok": true}, nil
}

func (g *Gateway) runEvalSet(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	e, me2 := g.evalSetFor(ctx, me, p.ID)
	if me2 != nil {
		return nil, me2
	}
	if e2 := g.usableBot(ctx, me, e.Bot); e2 != nil {
		return nil, e2
	}
	run, err := g.chat.StartEvalRun(ctx, e.ID, *me)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"run": run}, nil
}

func (g *Gateway) stopEvalRun(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		SetID string `json:"set_id"`
		RunID string `json:"run_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.evalSetFor(ctx, me, p.SetID); e != nil {
		return nil, e
	}
	if _, err := g.chat.EvalRun(p.SetID, p.RunID); err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That run doesn't exist.")
	}
	return map[string]any{"stopped": g.chat.StopEvalRun(p.RunID)}, nil
}

func (g *Gateway) evalRuns(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		SetID string `json:"set_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.evalSetFor(ctx, me, p.SetID); e != nil {
		return nil, e
	}
	runs := g.chat.EvalRuns(p.SetID, false)
	if runs == nil {
		runs = []chat.EvalRun{}
	}
	return map[string]any{"runs": runs}, nil
}

func (g *Gateway) evalRun(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		SetID string `json:"set_id"`
		RunID string `json:"run_id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if _, e := g.evalSetFor(ctx, me, p.SetID); e != nil {
		return nil, e
	}
	r, err := g.chat.EvalRun(p.SetID, p.RunID)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That run doesn't exist.")
	}
	return map[string]any{"run": r}, nil
}
