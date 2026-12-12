package tools

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"mcpserver/internal/ids"
)

// Builtins returns the in-process tools registered at startup.
func Builtins() []Tool {
	return []Tool{
		&FuncTool{
			ToolName: "echo",
			Desc:     "Return the arguments joined by spaces.",
			ArgsHelp: "Words to echo back",
			Fn: func(_ context.Context, args []string) (string, error) {
				return strings.Join(args, " "), nil
			},
		},
		&FuncTool{
			ToolName: "word_count",
			Desc:     "Count words, lines and characters in the given text.",
			ArgsHelp: "Text to count (multiple args are joined with spaces)",
			Fn: func(_ context.Context, args []string) (string, error) {
				text := strings.Join(args, " ")
				lines := 0
				if text != "" {
					lines = strings.Count(text, "\n") + 1
				}
				return fmt.Sprintf("words: %d\nlines: %d\ncharacters: %d",
					len(strings.Fields(text)), lines, utf8.RuneCountInString(text)), nil
			},
		},
		&FuncTool{
			ToolName: "current_time",
			Desc:     "Current date and time, optionally in an IANA time zone such as America/Los_Angeles.",
			ArgsHelp: "Optional: [time zone]",
			Fn: func(_ context.Context, args []string) (string, error) {
				loc := time.UTC
				if len(args) > 0 && args[0] != "" {
					l, err := time.LoadLocation(args[0])
					if err != nil {
						return "", fmt.Errorf("unknown time zone %q", args[0])
					}
					loc = l
				}
				return time.Now().In(loc).Format(time.RFC3339), nil
			},
		},
		&FuncTool{
			ToolName: "uuid",
			Desc:     "Generate a random v4 UUID.",
			NoArgs:   true,
			Fn: func(context.Context, []string) (string, error) {
				return ids.New(), nil
			},
		},
	}
}
