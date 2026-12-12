package chat

// Push notifications: the server's VAPID key pair (made once, kept with the
// encrypted settings) and each person's browser subscriptions (one per
// browser that said yes). The web package decides when to send.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/webpush"
)

const (
	pushKeysSetting = "push.vapid"
	pushSubsPrefix  = "push.sub."
	maxPushSubs     = 10 // browsers per person
)

var pushMu sync.Mutex

// PushSub is one browser that gets notifications.
type PushSub struct {
	// Device is the sign-in it belongs to: signing that device out stops its
	// notifications. Empty for subscriptions made before this was kept.
	Device string `json:"device,omitempty"`
	webpush.Subscription
	Agent     string    `json:"agent,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// PushKeys returns the server's VAPID keys, making them the first time.
func (s *Service) PushKeys(ctx context.Context) (webpush.Keys, error) {
	if raw := s.CachedSetting(pushKeysSetting); raw != "" {
		var k webpush.Keys
		if json.Unmarshal([]byte(raw), &k) == nil && k.Public != "" {
			return k, nil
		}
	}
	pushMu.Lock()
	defer pushMu.Unlock()
	s.forgetSettings()
	if raw := s.CachedSetting(pushKeysSetting); raw != "" {
		var k webpush.Keys
		if json.Unmarshal([]byte(raw), &k) == nil && k.Public != "" {
			return k, nil
		}
	}
	k, err := webpush.NewKeys()
	if err != nil {
		return k, err
	}
	b, _ := json.Marshal(k)
	if err := s.store.SetSetting(ctx, pushKeysSetting, string(b)); err != nil {
		return k, err
	}
	s.forgetSettings()
	return k, nil
}

// PushSubs lists someone's subscribed browsers.
func (s *Service) PushSubs(userID string) []PushSub {
	var subs []PushSub
	if raw := s.CachedSetting(pushSubsPrefix + userID); raw != "" {
		_ = json.Unmarshal([]byte(raw), &subs)
	}
	return subs
}

func (s *Service) savePushSubs(ctx context.Context, userID string, subs []PushSub) error {
	v := ""
	if len(subs) > 0 {
		b, _ := json.Marshal(subs)
		v = string(b)
	}
	if err := s.store.SetSetting(ctx, pushSubsPrefix+userID, v); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// AddPushSub saves a browser's subscription (again, if it's there already).
func (s *Service) AddPushSub(ctx context.Context, userID string, sub webpush.Subscription, agent, device string) error {
	if err := sub.Check(); err != nil {
		return inputErr("%v", err)
	}
	pushMu.Lock()
	defer pushMu.Unlock()
	subs := []PushSub{}
	for _, old := range s.PushSubs(userID) {
		if old.Endpoint != sub.Endpoint {
			subs = append(subs, old)
		}
	}
	subs = append(subs, PushSub{Subscription: sub, Agent: agent, Device: device, CreatedAt: time.Now().UTC()})
	if len(subs) > maxPushSubs {
		subs = subs[len(subs)-maxPushSubs:]
	}
	return s.savePushSubs(ctx, userID, subs)
}

// RemovePushSub forgets a browser ("" = all of them).
func (s *Service) RemovePushSub(ctx context.Context, userID, endpoint string) error {
	pushMu.Lock()
	defer pushMu.Unlock()
	subs := []PushSub{}
	for _, old := range s.PushSubs(userID) {
		if endpoint != "" && old.Endpoint != endpoint {
			subs = append(subs, old)
		}
	}
	return s.savePushSubs(ctx, userID, subs)
}

// RemovePushSubsOf forgets the browsers of signed-out devices: keep says
// which sign-ins are still live.
func (s *Service) RemovePushSubsOf(ctx context.Context, userID string, keep func(device string) bool) error {
	pushMu.Lock()
	defer pushMu.Unlock()
	all := s.PushSubs(userID)
	subs := []PushSub{}
	for _, old := range all {
		if old.Device == "" || keep(old.Device) {
			subs = append(subs, old)
		}
	}
	if len(subs) == len(all) {
		return nil
	}
	return s.savePushSubs(ctx, userID, subs)
}

func pushSetting(name string) bool {
	return name == pushKeysSetting || strings.HasPrefix(name, pushSubsPrefix)
}
