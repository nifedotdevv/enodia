// Command enodia is the CLI for Enodia, a coordination layer for parallel
// AI coding agents.
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/mergedriver"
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
  install claude-code    add Enodia's hooks to Claude Code's local settings,
                         for sessions in every worktree of this repository
  uninstall claude-code  remove exactly the hooks install added
  install merge-driver [pattern...]
                     opt in: git merge keeps both sides' additions, in files
                     matching the patterns (default: any with no merge
                     attribute of its own)
  uninstall merge-driver
                     remove exactly what install added
  hook claude-code   run by Claude Code's hooks, with the payload on stdin;
                     always exits 0, within 200 ms
  mcp                Enodia's MCP server on stdin and stdout, started by Claude
                     Code: tools claim, who_owns, peers and report_done
  merge-driver ...   run by git merge once installed: keeps both sides of a
                     conflict where each only added lines, and names the file
  doctor             check git, Claude Code, the installed hooks and the daemon
  version            print the version
  help               show this help

Exit codes: 0 ok, 1 failure (or conflicts with status --check, or a file
claim could not claim or release), 2 usage error, 3 no daemon running for
this repository.

Settings, read from git config when the daemon starts:
  enodia.base                 branch agents start from (default: main)
  enodia.includeBaseWorktree  count a worktree on the base branch as an agent (default: false)
  enodia.enforce              off, once or strict: block edits into a confirmed conflict
                              never, once per conflict, or while it lasts (default: once)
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
	exe            string // the binary hooks run; "" for this one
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
		return c.doctor(args[1:])
	case "merge-driver":
		return mergedriver.Run(context.Background(), c.git, c.dir, args[1:], stderr)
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
		return c.install(args[1:])
	case "uninstall":
		return c.uninstall(args[1:])
	case "mcp":
		return mcpServer(args[1:], os.Stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "enodia: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}
