//go:build !(linux || darwin || freebsd || netbsd || openbsd)

package media

// diskSpace can't read the free space here, so CheckSpace allows every save.
func diskSpace(string) (free, total int64, ok bool) { return 0, 0, false }
