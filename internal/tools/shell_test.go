package tools

import (
	"context"
	"os"
	"strings"
	"testing"
)

// The audit's M8: shell tools see none of the server's secrets, and a
// model's arguments can't switch on options.
func TestShellToolHardening(t *testing.T) {
	os.Setenv("MCP_SESSION_SECRET", "do-not-leak-0123456789abcdef0123")
	os.Setenv("TOOL_REGION", "eu-west")
	defer os.Unsetenv("MCP_SESSION_SECRET")
	envTool := &ShellTool{ToolName: "show_env", Command: "env", Env: []string{"TOOL_REGION", "MODE=safe"}}
	res, err := envTool.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Output, "do-not-leak") || !strings.Contains(res.Output, "TOOL_REGION=eu-west") || !strings.Contains(res.Output, "MODE=safe") {
		t.Fatalf("environment:\n%s", res.Output)
	}
	echo := &ShellTool{ToolName: "say", Command: "echo", AllowArgs: true}
	if _, err := echo.Run(context.Background(), []string{"-e", "x"}); err == nil {
		t.Fatal("option accepted")
	}
	if _, err := echo.Run(context.Background(), []string{"$(id)"}); err == nil {
		t.Fatal("odd characters accepted")
	}
	if res, err := echo.Run(context.Background(), []string{"hello", "world 2"}); err != nil || strings.TrimSpace(res.Output) != "hello world 2" {
		t.Fatalf("plain words: %q %v", res.Output, err)
	}
	opts := &ShellTool{ToolName: "say2", Command: "echo", AllowArgs: true, AllowOptions: true}
	if _, err := opts.Run(context.Background(), []string{"-n", "x"}); err != nil {
		t.Fatalf("allow_options ignored: %v", err)
	}
}
