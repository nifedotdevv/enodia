// Command enodia is the CLI for Enodia, a coordination layer for parallel
// AI coding agents.
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

const version = "0.0.1-dev"

// Minimum git version: git merge-tree --write-tree needs 2.38.
const (
	minGitMajor = 2
	minGitMinor = 38
)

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
	ok := true

	out, err := exec.Command("git", "--version").Output()
	if err != nil {
		fmt.Fprintf(stdout, "✗ git not found: %v\n", err)
		ok = false
	} else {
		raw := strings.TrimSpace(string(out))
		major, minor, perr := parseGitVersion(raw)
		switch {
		case perr != nil:
			fmt.Fprintf(stdout, "✗ could not read git version from %q: %v\n", raw, perr)
			ok = false
		case !gitVersionAtLeast(major, minor, minGitMajor, minGitMinor):
			fmt.Fprintf(stdout, "✗ git %d.%d is too old; need %d.%d or newer\n", major, minor, minGitMajor, minGitMinor)
			ok = false
		default:
			fmt.Fprintf(stdout, "✓ git %d.%d (need %d.%d+)\n", major, minor, minGitMajor, minGitMinor)
		}
	}

	top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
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

var gitVersionRe = regexp.MustCompile(`^git version (\d+)\.(\d+)`)

// parseGitVersion extracts the major and minor version from the output of
// `git --version`, e.g. "git version 2.38.1.windows.1" or
// "git version 2.37.0 (Apple Git-136)".
func parseGitVersion(s string) (major, minor int, err error) {
	m := gitVersionRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0, fmt.Errorf("unrecognised git version string")
	}
	if major, err = strconv.Atoi(m[1]); err != nil {
		return 0, 0, err
	}
	if minor, err = strconv.Atoi(m[2]); err != nil {
		return 0, 0, err
	}
	return major, minor, nil
}

func gitVersionAtLeast(major, minor, wantMajor, wantMinor int) bool {
	if major != wantMajor {
		return major > wantMajor
	}
	return minor >= wantMinor
}
