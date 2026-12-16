package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/nifedotdevv/enodia/internal/hooks"
)

// processStart is when this process began running Go code. A hook's
// deadline counts from here.
var processStart = time.Now()

// hook runs `enodia hook <harness>`, which a harness's hooks run with the
// hook payload on stdin. It fails open: whatever happens, it prints
// nothing and exits 0 within hooks.Deadline of starting. It never exits 2,
// even for a usage error: Claude Code reads exit 2 from a PreToolUse hook
// as "block this tool call".
func hook(args []string, stdin io.Reader, stdout, stderr io.Writer, start time.Time) int {
	if len(args) != 1 || args[0] != hooks.HarnessClaudeCode {
		fmt.Fprintf(stderr, "usage: enodia hook %s  (run by Claude Code's hooks, with the payload on stdin)\n", hooks.HarnessClaudeCode)
		return 1
	}
	ctx, cancel := context.WithDeadline(context.Background(), start.Add(hooks.Deadline))
	defer cancel()
	done := make(chan []byte, 1)
	go func() {
		var out []byte
		defer func() {
			recover() // a bug in the hook must not stop the agent
			done <- out
		}()
		out, _ = hooks.ClaudeCode(ctx, stdin)
	}()
	select {
	case out := <-done:
		stdout.Write(out)
	case <-ctx.Done():
		// The daemon or stdin is too slow: give up. main exits now, and
		// the goroutine with it.
	}
	return 0
}
