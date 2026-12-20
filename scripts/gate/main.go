// Command gate runs Phase 2's gate demo: one Claude Code session whose
// four parallel subagents build a small landing page in a scratch
// repository, with Enodia installed or without it, and checks the result.
//
//	gate setup DIR
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: gate setup DIR")
		return 2
	}
	switch args[0] {
	case "setup":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: gate setup DIR")
			return 2
		}
		dir, _ := filepath.Abs(args[1])
		env, err := gitEnv(filepath.Dir(dir))
		if err == nil {
			err = Setup(dir, env)
		}
		if err != nil {
			fmt.Fprintln(stderr, "gate:", err)
			return 1
		}
		fmt.Fprintln(stdout, "gate: the sample repository is in", dir)
		return 0
	}
	fmt.Fprintf(stderr, "gate: unknown command %q\n", args[0])
	return 2
}
