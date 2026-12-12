//go:build linux

package web

import "syscall"

// fsInfo: what kind of filesystem a folder is on, and its space.
func fsInfo(dir string) (kind string, free, total int64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return "", 0, 0, false
	}
	switch uint32(st.Type) {
	case 0x6969:
		kind = "nfs"
	case 0xFE534D42:
		kind = "smb"
	case 0xFF534D42:
		kind = "cifs"
	case 0x65735546:
		kind = "fuse"
	case 0x01021994:
		kind = "tmpfs"
	case 0x794c7630:
		kind = "overlay"
	default:
		kind = "local"
	}
	return kind, int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize), true
}
