//go:build windows

package chat

import (
	"errors"
	"path/filepath"
	"syscall"
)

// lockDir keeps a second server from opening the same data folder (which
// would interleave their journals). Windows has no flock: the lock file is
// held open with no sharing allowed, so a second open fails until this
// process closes it or exits.
func lockDir(dir string) (func(), error) {
	name, err := syscall.UTF16PtrFromString(filepath.Join(dir, "lock"))
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, // no sharing: the lock
		nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		const errorSharingViolation = syscall.Errno(32)
		if errors.Is(err, errorSharingViolation) {
			return nil, errors.New("another server is using " + dir + " (stop it first)")
		}
		return nil, err
	}
	return func() { _ = syscall.CloseHandle(h) }, nil
}
