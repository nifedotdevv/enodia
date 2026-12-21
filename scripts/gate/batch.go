package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// BatchPlan is the runs of a batch, in the order they run.
type BatchPlan struct {
	Task, Arm, Out string
	N              int // the run's number, from 1
}

// planBatch lists n runs of each task in each arm under out, as
// out/<task>/<arm>/<NN>. Round i runs every task, and each task's arms
// in the given order in odd rounds and reversed in even ones, so neither
// arm always goes first (the machine's state, the API's load).
func planBatch(out string, tasks, arms []string, n int) []BatchPlan {
	var plan []BatchPlan
	for i := 1; i <= n; i++ {
		order := slices.Clone(arms)
		if i%2 == 0 {
			slices.Reverse(order)
		}
		for _, t := range tasks {
			for _, a := range order {
				plan = append(plan, BatchPlan{Task: t, Arm: a, N: i, Out: filepath.Join(out, t, a, fmt.Sprintf("%02d", i))})
			}
		}
	}
	return plan
}

// runOne does one run of a batch and summarizes it; tests replace it.
var runOne = func(ctx context.Context, p BatchPlan, bin, model string, timeout time.Duration, log io.Writer) error {
	task, err := FindTask(p.Task)
	if err != nil {
		return err
	}
	if _, err := Run(p.Out, bin, model, task, p.Arm, timeout, log); err != nil {
		return err
	}
	_, err = Summarize(p.Out)
	return err
}

// Batch runs the plan, skipping runs already summarized. A run left
// unfinished (a folder with no summary.json) is moved aside, kept with
// its logs, and done again. It stops at the first run that fails to
// start or when ctx is done.
func Batch(ctx context.Context, plan []BatchPlan, bin, model string, timeout time.Duration, log io.Writer) error {
	for i, p := range plan {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := os.Stat(filepath.Join(p.Out, "summary.json")); err == nil {
			continue
		}
		if _, err := os.Stat(p.Out); err == nil {
			aside := fmt.Sprintf("%s.unfinished-%s", p.Out, time.Now().Format("20060102-150405"))
			if err := os.Rename(p.Out, aside); err != nil {
				return err
			}
			fmt.Fprintf(log, "gate: %s was unfinished, kept as %s\n", p.Out, aside)
		}
		if err := os.MkdirAll(filepath.Dir(p.Out), 0o755); err != nil {
			return err
		}
		fmt.Fprintf(log, "gate: run %d of %d: %s %s #%d (%s)\n", i+1, len(plan), p.Task, p.Arm, p.N, time.Now().Format(time.TimeOnly))
		if err := runOne(ctx, p, bin, model, timeout, log); err != nil {
			return fmt.Errorf("%s %s #%d: %w", p.Task, p.Arm, p.N, err)
		}
	}
	return nil
}
