package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/nifedotdevv/enodia/internal/mcp"
)

// mcpServer runs `enodia mcp`: Enodia's MCP server on stdin and stdout,
// started by Claude Code from .mcp.json. It talks to the daemon of the
// repository holding its folder; without one, each tool fails at once.
func mcpServer(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "enodia mcp takes no arguments\n\n%s", usage)
		return 2
	}
	cwd, err := mcp.WorkingDir()
	if err != nil {
		fmt.Fprintf(stderr, "enodia mcp: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := &mcp.Server{Version: version, Cwd: cwd, Dial: mcp.DialFrom}
	if err := s.Serve(ctx, stdin, stdout); err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, "enodia mcp: %v\n", err)
		return 1
	}
	return 0
}
