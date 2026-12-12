//go:build !unix && !windows

package chat

func lockDir(string) (func(), error) { return func() {}, nil }
