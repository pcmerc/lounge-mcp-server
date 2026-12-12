//go:build !unix

package chat

func lockDir(string) (func(), error) { return func() {}, nil }
