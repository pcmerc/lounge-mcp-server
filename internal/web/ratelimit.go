package web

import (
	"sync"
	"time"

	"mcpserver/internal/chat"
)

// Per-person limits on actions that are cheap to repeat, so one runaway
// script (or a stuck key) can't flood a room or keep the server busy. They
// are far above what anyone does by hand.
var actionLimits = map[string]struct {
	max    int
	window time.Duration
}{
	"send":           {120, time.Minute},
	"sendEncrypted":  {120, time.Minute},
	"react":          {120, time.Minute},
	"votePoll":       {60, time.Minute},
	"createPoll":     {20, 10 * time.Minute},
	"pinMessage":     {30, time.Minute},
	"saveMessage":    {60, time.Minute},
	"editMessage":    {60, time.Minute},
	"saveSchedule":   {30, 10 * time.Minute},
	"runScheduleNow": {10, 10 * time.Minute},
	"markRead":       {240, time.Minute},
	"setMute":        {30, time.Minute},
	"setPrivacy":     {20, time.Minute},
	"rewrapE2EKey":   {10, 10 * time.Minute},
	"getThread":      {120, time.Minute},
	"myActivity":     {60, time.Minute},
	"saveSkill":      {30, time.Minute},
	"shareSkill":     {20, time.Minute},
	"checkFacts":     {10, 10 * time.Minute},
	"codeUndo":       {30, time.Minute},
	"codeDecide":     {60, time.Minute},
}

type actionLimiter struct {
	mu sync.Mutex
	l  map[string]*limiter
}

// limitHit counts one call of method by the person and reports whether it's
// one too many.
func (g *Gateway) limitHit(me *chat.User, method string) bool {
	spec, ok := actionLimits[method]
	if !ok {
		return false
	}
	g.actions.mu.Lock()
	if g.actions.l == nil {
		g.actions.l = map[string]*limiter{}
	}
	l := g.actions.l[method]
	if l == nil {
		l = &limiter{failures: map[string][]time.Time{}, max: spec.max, window: spec.window}
		g.actions.l[method] = l
	}
	g.actions.mu.Unlock()
	if l.blocked(me.ID) {
		return true
	}
	l.fail(me.ID) // counts the call
	return false
}
