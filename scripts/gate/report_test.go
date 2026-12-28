package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWilsonFisher(t *testing.T) {
	near := func(got, want float64) bool { return math.Abs(got-want) < 5e-4 }
	for _, c := range []struct {
		k, n   int
		lo, hi float64
	}{{0, 10, 0, 0.2775}, {5, 10, 0.2366, 0.7634}, {10, 10, 0.7225, 1}, {0, 0, 0, 1}} {
		if lo, hi := wilson(c.k, c.n); !near(lo, c.lo) || !near(hi, c.hi) {
			t.Errorf("wilson(%d, %d) = %.4f, %.4f; want %.4f, %.4f", c.k, c.n, lo, hi, c.lo, c.hi)
		}
	}
	for _, c := range []struct {
		a, b, c, d int
		p          float64
	}{{1, 9, 11, 3, 0.002759}, {3, 1, 1, 3, 0.4857}, {5, 5, 5, 5, 1}, {10, 0, 0, 10, 1.0825e-5}} {
		if p := fisher(c.a, c.b, c.c, c.d); math.Abs(p-c.p) > c.p*1e-3 {
			t.Errorf("fisher(%d %d %d %d) = %.6g, want %.6g", c.a, c.b, c.c, c.d, p, c.p)
		}
	}
}

// TestReport: a batch folder's summaries become one row per task and
// arm, and a Fisher test of each arm against without.
func TestReport(t *testing.T) {
	out := t.TempDir()
	write := func(rel, data string) {
		os.MkdirAll(filepath.Join(out, filepath.Dir(rel)), 0o755)
		os.WriteFile(filepath.Join(out, rel), []byte(data), 0o644)
	}
	for i, pass := range []bool{true, true, true, false} {
		p := "false"
		if pass {
			p = "true"
		}
		write("props/with/0"+string(rune('1'+i))+"/summary.json", `{"run":{"seconds":60},"check":{"pass":`+p+`,"build":{"build":true}},"counters":{"warnings":4,"blocks":1},"usage":{"input_tokens":10,"output_tokens":990,"cost_usd":0.02},"collisions":{"overwrites":[]},`+
			`"overhead":{"tool_calls":60,"reads":12,"warnings_delivered":3,"wall_seconds":60}}`)
		write("props/without/0"+string(rune('1'+i))+"/summary.json", `{"run":{"seconds":40},"check":{"pass":false,"build":{"build":false}},"collisions":{"overwrites":["x"]},`+
			`"overhead":{"tool_calls":40,"reads":4,"wall_seconds":40}}`)
	}
	write("props/worktree/01/summary.json", `{"check":{"pass":true},"integration":{"conflicts":{"b":["f"]}},"counters":{}}`)
	write("props/worktree-without/01/summary.json", `{"check":{"pass":false},"integration":{}}`)
	cells, err := readBatch(out)
	if err != nil || len(cells) != 4 || cells[0].Arm != "with" || cells[1].Arm != "without" || cells[2].Arm != "worktree-without" || cells[3].Arm != "worktree" {
		t.Fatalf("cells %v, %v", cells, err)
	}
	var b strings.Builder
	Report(&b, cells)
	for _, want := range []string{
		"| props | with | 4 | 3 | 75% (30–95%) | 0 | 0.0 | 0.0 | — | 4.0 | 1.0 | 0.0 | 0.0 | 60 | 1000 | $0.020 |",
		"| props | without | 4 | 0 | 0% (0–49%) | 4 | 1.0 | 0.0 | — | — | — | — | — | 40 | 0 | $0.000 |",
		"| props | worktree | 1 | 1 | 100% (21–100%) | — | 0.0 | 0.0 | 1.0 |",
		"| props | with | 75% (3/4) | 60.0 (×1.50) | 12.0 | 3.0 | 60 (×1.50) |",
		"| props | without | 0% (0/4) | 40.0 (×1.00) | 4.0 | — | 40 (×1.00) |",
		"| props | worktree | 100% (1/1) | — | — | — | — |",
		"- props: with 3/4 vs without 0/4, Fisher's exact p = 0.143",
		"- props: worktree 1/1 vs without 0/4, Fisher's exact p = 0.200",
		"| props | worktree-without | 1 | 0 | 0% (0–79%) | — | 0.0 | 0.0 | 0.0 | — | — | — | — |",
		"- props: worktree 1/1 vs worktree-without 0/1, Fisher's exact p = 1.000",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, b.String())
		}
	}
}
