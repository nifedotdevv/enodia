package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPlanBatch(t *testing.T) {
	plan := planBatch("/o", []string{"props", "registry"}, []string{"with", "without"}, 2)
	var got []string
	for _, p := range plan {
		got = append(got, strings.TrimPrefix(p.Out, "/o/"))
	}
	want := []string{"props/with/01", "props/without/01", "registry/with/01", "registry/without/01",
		"props/without/02", "props/with/02", "registry/without/02", "registry/with/02"}
	if !slices.Equal(got, want) {
		t.Errorf("plan %v, want %v", got, want)
	}
}

// TestBatch: finished runs are skipped, an unfinished one is kept aside
// and done again, and a run that fails stops the batch.
func TestBatch(t *testing.T) {
	out := t.TempDir()
	plan := planBatch(out, []string{"props"}, []string{"with", "without"}, 2)
	os.MkdirAll(plan[0].Out, 0o755)
	os.WriteFile(filepath.Join(plan[0].Out, "summary.json"), []byte("{}"), 0o644)
	os.MkdirAll(plan[1].Out, 0o755) // unfinished
	os.WriteFile(filepath.Join(plan[1].Out, "transcript.jsonl"), []byte("x"), 0o644)
	var ran []string
	defer func(f func(context.Context, BatchPlan, string, string, time.Duration, io.Writer) error) { runOne = f }(runOne)
	runOne = func(_ context.Context, p BatchPlan, _, _ string, _ time.Duration, _ io.Writer) error {
		ran = append(ran, p.Arm+p.Out[len(p.Out)-2:])
		if len(ran) == 3 {
			return errors.New("boom")
		}
		os.MkdirAll(p.Out, 0o755)
		return os.WriteFile(filepath.Join(p.Out, "summary.json"), []byte("{}"), 0o644)
	}
	err := Batch(context.Background(), plan, "enodia", "haiku", time.Minute, 0, 0, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "props with #2: boom") || !slices.Equal(ran, []string{"without01", "without02", "with02"}) {
		t.Errorf("err %v, ran %v", err, ran)
	}
	if aside, _ := filepath.Glob(plan[1].Out + ".unfinished-*"); len(aside) != 1 {
		t.Errorf("unfinished run not kept aside: %v", aside)
	}
}

// TestBatchBudget: the batch stops before a run once its finished runs
// have cost the budget.
func TestBatchBudget(t *testing.T) {
	out := t.TempDir()
	plan := planBatch(out, []string{"props"}, []string{"with"}, 3)
	defer func(f func(context.Context, BatchPlan, string, string, time.Duration, io.Writer) error) { runOne = f }(runOne)
	ran := 0
	runOne = func(_ context.Context, p BatchPlan, _, _ string, _ time.Duration, _ io.Writer) error {
		ran++
		os.MkdirAll(p.Out, 0o755)
		return os.WriteFile(filepath.Join(p.Out, "summary.json"), []byte(`{"usage":{"cost_usd":0.03}}`), 0o644)
	}
	err := Batch(context.Background(), plan, "enodia", "haiku", time.Minute, 0.05, 0, io.Discard)
	if !errors.Is(err, ErrBudget) || ran != 2 || !strings.Contains(err.Error(), "$0.060 of $0.05, 1 of 3 runs left") {
		t.Errorf("err %v, ran %d", err, ran)
	}
}

// TestBatchRuns: with -runs, the batch returns after that many runs, and
// the next call carries on from the first run not done.
func TestBatchRuns(t *testing.T) {
	out := t.TempDir()
	plan := planBatch(out, []string{"props"}, []string{"with"}, 5)
	defer func(f func(context.Context, BatchPlan, string, string, time.Duration, io.Writer) error) { runOne = f }(runOne)
	var ran []int
	runOne = func(_ context.Context, p BatchPlan, _, _ string, _ time.Duration, _ io.Writer) error {
		ran = append(ran, p.N)
		os.MkdirAll(p.Out, 0o755)
		return os.WriteFile(filepath.Join(p.Out, "summary.json"), []byte("{}"), 0o644)
	}
	var log strings.Builder
	if err := Batch(context.Background(), plan, "enodia", "haiku", time.Minute, 0, 2, &log); err != nil || !slices.Equal(ran, []int{1, 2}) ||
		!strings.Contains(log.String(), "stopping after 2 runs as asked; 3 of 5 runs left") {
		t.Fatalf("first part: err %v, ran %v, log %q", err, ran, log.String())
	}
	if err := Batch(context.Background(), plan, "enodia", "haiku", time.Minute, 0, 2, io.Discard); err != nil || !slices.Equal(ran, []int{1, 2, 3, 4}) {
		t.Fatalf("second part: err %v, ran %v", err, ran)
	}
	if err := Batch(context.Background(), plan, "enodia", "haiku", time.Minute, 0, 2, io.Discard); err != nil || !slices.Equal(ran, []int{1, 2, 3, 4, 5}) {
		t.Errorf("last part: err %v, ran %v", err, ran)
	}
}
