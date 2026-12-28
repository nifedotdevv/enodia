package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeClaude stands in for Claude Code: it records its arguments and what
// Enodia would have left behind, and does some work in a subagent's
// worktree.
const fakeClaude = `#!/bin/sh
if [ "$1" = --version ]; then echo fake; exit 0; fi
printf '%s\n' "$@" >"$GATE_TEST_REC/args"
ls -A "$XDG_RUNTIME_DIR" >"$GATE_TEST_REC/runtime"
for f in .claude/settings.local.json .mcp.json; do
	if [ -e "$f" ]; then echo "$f"; fi
done >"$GATE_TEST_REC/installed"
git config --get enodia.enforce >"$GATE_TEST_REC/enforce"
git worktree add -q -b worktree-agent-a .claude/worktrees/agent-a
echo part >.claude/worktrees/agent-a/NOTES.md
`

// TestRunWorktreeWithout: the control arm installs nothing and never runs
// enodia (no hooks, no MCP server, no daemon socket), and still launches
// worktree subagents and merges their work.
func TestRunWorktreeWithout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	tmp := t.TempDir()
	rec := filepath.Join(tmp, "rec")
	write := func(name, script string) string {
		path := filepath.Join(tmp, name)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	write("claude", fakeClaude)
	enodia := write("enodia", "#!/bin/sh\necho \"$@\" >>\"$GATE_TEST_REC/enodia\"\n")
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GATE_TEST_REC", rec)

	out := filepath.Join(tmp, "out")
	info, err := Run(out, enodia, "haiku", Landing, "worktree-without", time.Minute, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	if info.Enodia || info.Enforce != "" || info.ExitCode != 0 || !slices.Equal(info.Tools, Tools) {
		t.Errorf("run info %+v", info)
	}
	for _, name := range []string{"enodia", "installed", "runtime", "enforce"} {
		if got := read(filepath.Join(rec, name)); got != "" {
			t.Errorf("%s: %q, want nothing", name, got)
		}
	}
	args := read(filepath.Join(rec, "args"))
	if strings.Contains(args, "--mcp-config") || strings.Contains(args, "mcp__") || !strings.Contains(args, AgentType) {
		t.Errorf("claude's arguments:\n%s", args)
	}
	if in := read(filepath.Join(out, "integration.json")); !strings.Contains(in, `"worktree-agent-a"`) || read(filepath.Join(out, "repo", "NOTES.md")) != "part\n" {
		t.Errorf("the worktree was not merged: %s", in)
	}
}
