package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Cell is one task in one arm over a batch's runs.
type Cell struct {
	Task, Arm string
	Runs      []Summary
}

// readBatch reads every summary.json under out/<task>/<arm>/<run>/.
func readBatch(out string) ([]*Cell, error) {
	paths, err := filepath.Glob(filepath.Join(out, "*", "*", "*", "summary.json"))
	if err != nil {
		return nil, err
	}
	cells := map[[2]string]*Cell{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var s Summary
		if err := json.Unmarshal(data, &s); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		armDir := filepath.Dir(filepath.Dir(p))
		key := [2]string{filepath.Base(filepath.Dir(armDir)), filepath.Base(armDir)}
		if cells[key] == nil {
			cells[key] = &Cell{Task: key[0], Arm: key[1]}
		}
		cells[key].Runs = append(cells[key].Runs, s)
	}
	var list []*Cell
	for _, c := range cells {
		list = append(list, c)
	}
	slices.SortFunc(list, func(a, b *Cell) int {
		return cmp.Or(cmp.Compare(a.Task, b.Task), cmp.Compare(armRank(a.Arm), armRank(b.Arm)), cmp.Compare(a.Arm, b.Arm))
	})
	return list, nil
}

// armRank orders arms as Arms lists them, unknown ones last.
func armRank(a string) int {
	if i := slices.Index(Arms, a); i >= 0 {
		return i
	}
	return len(Arms)
}

// wilson is the Wilson score 95% interval for k successes in n trials.
func wilson(k, n int) (lo, hi float64) {
	if n == 0 {
		return 0, 1
	}
	const z = 1.959963984540054
	p, nf := float64(k)/float64(n), float64(n)
	d := 1 + z*z/nf
	c := (p + z*z/(2*nf)) / d
	h := z * math.Sqrt(p*(1-p)/nf+z*z/(4*nf*nf)) / d
	return math.Max(0, c-h), math.Min(1, c+h)
}

// fisher is the two-sided Fisher exact p for the 2x2 table
// [[a, b], [c, d]]: the probability, with the margins fixed, of a table
// no more likely than this one.
func fisher(a, b, c, d int) float64 {
	lf := func(n int) float64 { v, _ := math.Lgamma(float64(n) + 1); return v }
	r1, r2, c1, n := a+b, c+d, a+c, a+b+c+d
	prob := func(x int) float64 {
		return math.Exp(lf(r1) + lf(r2) + lf(c1) + lf(n-c1) - lf(n) - lf(x) - lf(r1-x) - lf(c1-x) - lf(r2-c1+x))
	}
	obs := prob(a)
	p := 0.0
	for x := max(0, c1-r2); x <= min(r1, c1); x++ {
		if q := prob(x); q <= obs*(1+1e-7) {
			p += q
		}
	}
	return math.Min(1, p)
}

// mean is the average of f over the runs.
func mean(runs []Summary, f func(Summary) float64) float64 {
	if len(runs) == 0 {
		return 0
	}
	sum := 0.0
	for _, r := range runs {
		sum += f(r)
	}
	return sum / float64(len(runs))
}

// countRuns is how many runs f holds for.
func countRuns(runs []Summary, f func(Summary) bool) int {
	n := 0
	for _, r := range runs {
		if f(r) {
			n++
		}
	}
	return n
}

func passes(c *Cell) int { return countRuns(c.Runs, func(s Summary) bool { return s.Check.Pass }) }

// Report writes a batch's results as Markdown: per task and arm, the
// pass rate with its Wilson 95% interval and the means of the run
// metrics; then, per task, Fisher's exact p for each arm's pass rate
// against without, and each worktree arm's against worktree-without.
func Report(w io.Writer, cells []*Cell) {
	fmt.Fprintln(w, "| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |")
	fmt.Fprintln(w, "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, c := range cells {
		k, n := passes(c), len(c.Runs)
		lo, hi := wilson(k, n)
		builds := "—"
		if slices.ContainsFunc(c.Runs, func(s Summary) bool { return s.Check.Build != nil }) {
			builds = fmt.Sprint(countRuns(c.Runs, func(s Summary) bool { return s.Check.Build != nil && !s.Check.Build.Build }))
		}
		merges := "—"
		if strings.HasPrefix(c.Arm, "worktree") {
			merges = fmt.Sprintf("%.1f", mean(c.Runs, func(s Summary) float64 {
				if s.Integration == nil {
					return 0
				}
				return float64(len(s.Integration.Conflicts))
			}))
		}
		counter := func(f func(Summary) int64) string {
			if !armEnodia(c.Arm) {
				return "—"
			}
			return fmt.Sprintf("%.1f", mean(c.Runs, func(s Summary) float64 {
				if s.Counters == nil {
					return 0
				}
				return float64(f(s))
			}))
		}
		fmt.Fprintf(w, "| %s | %s | %d | %d | %.0f%% (%.0f–%.0f%%) | %s | %.1f | %.1f | %s | %s | %s | %s | %s | %.0f | %.0f | $%.3f |\n",
			c.Task, c.Arm, n, k, 100*float64(k)/float64(max(n, 1)), 100*lo, 100*hi, builds,
			mean(c.Runs, func(s Summary) float64 { return float64(len(s.Collisions.Overwrites)) }),
			mean(c.Runs, func(s Summary) float64 { return float64(len(s.Collisions.FailedEdits)) }),
			merges,
			counter(func(s Summary) int64 { return s.Counters.Warnings }),
			counter(func(s Summary) int64 { return s.Counters.Blocks }),
			counter(func(s Summary) int64 { return s.Counters.Retries }),
			counter(func(s Summary) int64 { return s.Counters.EditsAfterWarning }),
			mean(c.Runs, func(s Summary) float64 { return s.Run.Seconds }),
			mean(c.Runs, func(s Summary) float64 {
				if s.Usage == nil {
					return 0
				}
				return float64(s.Usage.Total())
			}),
			mean(c.Runs, func(s Summary) float64 {
				if s.Usage == nil {
					return 0
				}
				return s.Usage.CostUSD
			}))
	}
	overheadTable(w, cells)
	fmt.Fprintln(w, "\nHook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:")
	fmt.Fprintln(w, "\n| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |")
	fmt.Fprintln(w, "| --- | --- | --- | --- | --- | --- | --- | --- |")
	byArm := map[string][]*Latency{}
	var arms []string
	for _, c := range cells {
		if _, ok := byArm[c.Arm]; !ok {
			arms = append(arms, c.Arm)
		}
		for _, r := range c.Runs {
			byArm[c.Arm] = append(byArm[c.Arm], r.HookLatency)
		}
	}
	slices.SortStableFunc(arms, func(a, b string) int { return cmp.Compare(armRank(a), armRank(b)) })
	for _, a := range arms {
		if p := pooled(byArm[a]); p.Calls > 0 {
			fmt.Fprintf(w, "| %s | %d | %.0f ms | %.0f ms | %.0f ms | %d | %d | %d |\n", a, p.Calls, p.P50, p.P99, p.Max, p.Over10, p.Over50, p.Over200)
		}
	}
	against(w, cells, "without", func(arm string) bool { return arm != "without" })
	against(w, cells, "worktree-without", func(arm string) bool {
		return strings.HasPrefix(arm, "worktree") && arm != "worktree-without"
	})
}

