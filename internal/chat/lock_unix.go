//go:build unix

package chat

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lockDir keeps a second server from opening the same data folder (which
// would interleave their journals). The lock goes when the process does.
func lockDir(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another server is using " + dir + " (stop it first)")
		}
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil // closing unlocks too
}
