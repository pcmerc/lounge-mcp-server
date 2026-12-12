//go:build !linux

package web

func fsInfo(dir string) (kind string, free, total int64, ok bool) { return "", 0, 0, false }
