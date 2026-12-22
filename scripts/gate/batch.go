package main

import (
	"context"
	"encoding/json"
	"errors"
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

// ErrBudget stops a batch whose runs have cost as much as it may spend.
var ErrBudget = errors.New("the batch's budget is spent")

// runCost is a finished run's cost, from its summary.json; ok is false if
// it has none.
func runCost(out string) (cost float64, ok bool) {
	data, err := os.ReadFile(filepath.Join(out, "summary.json"))
	if err != nil {
		return 0, false
	}
	var s Summary
	if json.Unmarshal(data, &s) == nil && s.Usage != nil {
		cost = s.Usage.CostUSD
	}
	return cost, true
}

// Batch runs the plan, skipping runs already summarized. A run left
// unfinished (a folder with no summary.json) is moved aside, kept with
// its logs, and done again. It stops at the first run that fails to
// start, when ctx is done, or, with a budget above 0, before a run once
// the plan's finished runs have cost that much in all (Claude Code's
// own cost figures). With limit above 0 it returns, with nil, before
// starting a run once it has done limit runs, so a long batch can be done
// in parts (results saved between them); the next call carries on.
func Batch(ctx context.Context, plan []BatchPlan, bin, model string, timeout time.Duration, budget float64, limit int, log io.Writer) error {
	done := 0
	for i, p := range plan {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, done := runCost(p.Out); done {
			continue
		}
		spent := 0.0
		for _, q := range plan {
			c, _ := runCost(q.Out)
			spent += c
		}
		if budget > 0 && spent >= budget {
			return fmt.Errorf("%w: $%.3f of $%.2f, %d of %d runs left", ErrBudget, spent, budget, len(plan)-i, len(plan))
		}
		if limit > 0 && done == limit {
			fmt.Fprintf(log, "gate: stopping after %d runs as asked; %d of %d runs left, $%.3f spent\n", done, len(plan)-i, len(plan), spent)
			return nil
		}
		done++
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
		fmt.Fprintf(log, "gate: run %d of %d: %s %s #%d (%s, $%.3f spent)\n", i+1, len(plan), p.Task, p.Arm, p.N, time.Now().Format(time.TimeOnly), spent)
		if err := runOne(ctx, p, bin, model, timeout, log); err != nil {
			return fmt.Errorf("%s %s #%d: %w", p.Task, p.Arm, p.N, err)
		}
	}
	return nil
}
