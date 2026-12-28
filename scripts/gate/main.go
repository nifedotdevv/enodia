// Command gate runs the evaluation tasks: one Claude Code session whose
// four parallel subagents do a task (see Tasks) in a scratch repository,
// with Enodia installed or without it, and checks the result.
//
//	gate setup [-task T] DIR
//	                   the task's starting repository, in a new folder
//	gate check [-json] [-task T] DIR
//	                   the work in DIR against TASK.md (exit 1 if it fails)
//	gate run [-task T] [-arm with|without|worktree-without|worktree|worktree-strict] [-model haiku] [-timeout 30m] [-enodia bin/enodia] OUT
//	                   one session in one arm (see Arms), kept in OUT
//	gate batch [-tasks landing,props,registry] [-arms with,without,worktree-without,worktree,worktree-strict] [-n 10] [-budget USD] [-runs N] [-model haiku] [-timeout 30m] [-enodia bin/enodia] OUT
//	                   n runs of each task in each arm, into OUT/<task>/<arm>/<NN>,
//	                   arms alternating, runs already summarized skipped, stopping at -budget
//	                   or after -runs runs (the next batch carries on)
//	gate report OUT    a batch (OUT/<task>/<arm>/<run>/summary.json)'s pass rates (Wilson 95% CIs, Fisher's exact p) and means
//	gate summarize OUT a run's numbers, written to OUT/summary.json
//	gate compare WITH WITHOUT
//	                   two summarized runs side by side, as a Markdown table
//
// The task is landing unless -task names another. A run uses project
// settings only (--setting-sources project,local), no
// MCP server but Enodia's (--strict-mcp-config), only the tools in Tools,
// and of Bash only what Claude Code runs without asking (read-only
// commands).
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = "usage: gate setup [-task T] DIR | gate check [-json] [-task T] DIR | gate run [-task T] [-arm A] [-model M] [-timeout D] [-enodia BIN] OUT | gate batch [-tasks T,..] [-arms A,..] [-n N] [-budget USD] [-runs N] [-model M] [-timeout D] [-enodia BIN] OUT | gate report OUT | gate summarize OUT | gate compare WITH WITHOUT"

// flags is a subcommand's flag set with -task, parsed from args; it
// returns the task, or nil after printing the usage or the error.
func flags(name string, args []string, stderr io.Writer, define func(*flag.FlagSet)) (*Task, *flag.FlagSet) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	taskName := fs.String("task", "landing", "the task: "+strings.Join(TaskNames(), ", "))
	if define != nil {
		define(fs)
	}
	if fs.Parse(args) != nil || fs.NArg() != 1 {
		fmt.Fprintln(stderr, usage)
		return nil, fs
	}
	task, err := FindTask(*taskName)
	if err != nil {
		fmt.Fprintln(stderr, "gate:", err)
	}
	return task, fs
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "setup":
		task, fs := flags("setup", args[1:], stderr, nil)
		if task == nil {
			return 2
		}
		dir, _ := filepath.Abs(fs.Arg(0))
		env, err := gitEnv(filepath.Dir(dir))
		if err == nil {
			err = Setup(dir, task, env, false)
		}
		if err != nil {
			fmt.Fprintln(stderr, "gate:", err)
			return 1
		}
		fmt.Fprintf(stdout, "gate: the %s task's repository is in %s\n", task.Name, dir)
		return 0
	case "check":
		var asJSON *bool
		task, fs := flags("check", args[1:], stderr, func(fs *flag.FlagSet) { asJSON = fs.Bool("json", false, "print the result as JSON") })
		if task == nil {
			return 2
		}
		r := task.Check(fs.Arg(0))
		if *asJSON {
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
		var arm, model, bin *string
		var timeout *time.Duration
		task, fs := flags("run", args[1:], stderr, func(fs *flag.FlagSet) {
			arm = fs.String("arm", "with", "with Enodia, without it, or each subagent in its own worktree: worktree-without (no Enodia), worktree (enforce once) or worktree-strict")
			model = fs.String("model", "haiku", "Claude Code's model")
			timeout = fs.Duration("timeout", 30*time.Minute, "how long the session may take")
			bin = fs.String("enodia", "bin/enodia", "the enodia binary")
		})
		if task == nil {
			return 2
		}
		if !slices.Contains(Arms, *arm) {
			fmt.Fprintf(stderr, "gate: unknown arm %q (arms: %s)\n", *arm, strings.Join(Arms, ", "))
			return 2
		}
		out, _ := filepath.Abs(fs.Arg(0))
		exe, _ := filepath.Abs(*bin)
		info, err := Run(out, exe, *model, task, *arm, *timeout, stderr)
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
	case "batch":
		fs := flag.NewFlagSet("batch", flag.ContinueOnError)
		fs.SetOutput(stderr)
		tasks := fs.String("tasks", strings.Join(TaskNames(), ","), "the tasks, comma-separated")
		arms := fs.String("arms", strings.Join(Arms, ","), "the arms, comma-separated, in odd rounds' order")
		n := fs.Int("n", 10, "runs of each task in each arm")
		model := fs.String("model", "haiku", "Claude Code's model")
		timeout := fs.Duration("timeout", 30*time.Minute, "how long one session may take")
		bin := fs.String("enodia", "bin/enodia", "the enodia binary")
		budget := fs.Float64("budget", 0, "stop before a run once the batch's runs have cost this many US dollars (0: no limit)")
		runs := fs.Int("runs", 0, "stop after this many runs; the next batch carries on (0: no limit)")
		if fs.Parse(args[1:]) != nil || fs.NArg() != 1 || *n < 1 || *runs < 0 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		taskList, armList := strings.Split(*tasks, ","), strings.Split(*arms, ",")
		for _, t := range taskList {
			if _, err := FindTask(t); err != nil {
				fmt.Fprintln(stderr, "gate:", err)
				return 2
			}
		}
		for _, a := range armList {
			if !slices.Contains(Arms, a) {
				fmt.Fprintf(stderr, "gate: unknown arm %q (arms: %s)\n", a, strings.Join(Arms, ", "))
				return 2
			}
		}
		out, _ := filepath.Abs(fs.Arg(0))
		exe, _ := filepath.Abs(*bin)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		err := Batch(ctx, planBatch(out, taskList, armList, *n), exe, *model, *timeout, *budget, *runs, stderr)
		if err != nil {
			fmt.Fprintln(stderr, "gate:", err)
		}
		if cells, rerr := readBatch(out); rerr == nil {
			Report(stdout, cells)
		}
		if err != nil {
			return 1
		}
		return 0
	case "report":
		if len(args) != 2 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		cells, err := readBatch(args[1])
		if err != nil {
			fmt.Fprintln(stderr, "gate:", err)
			return 1
		}
		Report(stdout, cells)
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
		passed := "every check"
		if t := Tasks[cmp.Or(r.Task, "landing")]; t != nil {
			passed = t.Passed
		}
		fmt.Fprintln(w, "pass:", passed)
		return
	}
	fmt.Fprintf(w, "fail: %d problems\n", len(r.Failures))
	for _, f := range r.Failures {
		fmt.Fprintln(w, "  -", f)
	}
}
