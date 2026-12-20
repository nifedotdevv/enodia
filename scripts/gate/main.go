// Command gate runs Phase 2's gate demo: one Claude Code session whose
// four parallel subagents build a small landing page in a scratch
// repository, with Enodia installed or without it, and checks the result.
//
//	gate setup DIR     the sample repository, in a new folder
//	gate check DIR     the page in DIR against TASK.md (exit 1 if it fails)
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = "usage: gate setup DIR | gate check [-json] DIR"

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "setup":
		if len(args) != 2 {
			fmt.Fprintln(stderr, usage)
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
	case "check":
		asJSON := len(args) == 3 && args[1] == "-json"
		if len(args) != 2 && !asJSON {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		r := Check(args[len(args)-1])
		if asJSON {
			data, _ := json.MarshalIndent(r, "", "  ")
			fmt.Fprintf(stdout, "%s\n", data)
		} else {
			printCheck(stdout, r)
		}
		if !r.Pass {
			return 1
		}
		return 0
	}
	fmt.Fprintf(stderr, "gate: unknown command %q\n", args[0])
	return 2
}

// printCheck writes a check's result, one line per failure.
func printCheck(w io.Writer, r Result) {
	if r.Pass {
		fmt.Fprintln(w, "pass: four sections loaded, one shared Button, the brand tokens exact, none hard-coded")
		return
	}
	fmt.Fprintf(w, "fail: %d problems\n", len(r.Failures))
	for _, f := range r.Failures {
		fmt.Fprintln(w, "  -", f)
	}
}
