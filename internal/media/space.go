package media

import (
	"errors"
	"fmt"
)

// The media disk keeps a free-space floor: nothing new is saved once less
// than MinFree, or MinFreePercent of the disk, would be left, whichever is
// more. Admins see the free space on the dashboard.
var (
	MinFree        int64   = 1 << 30
	MinFreePercent float64 = 5
)

// ErrLowSpace is returned when the media disk is nearly full.
var ErrLowSpace = errors.New("the server is running out of disk space, so nothing new can be saved; ask an admin to free some up")

// CheckSpace says whether need more bytes can be saved and still leave the
// floor free. Where the free space can't be read, it allows it.
func (s *Store) CheckSpace(need int64) error {
	free, total, ok := diskSpace(s.dir)
	if !ok || total <= 0 {
		return nil
	}
	floor := max(MinFree, int64(float64(total)*MinFreePercent/100))
	if free-need < floor {
		return fmt.Errorf("%w (%d MB free)", ErrLowSpace, free>>20)
	}
	return nil
}

// Space reports the media disk's free and total bytes (ok is false where
// they can't be read).
func (s *Store) Space() (free, total int64, ok bool) {
	return diskSpace(s.dir)
}
