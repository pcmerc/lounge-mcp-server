package chat

// Pinned messages (per conversation, seen by everyone in it) and saved
// messages (per person, private). Both keep a short copy of the message, so
// the list reads right even when the message is far back.

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxPins     = 50
	maxSaved    = 500
	PinsChanged = "pins" // live event type
)

// Pin is a pinned or saved message.
type Pin struct {
	ReplyRef                 // the message: id, author, excerpt, seq
	ConversationID string    `json:"conversation_id"`
	By             string    `json:"by,omitempty"` // who pinned it
	At             time.Time `json:"at"`
	CreatedAt      time.Time `json:"created_at"` // when the message was written
}

var pinLock sync.Mutex

// pins reads the Pin records under a key prefix, newest first.
func (s *Service) pins(kind, prefix string) []Pin {
	var out []Pin
	for _, v := range s.recList(kind, prefix) {
		var p Pin
		if jsonUnmarshal(v, &p) == nil && p.ID != "" {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

func pinOf(m Message, by string) Pin {
	r := replyData(m)
	if IsEncrypted(m) {
		r.Excerpt = E2EPlaceholder
	}
	return Pin{ReplyRef: r, ConversationID: m.ConversationID, By: by, At: time.Now().UTC(), CreatedAt: m.CreatedAt}
}

// Pins lists a conversation's pinned messages, newest pin first.
func (s *Service) Pins(convID string) []Pin { return s.pins(recPin, convID+"/") }

// SetPinned pins or unpins a message for everyone in the conversation.
func (s *Service) SetPinned(ctx context.Context, convID, msgID, by string, pinned bool) ([]Pin, error) {
	pinLock.Lock()
	defer pinLock.Unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	if err := writable(&conv); err != nil {
		return nil, err
	}
	key := convID + "/" + msgID
	_, had := s.recGet(recPin, key)
	if pinned {
		m, err := s.store.GetMessage(ctx, convID, msgID)
		if err != nil {
			return nil, err
		}
		if m.Kind != MsgMessage {
			return nil, inputErr("only messages can be pinned")
		}
		if !had && len(s.Pins(convID)) >= maxPins {
			return nil, inputErr("a conversation can have %d pinned messages; unpin one first", maxPins)
		}
		if err := s.recPut(ctx, recPin, key, jsonString(pinOf(m, by))); err != nil {
			return nil, err
		}
	} else {
		if !had {
			return s.Pins(convID), nil
		}
		if err := s.recDel(ctx, recPin, key); err != nil {
			return nil, err
		}
	}
	s.hub.Publish(Event{Type: PinsChanged, ConversationID: convID})
	return s.Pins(convID), nil
}

// Saved lists a person's saved messages, newest first.
func (s *Service) Saved(userID string) []Pin { return s.pins(recSaved, userID+"/") }

// SetSaved saves a message for a person, or takes it off their list.
// Callers check that they can read the conversation.
func (s *Service) SetSaved(ctx context.Context, userID, convID, msgID string, saved bool) ([]Pin, error) {
	pinLock.Lock()
	defer pinLock.Unlock()
	key := userID + "/" + convID + "/" + msgID
	if !saved {
		if err := s.recDel(ctx, recSaved, key); err != nil {
			return nil, err
		}
		return s.Saved(userID), nil
	}
	m, err := s.store.GetMessage(ctx, convID, msgID)
	if err != nil {
		return nil, err
	}
	if err := s.recPut(ctx, recSaved, key, jsonString(pinOf(m, ""))); err != nil {
		return nil, err
	}
	list := s.Saved(userID)
	for len(list) > maxSaved { // the oldest go
		old := list[len(list)-1]
		_ = s.recDel(ctx, recSaved, userID+"/"+old.ConversationID+"/"+old.ID)
		list = list[:len(list)-1]
	}
	return list, nil
}

// unpinDeleted drops deleted messages from their conversation's pins.
func (s *Service) unpinDeleted(ctx context.Context, convID string, msgIDs []string) {
	pinLock.Lock()
	defer pinLock.Unlock()
	changed := false
	for _, id := range msgIDs {
		if _, ok := s.recGet(recPin, convID+"/"+id); ok {
			_ = s.recDel(ctx, recPin, convID+"/"+id)
			changed = true
		}
	}
	if changed {
		s.hub.Publish(Event{Type: PinsChanged, ConversationID: convID})
	}
}

// forgetConversationRecords removes what's kept about a deleted conversation.
func (s *Service) forgetConversationRecords(ctx context.Context, convID string) {
	_ = s.recDelPrefix(ctx, recTranslation, convID+"/") // translate.go
	s.forgetRoomWatches(ctx, convID)                    // feeds and watchers (watchers.go)
	_ = s.recDelPrefix(ctx, recPin, convID+"/")
	_ = s.recDel(ctx, recE2EConv, convID)
	_ = s.recDelPrefix(ctx, recRead, convID+"/")
	_ = s.recDelPrefix(ctx, recEmbed, convID+"/")
	_ = s.recDelPrefix(ctx, recSummary, convID+"/") // summaries.go
	s.forgetConversationActivity(ctx, convID)
	_ = s.recDelPrefix(ctx, recMod, convID+"/")
	_ = s.recDelPrefix(ctx, recRemoved, convID+"/")
	_ = s.recDel(ctx, recKeep, convID)
	_ = s.recDel(ctx, recConsole, convID)
	s.forgetConsoleFiles(convID)
	s.forgetConvDocs(ctx, convID)   // ingest.go
	s.forgetConvImages(ctx, convID) // pictures.go
	for k := range s.recEntries(recMute, "") {
		if strings.HasSuffix(k, "/"+convID) {
			_ = s.recDel(ctx, recMute, k)
		}
	}
	for _, sc := range s.Schedules(convID) {
		_ = s.recDel(ctx, recSchedule, sc.ID)
	}
}

// forgetUserRecords removes what's kept for a deleted account.
func (s *Service) forgetUserRecords(ctx context.Context, userID string) {
	s.forgetUserConnections(ctx, userID)  // connected apps (connectors.go)
	_ = s.recDel(ctx, recUIPrefs, userID) // language settings (translate.go)
	_ = s.recDel(ctx, recAlerts, userID)  // keyword alerts (alerts.go)
	s.forgetUserMemory(ctx, userID)       // their memory (usermemory.go)
	s.forgetMyDocs(ctx, userID)           // their own documents (collections.go)
	s.forgetLab(ctx, userID)              // their document lab (doclab.go)
	s.forgetSpending(ctx, userID)         // their spending (spending.go)
	s.forgetAgent(ctx, userID)            // an agent account's records, or an owner's agents (agentmgmt.go)
	alerts.mu.Lock()
	alerts.built = false
	alerts.mu.Unlock()
	_ = s.recDelPrefix(ctx, recSaved, userID+"/")
	_ = s.recDel(ctx, recE2EKey, userID)
	_ = s.recDelPrefix(ctx, recMute, userID+"/")
	_ = s.recDel(ctx, recPrivate, userID)
	_ = s.recDelPrefix(ctx, recAct, userID+"/")
	s.forgetSSOLinks(ctx, userID)
	s.forgetUserPlugins(ctx, userID) // (before their skills: it knows which are its own)
	s.forgetUserSkills(ctx, userID)
	s.revokeUserTokens(ctx, userID) // and its agent record
	_ = s.recDel(ctx, recActSeen, userID)
	for _, kind := range []string{recMod, recRemoved} {
		for k := range s.recEntries(kind, "") {
			if strings.HasSuffix(k, "/"+userID) {
				_ = s.recDel(ctx, kind, k)
			}
		}
	}
	for k := range s.recEntries(recRead, "") {
		if strings.HasSuffix(k, "/"+userID) {
			_ = s.recDel(ctx, recRead, k)
		}
	}
}
