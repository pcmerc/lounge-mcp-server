// Package mcpserver holds assets embedded into the binary.
package mcpserver

import (
	"embed"
	"io/fs"
)

//go:embed prompts/*.txt
var embeddedPrompts embed.FS

// DefaultPrompts returns the prompt templates compiled into the binary.
// They are used when no prompts directory exists on disk.
func DefaultPrompts() fs.FS {
	sub, err := fs.Sub(embeddedPrompts, "prompts")
	if err != nil {
		panic(err)
	}
	return sub
}
