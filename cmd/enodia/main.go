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
  init               set up Enodia storage in this repository
  up                 start the daemon
  status             show agents, branches, claims and conflicts
  claim <path>       claim a file for the current agent
  install <harness>  install hooks and MCP config for a harness
  doctor             check that this machine and repository are ready
  version            print the version
  help               show this help
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch cmd := args[0]; cmd {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	case "version", "--version":
		fmt.Fprintln(stdout, "enodia", version)
		return 0
	case "doctor":
		return doctor(stdout)
	case "claim", "install":
		if len(args) < 2 {
			fmt.Fprintf(stderr, "enodia %s: missing argument\n\n%s", cmd, usage)
			return 2
		}
		return notImplemented(cmd, stderr)
	case "init", "up", "status":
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
