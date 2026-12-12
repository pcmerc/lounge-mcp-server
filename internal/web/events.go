package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"mcpserver/internal/chat"
)

// streamPing is how often an idle stream says it's still there (the page
// reconnects after about three missed).
var streamPing = 20 * time.Second

// handleEvents streams a conversation's new messages and typing indicators
// as server-sent events. Messages come from the store by seq, so a client
// that reconnects with ?after=<last seq> misses nothing, and messages written
// by other server processes show up within the poll interval.
func (g *Gateway) handleEvents(w http.ResponseWriter, r *http.Request, me *chat.User) {
	convID := r.URL.Query().Get("conversation_id")
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if id := r.Header.Get("Last-Event-ID"); id != "" { // browser auto-reconnect
		if n, err := strconv.ParseInt(id, 10, 64); err == nil && n > after {
			after = n
		}
	}
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	conv, e := g.readable(ctx, me, convID)
	if e != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": e.Message})
		return
	}
	ls := g.streams.add(me.ID, stop) // may close this person's oldest stream
	defer g.streams.remove(me.ID, ls)

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	events, cancel := g.chat.Subscribe(conv.ID)
	defer cancel()
	// People, bots or settings changed: the page reloads its directory. Only
	// the new version is sent; the page fetches what it may see itself.
	dir, cancelDir := g.chat.SubscribeDirectory()
	defer cancelDir()

	send := func(event string, id int64, v any) error {
		b, _ := json.Marshal(v)
		if id > 0 {
			fmt.Fprintf(w, "id: %d\n", id)
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return err
		}
		return rc.Flush()
	}
	catchUp := func() error {
		for {
			msgs, err := g.chat.Store().ListMessages(ctx, conv.ID, chat.MessageQuery{AfterSeq: after, IncludeTools: true, Limit: 200})
			if err != nil {
				return err
			}
			for _, m := range msgs {
				if err := send("message", m.Seq, m); err != nil {
					return err
				}
				after = m.Seq
			}
			if len(msgs) < 200 {
				return nil
			}
		}
	}

	fmt.Fprint(w, "retry: 1500\n\n") // reconnect quickly when the stream ends
	if err := send("ready", 0, map[string]any{"conversation_id": conv.ID}); err != nil {
		return
	}
	if err := catchUp(); err != nil {
		return
	}
	poll := time.NewTicker(5 * time.Second)
	defer poll.Stop()
	// A ping the page sees (not a comment): if pings stop arriving, the page
	// knows the connection died quietly and opens a new one.
	ping := time.NewTicker(streamPing)
	defer ping.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			var err error
			switch ev.Type {
			case "message":
				err = catchUp() // read from the store so order and seq are exact
			case "typing":
				err = send("typing", 0, ev)
			case chat.MessageEdited:
				if ev.Message != nil {
					err = send("edited", 0, ev.Message)
				}
			case chat.PreviewAdded:
				if ev.Message != nil {
					err = send("preview", 0, map[string]any{"conversation_id": conv.ID, "message_id": ev.Message.ID, "data": ev.Message.Data})
				}
			case chat.PinsChanged:
				err = send("pins", 0, map[string]any{"conversation_id": conv.ID})
			case chat.PollChanged:
				if ev.Message != nil {
					p, _ := chat.PollOf(*ev.Message)
					err = send("poll", 0, map[string]any{"conversation_id": conv.ID, "message_id": ev.Message.ID, "poll": p})
				}
			case chat.ReactionsChanged:
				if ev.Message != nil {
					err = send("reactions", 0, map[string]any{"conversation_id": conv.ID, "message_id": ev.Message.ID, "reactions": chat.ReactionsOf(*ev.Message)})
				}
			case chat.DraftEventType:
				err = send("draft", 0, map[string]any{"bot": ev.Bot, "name": ev.Name, "text": ev.Text, "cut": ev.Cut, "active": ev.Active, "thread": ev.Thread})
			case chat.CodeEventType: // the code session changed (code.go); the panel asks for what's new
				err = send("code", 0, map[string]any{"conversation_id": conv.ID, "what": ev.Activity, "active": ev.Active, "name": ev.Name})
			case chat.ReadMoved: // people who share it, for people who share theirs
				if ev.User != me.ID && !g.chat.Private(me.ID) {
					err = send("read", 0, map[string]any{"conversation_id": conv.ID, "user": ev.User, "seq": ev.Seq})
				}
			case chat.SummaryUpdated: // the panel asks for what's there (summaries.go)
				err = send("summary", 0, map[string]any{"conversation_id": conv.ID})
			case chat.MessagesRemoved:
				err = send("removed", 0, map[string]any{"conversation_id": conv.ID, "message_ids": ev.MessageIDs})
			case "deleted":
				_ = send("gone", 0, map[string]string{"conversation_id": conv.ID, "reason": "deleted"})
				return
			}
			if err != nil {
				return
			}
		case ev, ok := <-dir:
			if !ok {
				return
			}
			if send("directory", 0, map[string]string{"version": ev.Name}) != nil {
				return
			}
		case <-poll.C:
			if gone, reason := g.gone(ctx, me, conv.ID); gone {
				_ = send("gone", 0, map[string]string{"conversation_id": conv.ID, "reason": reason})
				return
			}
			if catchUp() != nil {
				return
			}
		case <-ping.C:
			if send("ping", 0, map[string]int64{"seq": after}) != nil {
				return
			}
		}
	}
}

// gone reports whether the viewer has lost the conversation, and why:
// "deleted", or "removed" (they left or were removed from a private one).
// Store errors don't count, so a database hiccup doesn't close the stream.
func (g *Gateway) gone(ctx context.Context, me *chat.User, convID string) (bool, string) {
	c, err := g.chat.Store().GetConversation(ctx, convID)
	switch {
	case errors.Is(err, chat.ErrNotFound):
		return true, "deleted"
	case err != nil:
		return false, ""
	case !canRead(me, &c):
		return true, "removed"
	}
	return false, ""
}
