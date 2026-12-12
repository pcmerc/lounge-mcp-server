package chat

// Muting: a person can mute a conversation for a while (an hour, a day, a
// week) or until they unmute it. Muted conversations send them no push
// notifications or emails, and the sidebar doesn't mark them as new. Mentions
// are muted too: muting means "not now".

import (
	"context"
	"time"
)

// maxMute is the longest timed mute; longer means "until I unmute it".
const maxMute = 366 * 24 * time.Hour

// SetMute mutes a conversation for d (0: until unmuted), or unmutes it.
func (s *Service) SetMute(ctx context.Context, userID, convID string, on bool, d time.Duration) error {
	key := userID + "/" + convID
	if !on {
		if _, ok := s.recGet(recMute, key); !ok {
			return nil
		}
		return s.recDel(ctx, recMute, key)
	}
	if d < 0 || d > maxMute {
		return inputErr("mute for up to a year, or until you unmute it")
	}
	until := ""
	if d > 0 {
		until = time.Now().UTC().Add(d).Format(time.RFC3339)
	}
	return s.recPut(ctx, recMute, key, until)
}

// Mutes lists a person's muted conversations: id → until ("" for until
// unmuted). Mutes that ran out are left out.
func (s *Service) Mutes(userID string) map[string]string {
	out := map[string]string{}
	now := time.Now()
	for k, v := range s.recEntries(recMute, userID+"/") {
		if muteActive(v, now) {
			out[k[len(userID)+1:]] = v
		}
	}
	return out
}

// Muted reports whether a person has muted a conversation right now.
func (s *Service) Muted(userID, convID string) bool {
	v, ok := s.recGet(recMute, userID+"/"+convID)
	return ok && muteActive(v, time.Now())
}

func muteActive(until string, now time.Time) bool {
	if until == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, until)
	return err == nil && now.Before(t)
}
