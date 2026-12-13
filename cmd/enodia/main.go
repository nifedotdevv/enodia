// Command enodia is the CLI for Enodia, a coordination layer for parallel
// AI coding agents.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/watcher"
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
  watch              (temporary, for testing) watch agents in the foreground
                     and print each result as one line; Ctrl-C stops it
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
	case "watch":
		if len(args) > 1 {
			fmt.Fprintf(stderr, "enodia watch: takes no arguments\n\n%s", usage)
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return watch(ctx, gitx.New(), ".", stdout, stderr)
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

// watch runs the watcher engine on the repository containing dir until ctx
// is cancelled, printing each result as one line. It is a temporary debug
// command; the daemon replaces it.
func watch(ctx context.Context, g *gitx.Git, dir string, stdout, stderr io.Writer) int {
	top, err := g.Run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		fmt.Fprintln(stderr, "enodia watch: not inside a git repository")
		return 1
	}
	cfg := watcher.Config{}
	fmt.Fprintf(stderr, "enodia watch: watching %s (base %s); press Ctrl-C to stop\n",
		strings.TrimSpace(string(top)), cfg.BaseBranch())

	e := watcher.NewEngine(g, dir, cfg)
	errc := make(chan error, 1)
	go func() { errc <- e.Run(ctx) }()
	for r := range e.Results() {
		fmt.Fprintln(stdout, r.String())
	}
	if err := <-errc; err != nil {
		fmt.Fprintf(stderr, "enodia watch: %v\n", err)
		return 1
	}
	return 0
}