// against writes Fisher's exact p for the pass rate of each arm that
// compare holds for against the same task's control arm.
func against(w io.Writer, cells []*Cell, control string, compare func(arm string) bool) {
	var tests []string
	for _, base := range cells {
		if base.Arm != control {
			continue
		}
		for _, c := range cells {
			if c.Task != base.Task || !compare(c.Arm) {
				continue
			}
			a, b := passes(c), len(c.Runs)-passes(c)
			x, y := passes(base), len(base.Runs)-passes(base)
			tests = append(tests, fmt.Sprintf("- %s: %s %d/%d vs %s %d/%d, Fisher's exact p = %.3f", c.Task, c.Arm, a, a+b, control, x, x+y, fisher(a, b, x, y)))
		}
	}
	if len(tests) > 0 {
		fmt.Fprintf(w, "\nPass rates against %s (two-sided):\n\n%s\n", control, strings.Join(tests, "\n"))
	}
}

// overheadTable sets each cell's pass rate beside how much work its runs
// took: means of tool calls, Reads, Enodia warnings delivered and wall
// time, with tool calls and time also as a ratio to the task's without
// arm. Only runs whose summary has Overhead count; a cell with none
// shows dashes.
func overheadTable(w io.Writer, cells []*Cell) {
	fmt.Fprintln(w, "\nOverhead beside pass rate (means per run; × is the ratio to without):")
	fmt.Fprintln(w, "\n| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |")
	fmt.Fprintln(w, "| --- | --- | --- | --- | --- | --- | --- |")
	type means struct{ calls, reads, warnings, secs float64 }
	of := func(c *Cell) (means, bool) {
		var m means
		n := 0
		for _, r := range c.Runs {
			if o := r.Overhead; o != nil {
				m.calls += float64(o.ToolCalls)
				m.reads += float64(o.Reads)
				m.warnings += float64(o.WarningsDelivered)
				m.secs += o.WallSeconds
				n++
			}
		}
		if n == 0 {
			return m, false
		}
		f := float64(n)
		return means{m.calls / f, m.reads / f, m.warnings / f, m.secs / f}, true
	}
	without := map[string]means{}
	for _, c := range cells {
		if m, ok := of(c); ok && c.Arm == "without" {
			without[c.Task] = m
		}
	}
	ratio := func(v float64, task string, base func(means) float64) string {
		b, ok := without[task]
		if !ok || base(b) == 0 {
			return ""
		}
		return fmt.Sprintf(" (×%.2f)", v/base(b))
	}
	for _, c := range cells {
		k, n := passes(c), len(c.Runs)
		rate := fmt.Sprintf("%.0f%% (%d/%d)", 100*float64(k)/float64(max(n, 1)), k, n)
		m, ok := of(c)
		if !ok {
			fmt.Fprintf(w, "| %s | %s | %s | — | — | — | — |\n", c.Task, c.Arm, rate)
			continue
		}
		warnings := fmt.Sprintf("%.1f", m.warnings)
		if !armEnodia(c.Arm) {
			warnings = "—"
		}
		fmt.Fprintf(w, "| %s | %s | %s | %.1f%s | %.1f | %s | %.0f%s |\n", c.Task, c.Arm, rate,
			m.calls, ratio(m.calls, c.Task, func(b means) float64 { return b.calls }), m.reads, warnings,
			m.secs, ratio(m.secs, c.Task, func(b means) float64 { return b.secs }))
	}
}
