package web

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// Connection limits (audit L9).

// uploadReadTime bounds reading an upload's body: a client that trickles
// bytes can't hold a connection open for hours.
const uploadReadTime = 3 * time.Minute

func bodyDeadline(w http.ResponseWriter, d time.Duration) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(d))
}

// maxStreamsPerUser caps live-update connections per person (each polls the
// database every few seconds). Past it, the person's oldest stream is
// closed rather than the new one refused: an old one is usually a tab left
// open, or a connection a proxy or a sleeping laptop dropped without saying
// so, and refusing the new one would leave the page they're looking at
// without updates.
const maxStreamsPerUser = 12

type streamCount struct {
	mu   sync.Mutex
	open map[string][]*liveStream
}

type liveStream struct{ stop context.CancelFunc }

// add registers a stream; stop ends it (when it has to make room).
func (s *streamCount) add(user string, stop context.CancelFunc) *liveStream {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		s.open = map[string][]*liveStream{}
	}
	list := s.open[user]
	for len(list) >= maxStreamsPerUser {
		list[0].stop()
		list = list[1:]
	}
	ls := &liveStream{stop: stop}
	s.open[user] = append(list, ls)
	return ls
}

func (s *streamCount) remove(user string, ls *liveStream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.open[user]
	for i, x := range list {
		if x == ls {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(s.open, user)
	} else {
		s.open[user] = list
	}
}

func (s *streamCount) count(user string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.open[user])
}
