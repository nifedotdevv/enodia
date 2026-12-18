// Command enodia is the CLI for Enodia, a coordination layer for parallel
// AI coding agents.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

const version = "0.0.1-dev"

const usage = `enodia: coordination layer for parallel AI coding agents

Usage:
  enodia <command> [arguments]

Commands:
  init               check git and create the claims log in this repository
  up                 start the daemon for this repository in the background
    --foreground       run attached instead, printing each result; Ctrl-C stops
  down               stop the daemon for this repository
  status             show agents, overlaps, conflicts and claims
    --json             print JSON, for scripts
    --check            exit 1 if any conflicts exist
  claim <file>...    claim files for the agent whose worktree this is;
                     claims inform other agents and never block an edit
    --release          release your explicit claims on them instead
  install <harness>  install hooks and MCP config for a harness
  hook claude-code   run by Claude Code's hooks, with the payload on stdin;
                     always exits 0, within 200 ms
  doctor             check that this machine and repository are ready
  version            print the version
  help               show this help

Exit codes: 0 ok, 1 failure (or conflicts with status --check, or a file
claim could not claim or release), 2 usage error, 3 no daemon running for
this repository.

Settings, read from git config when the daemon starts:
  enodia.base                 branch agents start from (default: main)
  enodia.includeBaseWorktree  count a worktree on the base branch as an agent (default: false)
`

// exitNotRunning: status found no daemon for the repository.
const exitNotRunning = 3

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// cli is one command invocation: where it runs and where it writes.
type cli struct {
	git            *gitx.Git
	dir            string // a folder in the repository; "." from main
	stdout, stderr io.Writer
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	c := &cli{git: gitx.New(), dir: ".", stdout: stdout, stderr: stderr}
	switch cmd := args[0]; cmd {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	case "version", "--version":
		fmt.Fprintln(stdout, "enodia", version)
		return 0
	case "doctor":
		return doctor(stdout)
	case "up":
		return c.up(args[1:])
	case "down":
		return c.down(args[1:])
	case "status":
		return c.status(args[1:])
	case "hook":
		return hook(args[1:], os.Stdin, stdout, stderr, processStart)
	case "init":
		return c.initRepo(args[1:])
	case "claim":
		return c.claim(args[1:])
	case "install":
		if len(args) < 2 {
			fmt.Fprintf(stderr, "enodia %s: missing argument\n\n%s", cmd, usage)
			return 2
		}
		return notImplemented(cmd, stderr)
	default:
		fmt.Fprintf(stderr, "enodia: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

func notImplemented(cmd string, stderr io.Writer) int {
	fmt.Fprintf(stderr, "enodia %s: not implemented yet\n", cmd)
	return 1
}

// doctor checks the environment and prints one ✓/✗ line per check.
func doctor(stdout io.Writer) int {
	ctx := context.Background()
	g := gitx.New()
	ok := true

	v, err := g.Version(ctx)
	switch {
	case err != nil:
		fmt.Fprintf(stdout, "✗ could not run git: %v\n", err)
		ok = false
	case !v.AtLeast(gitx.MinVersion):
		fmt.Fprintf(stdout, "✗ git %s is too old; need %s or newer\n", v, gitx.MinVersion)
		ok = false
	default:
		fmt.Fprintf(stdout, "✓ git %s (need %s+)\n", v, gitx.MinVersion)
	}

	top, err := g.Run(ctx, ".", "rev-parse", "--show-toplevel")
	if err != nil {
		fmt.Fprintln(stdout, "✗ current folder is not inside a git repository")
		ok = false
	} else {
		fmt.Fprintf(stdout, "✓ inside git repository %s\n", strings.TrimSpace(string(top)))
	}

	if !ok {
		return 1
	}
	return 0
}
