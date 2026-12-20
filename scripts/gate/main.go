// Command gate runs Phase 2's gate demo: one Claude Code session whose
// four parallel subagents build a small landing page in a scratch
// repository, with Enodia installed or without it, and checks the result.
//
//	gate setup DIR     the sample repository, in a new folder
//	gate check DIR     the page in DIR against TASK.md (exit 1 if it fails)
//	gate run [-without] [-model haiku] [-timeout 30m] [-enodia bin/enodia] OUT
//	                   one session, with Enodia unless -without, kept in OUT
//	gate summarize OUT a run's numbers, written to OUT/summary.json
//	gate compare WITH WITHOUT
//	                   two summarized runs side by side, as a Markdown table
//
// A run uses project settings only (--setting-sources project,local), no
// MCP server but Enodia's (--strict-mcp-config), only the tools in Tools,
// and never Bash (Disallowed).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = "usage: gate setup DIR | gate check [-json] DIR | gate run [-without] [-model M] [-timeout D] [-enodia BIN] OUT | gate summarize OUT | gate compare WITH WITHOUT"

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
	case "run":
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		fs.SetOutput(stderr)
		without := fs.Bool("without", false, "run without Enodia")
		model := fs.String("model", "haiku", "Claude Code's model")
		timeout := fs.Duration("timeout", 30*time.Minute, "how long the session may take")
		bin := fs.String("enodia", "bin/enodia", "the enodia binary")
		if fs.Parse(args[1:]) != nil || fs.NArg() != 1 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		out, _ := filepath.Abs(fs.Arg(0))
		exe, _ := filepath.Abs(*bin)
		info, err := Run(out, exe, *model, *without, *timeout, stderr)
		if err != nil {
			fmt.Fprintln(stderr, "gate:", err)
			return 1
		}
		fmt.Fprintf(stdout, "gate: session took %.0f s (exit %d); everything is in %s\n", info.Seconds, info.ExitCode, out)
		s, err := Summarize(out)
		if err != nil {
			fmt.Fprintln(stderr, "gate:", err)
			return 1
		}
		printSummary(stdout, s)
		return 0
	case "compare":
		if len(args) != 3 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		var runs [2]Summary
		for i, dir := range args[1:] {
			data, err := os.ReadFile(filepath.Join(dir, "summary.json"))
			if err == nil {
				err = json.Unmarshal(data, &runs[i])
			}
			if err != nil {
				fmt.Fprintln(stderr, "gate:", err)
				return 1
			}
		}
		Compare(stdout, runs[0], runs[1])
		return 0
	case "summarize":
		if len(args) != 2 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		s, err := Summarize(args[1])
		if err != nil {
			fmt.Fprintln(stderr, "gate:", err)
			return 1
		}
		printSummary(stdout, s)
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
