package watcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/merge"
	"github.com/nifedotdevv/enodia/internal/overlap"
)

// harness runs an Engine on a throwaway repository and records what it
// does: every result, snapshots per agent, and merge checks.
type harness struct {
	t         *testing.T
	r         *gittest.Repo
	e         *Engine
	cancel    context.CancelFunc
	done      chan error // Run's return value
	drained   chan struct{}
	expectErr bool // Run is expected to fail

	mu        sync.Mutex
	results   []Result
	newResult chan struct{}

	snapshots     sync.Map // agent name → *atomic.Int64
	snapInFlight  sync.Map // agent ID → *atomic.Int64
	maxSnapPerWT  atomic.Int64
	checks        atomic.Int64 // checkPairs calls
	checkInFlight atomic.Int64
	maxChecks     atomic.Int64
}

// newHarness skips the test under -short: every harness test waits for
// real file events and debounce windows.
func newHarness(t *testing.T, r *gittest.Repo, setup func(e *Engine)) *harness {
	t.Helper()
	gittest.Slow(t)
	h := &harness{t: t, r: r, done: make(chan error, 1), drained: make(chan struct{}), newResult: make(chan struct{}, 1)}
	h.e = NewEngine(r.Git(), r.Dir, Config{})
	snapshot, check := h.e.snapshot, h.e.checkPairs
	h.e.snapshot = func(ctx context.Context, a Agent) (Snapshot, error) {
		n, _ := h.snapshots.LoadOrStore(a.Name, new(atomic.Int64))
		n.(*atomic.Int64).Add(1)
		f, _ := h.snapInFlight.LoadOrStore(a.ID, new(atomic.Int64))
		inFlight := f.(*atomic.Int64)
		raiseMax(&h.maxSnapPerWT, inFlight.Add(1))
		defer inFlight.Add(-1)
		return snapshot(ctx, a)
	}
	h.e.checkPairs = func(ctx context.Context, pairs []overlap.Pair, sides map[string]merge.Side) []merge.PairResult {
		h.checks.Add(1)
		raiseMax(&h.maxChecks, h.checkInFlight.Add(1))
		defer h.checkInFlight.Add(-1)
		return check(ctx, pairs, sides)
	}
	if setup != nil {
		setup(h.e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	go func() { h.done <- h.e.Run(ctx) }()
	go func() {
		defer close(h.drained)
		for res := range h.e.Results() {
			h.mu.Lock()
			h.results = append(h.results, res)
			h.mu.Unlock()
			select {
			case h.newResult <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() {
		if err := h.stop(); err != nil && !h.expectErr {
			t.Errorf("Run returned %v", err)
		}
	})
	return h
}

func raiseMax(m *atomic.Int64, v int64) {
	for {
		cur := m.Load()
		if v <= cur || m.CompareAndSwap(cur, v) {
			return
		}
	}
}

// stop cancels the engine and waits for Run to return and the results
// channel to close. Safe to call more than once.
func (h *harness) stop() error {
	h.cancel()
	select {
	case err := <-h.done:
		h.done <- err // keep it for later calls
		select {
		case <-h.drained:
		case <-time.After(10 * time.Second):
			h.t.Fatal("results channel not closed within 10s of Run returning")
		}
		return err
	case <-time.After(10 * time.Second):
		h.t.Fatal("engine did not stop within 10s of cancel")
		return nil
	}
}

// mark returns the index of the next result, to wait for results after it.
func (h *harness) mark() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.results)
}

// waitFor returns the first result at or after index from that matches,
// failing the test if none arrives within timeout.
func (h *harness) waitFor(from int, timeout time.Duration, what string, match func(Result) bool) Result {
	h.t.Helper()
	deadline := time.After(timeout)
	for {
		h.mu.Lock()
		for _, res := range h.results[from:] {
			if match(res) {
				h.mu.Unlock()
				return res
			}
		}
		from = len(h.results)
		h.mu.Unlock()
		select {
		case <-h.newResult:
		case <-deadline:
			h.t.Fatalf("no result %s within %s; results so far:\n%s", what, timeout, h.dump())
			return Result{}
		}
	}
}

func (h *harness) resultsSince(from int) []Result {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Result(nil), h.results[from:]...)
}

func (h *harness) dump() string {
	var b strings.Builder
	h.snapshots.Range(func(k, v any) bool {
		fmt.Fprintf(&b, "  snapshots of %s: %d\n", k, v.(*atomic.Int64).Load())
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, res := range h.results {
		b.WriteString("  " + res.String() + "\n")
	}
	return b.String()
}

// settle waits until each named agent has had its first snapshot.
func (h *harness) settle(names ...string) {
	h.t.Helper()
	for _, n := range names {
		h.waitFor(0, 5*time.Second, "first snapshot of "+n, func(res Result) bool {
			return res.Kind == ResultUpdated && res.Agent.Name == n
		})
	}
}

func (h *harness) snapshotCount(name string) int64 {
	n, ok := h.snapshots.Load(name)
	if !ok {
		return 0
	}
	return n.(*atomic.Int64).Load()
}

func (h *harness) totalSnapshots() int64 {
	var total int64
	h.snapshots.Range(func(_, v any) bool {
		total += v.(*atomic.Int64).Load()
		return true
	})
	return total
}

func hasChange(res Result, path string) bool {
	for _, c := range res.Changes {
		for _, p := range c.Paths() {
			if p == path {
				return true
			}
		}
	}
	return false
}

func updatedWith(agent, path string) func(Result) bool {
	return func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.Name == agent && hasChange(res, path)
	}
}

// lines12 is a 12-line file; edits replace whole lines.
func lines12(edits map[int]string) string {
	var b strings.Builder
	for i := 1; i <= 12; i++ {
		if e, ok := edits[i]; ok {
			b.WriteString(e + "\n")
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	return b.String()
}

// engineRepo has main plus .gitignore rules and one 12-line shared file.
func engineRepo(t *testing.T) *gittest.Repo {
	t.Helper()
	r := gittest.NewRepo(t)
	r.Write(r.Dir, ".gitignore", "node_modules/\nbuild/\n*.log\n")
	r.Write(r.Dir, "shared.go", lines12(nil))
	r.Write(r.Dir, "src/app.go", "package app\n")
	r.Commit(r.Dir, "base")
	return r
}

func TestEngineEditWithin2s(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, nil)
	h.settle("feat/a")

	from := h.mark()
	start := time.Now()
	r.Write(a, "src/new.go", "package app\n")
	h.waitFor(from, 2*time.Second, "for the edit", updatedWith("feat/a", "src/new.go"))
	t.Logf("edit reported after %s", time.Since(start).Round(time.Millisecond))
}

func TestEngineBurstIsOneSnapshot(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, nil)
	h.settle("feat/a")
	before := h.snapshotCount("feat/a")

	from := h.mark()
	for i := 0; i < 50; i++ {
		r.Write(a, "src/app.go", fmt.Sprintf("package app // edit %d\n", i))
	}
	h.waitFor(from, 2*time.Second, "for the burst", updatedWith("feat/a", "src/app.go"))
	time.Sleep(1500 * time.Millisecond) // anything still pending would run by now
	if got := h.snapshotCount("feat/a") - before; got != 1 {
		t.Fatalf("50 rapid edits caused %d snapshots, want 1", got)
	}
}

// TestEngineRefresh: Refresh snapshots a worktree straight away, without
// waiting for the debounce, which here would never end; an unknown ID is
// ignored.
func TestEngineRefresh(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, func(e *Engine) { e.quiet, e.maxWait = time.Hour, time.Hour })
	first := h.waitFor(0, 5*time.Second, "first snapshot", func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.Name == "feat/a"
	})

	from := h.mark()
	r.Write(a, "src/new.go", "package app\n")
	time.Sleep(300 * time.Millisecond) // the file event has reached the loop and armed the (hour-long) debounce
	if got := h.resultsSince(from); len(got) != 0 {
		t.Fatalf("results before Refresh: %v", got)
	}
	start := time.Now()
	h.e.Refresh("/no/such/worktree", first.Agent.ID)
	h.waitFor(from, 2*time.Second, "the refreshed snapshot", updatedWith("feat/a", "src/new.go"))
	t.Logf("snapshot after Refresh in %s", time.Since(start).Round(time.Millisecond))
}

func TestEngineIgnoredFolders(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.Write(a, "node_modules/pkg/index.js", "x\n") // exists before start
	h := newHarness(t, r, nil)
	h.settle("feat/a")
	before := h.totalSnapshots()

	r.Write(a, "node_modules/pkg/index.js", "changed\n")
	r.Write(a, "node_modules/other/new.js", "new\n")
	r.Write(a, "build/out/app.bin", "made after start\n") // ignored folder created after start
	time.Sleep(300 * time.Millisecond)
	r.Write(a, "build/out/app2.bin", "again\n")
	r.Write(a, "debug.log", "ignored file in a watched folder\n")
	time.Sleep(1500 * time.Millisecond)
	if got := h.totalSnapshots() - before; got != 0 {
		t.Fatalf("edits to ignored paths caused %d snapshots, want 0", got)
	}
	for _, w := range h.e.fsw.WatchList() {
		if strings.Contains(w, "node_modules") || strings.Contains(w, string(filepath.Separator)+"build") {
			t.Errorf("ignored folder is watched: %s", w)
		}
	}
}

// TestEngineIgnoresGitFolder: activity under .git, including Enodia's own
// snapshot writes, never causes a snapshot, so there is no feedback loop.
func TestEngineIgnoresGitFolder(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, nil)
	h.settle("feat/a")

	// One real edit gives exactly one snapshot, and then nothing: the
	// snapshot's own object writes must not trigger another.
	before := h.snapshotCount("feat/a")
	from := h.mark()
	r.Write(a, "shared.go", lines12(map[int]string{1: "edited"}))
	h.waitFor(from, 2*time.Second, "for the edit", updatedWith("feat/a", "shared.go"))
	time.Sleep(2 * time.Second)
	if got := h.snapshotCount("feat/a") - before; got != 1 {
		t.Fatalf("one edit caused %d snapshots, want 1 (feedback loop?)", got)
	}

	// Direct activity under .git: snapshots, staging, a ref and a stray file.
	before = h.totalSnapshots()
	agent := NameAgents([]Worktree{{Path: a, Branch: "refs/heads/feat/a"}})[0]
	for i := 0; i < 3; i++ {
		if _, err := TakeSnapshot(context.Background(), r.Git(), agent, ""); err != nil {
			t.Fatal(err)
		}
	}
	r.Run(a, "add", "shared.go") // writes .git/worktrees/agent-a/index, next to the watched HEAD
	r.Run(r.Dir, "update-ref", "refs/enodia/test", "HEAD")
	r.Run(r.Dir, "update-ref", "refs/heads/scratch", "HEAD") // next to the watched base ref
	r.Run(r.Dir, "pack-refs", "--all")                       // rewrites packed-refs; the base did not move
	gitDir := r.Run(r.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err := os.WriteFile(filepath.Join(gitDir, "enodia-test"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if got := h.totalSnapshots() - before; got != 0 {
		t.Fatalf("activity under .git caused %d snapshots, want 0", got)
	}
}

func TestEngineWatchesNewDirectories(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, nil)
	h.settle("feat/a")

	// A folder tree made in one go: the file inside is still seen.
	from := h.mark()
	r.Write(a, "pkg/deep/er/first.go", "package er\n")
	h.waitFor(from, 2*time.Second, "for a file in a new folder tree", updatedWith("feat/a", "pkg/deep/er/first.go"))

	// Later edits deep inside reach the engine only through the new watch.
	from = h.mark()
	r.Write(a, "pkg/deep/er/second.go", "package er\n")
	h.waitFor(from, 2*time.Second, "for a later edit in the new folder", updatedWith("feat/a", "pkg/deep/er/second.go"))
}

func TestEngineWorktreesComeAndGo(t *testing.T) {
	r := engineRepo(t) // no linked worktrees yet: .git/worktrees does not exist
	h := newHarness(t, r, nil)
	time.Sleep(300 * time.Millisecond)

	from := h.mark()
	b := r.AddWorktree("agent-b", "feat/b")
	h.waitFor(from, 3*time.Second, "for the added worktree", func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.Name == "feat/b"
	})
	from = h.mark()
	r.Write(b, "b.go", "package b\n")
	h.waitFor(from, 2*time.Second, "for an edit in the added worktree", updatedWith("feat/b", "b.go"))

	from = h.mark()
	r.Run(r.Dir, "worktree", "remove", "--force", b)
	h.waitFor(from, 3*time.Second, "for the removed worktree", func(res Result) bool {
		return res.Kind == ResultRemoved && res.Agent.Name == "feat/b"
	})

	// Removing the last worktree deletes .git/worktrees; adding one again
	// must still be noticed.
	from = h.mark()
	r.AddWorktree("agent-c", "feat/c")
	h.waitFor(from, 3*time.Second, "for a worktree added after the last was removed", func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.Name == "feat/c"
	})
}

func TestEngineIdle(t *testing.T) {
	r := engineRepo(t)
	r.AddWorktree("agent-a", "feat/a")
	r.AddWorktree("agent-b", "feat/b")
	h := newHarness(t, r, nil)
	h.settle("feat/a", "feat/b")
	time.Sleep(200 * time.Millisecond)
	before, results := h.totalSnapshots(), h.mark()

	time.Sleep(3 * time.Second)
	if got := h.totalSnapshots() - before; got != 0 {
		t.Fatalf("%d snapshots ran while idle, want 0", got)
	}
	if got := h.mark() - results; got != 0 {
		t.Fatalf("%d results while idle, want 0:\n%s", got, h.dump())
	}
}

func TestEngineReportsConflicts(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	b := r.AddWorktree("agent-b", "feat/b")
	h := newHarness(t, r, nil)
	h.settle("feat/a", "feat/b")

	from := h.mark()
	r.Write(a, "shared.go", lines12(map[int]string{4: "A's line four"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B's line four"}))
	res := h.waitFor(from, 4*time.Second, "with the conflict", func(res Result) bool {
		return len(res.Conflicts) == 1
	})
	c := res.Conflicts[0]
	if c.A.Name != "feat/a" || c.B.Name != "feat/b" || conflictFiles(c) != "[shared.go content]" {
		t.Fatalf("conflict = %+v, want feat/a × feat/b on shared.go (content)", c)
	}
	if len(res.Overlaps) != 1 || res.Overlaps[0].File != "shared.go" {
		t.Errorf("overlaps = %+v, want shared.go", res.Overlaps)
	}

	// B adopts A's version: the pair merges cleanly and the conflict clears.
	from = h.mark()
	r.Write(b, "shared.go", lines12(map[int]string{4: "A's line four"}))
	h.waitFor(from, 4*time.Second, "with the conflict cleared", func(res Result) bool {
		return res.Kind == ResultChecked && len(res.Conflicts) == 0
	})
}

// TestEngineChecksOnlyWhatChanged: merge checks run only for pairs whose
// shared files changed, and never two at once; snapshots never overlap
// within one worktree.
func TestEngineChecksOnlyWhatChanged(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	b := r.AddWorktree("agent-b", "feat/b")
	c := r.AddWorktree("agent-c", "feat/c")
	h := newHarness(t, r, nil)
	h.settle("feat/a", "feat/b", "feat/c")

	from := h.mark()
	r.Write(a, "shared.go", lines12(map[int]string{1: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{12: "B"}))
	h.waitFor(from, 3*time.Second, "for the overlap", func(res Result) bool { return len(res.Overlaps) == 1 })
	time.Sleep(1 * time.Second)

	steps := []struct {
		name       string
		edit       func()
		agent, why string
		wantChecks bool
	}{
		{"agent with no overlap", func() { r.Write(c, "c.go", "package c\n") }, "feat/c", "c.go", false},
		{"overlapping agent, unshared file", func() { r.Write(a, "a-only.go", "package a\n") }, "feat/a", "a-only.go", false},
		{"overlapping agent, shared file", func() { r.Write(a, "shared.go", lines12(map[int]string{1: "A2"})) }, "feat/a", "shared.go", true},
	}
	for _, s := range steps {
		before := h.checks.Load()
		from := h.mark()
		s.edit()
		h.waitFor(from, 3*time.Second, "for "+s.name, updatedWith(s.agent, s.why))
		if s.wantChecks {
			h.waitFor(from, 3*time.Second, "for the check after "+s.name, func(res Result) bool { return res.Kind == ResultChecked })
		} else {
			time.Sleep(300 * time.Millisecond) // a check, if queued, would have started
		}
		if got := h.checks.Load() - before; (got > 0) != s.wantChecks {
			t.Errorf("%s: %d merge checks, want any=%v", s.name, got, s.wantChecks)
		}
	}

	// Busy period across all agents.
	for i := 0; i < 20; i++ {
		r.Write(a, "shared.go", lines12(map[int]string{1: fmt.Sprint("A", i)}))
		r.Write(b, "shared.go", lines12(map[int]string{12: fmt.Sprint("B", i)}))
		r.Write(c, "c.go", fmt.Sprintf("package c // %d\n", i))
		time.Sleep(30 * time.Millisecond)
	}
	time.Sleep(2500 * time.Millisecond)
	if m := h.maxChecks.Load(); m != 1 {
		t.Errorf("up to %d merge checks ran at once, want 1", m)
	}
	if m := h.maxSnapPerWT.Load(); m != 1 {
		t.Errorf("up to %d snapshots ran at once in one worktree, want 1", m)
	}
}

func TestEngineStopsCleanly(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.AddWorktree("agent-b", "feat/b")
	time.Sleep(100 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	h := newHarness(t, r, nil)
	h.settle("feat/a", "feat/b")
	r.Write(a, "shared.go", lines12(map[int]string{2: "busy"})) // stop mid-debounce
	time.Sleep(100 * time.Millisecond)
	if err := h.stop(); err != nil {
		t.Fatalf("Run returned %v, want nil after cancel", err)
	}
	if _, open := <-h.e.Results(); open {
		t.Error("results channel still open after Run returned")
	}

	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > baseline {
		buf := make([]byte, 1<<16)
		t.Fatalf("%d goroutines after shutdown, %d before start:\n%s", n, baseline, buf[:runtime.Stack(buf, true)])
	}
}

func TestEngineWatchLimit(t *testing.T) {
	enospc := func(*fsnotify.Watcher, string) error { return syscall.ENOSPC }

	t.Run("at start", func(t *testing.T) {
		r := engineRepo(t)
		r.AddWorktree("agent-a", "feat/a")
		e := NewEngine(r.Git(), r.Dir, Config{})
		e.addWatch = enospc
		err := e.Run(context.Background())
		checkLimitErr(t, err)
	})

	t.Run("while running", func(t *testing.T) {
		r := engineRepo(t)
		a := r.AddWorktree("agent-a", "feat/a")
		h := newHarness(t, r, func(e *Engine) {
			e.addWatch = func(w *fsnotify.Watcher, path string) error {
				if filepath.Base(path) == "too-many" {
					return syscall.ENOSPC
				}
				return w.Add(path)
			}
		})
		h.expectErr = true
		h.settle("feat/a")
		if err := os.Mkdir(filepath.Join(a, "too-many"), 0o755); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-h.done:
			h.done <- err
			checkLimitErr(t, err)
		case <-time.After(3 * time.Second):
			t.Fatal("engine kept running after hitting the watch limit")
		}
	})
}

func checkLimitErr(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrWatchLimit) {
		t.Fatalf("err = %v, want ErrWatchLimit", err)
	}
	if runtime.GOOS == "linux" {
		for _, want := range []string{"max_user_watches", "sudo sysctl"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error should explain how to raise the limit (%q): %v", want, err)
			}
		}
	}
}

func TestEngineRunTwice(t *testing.T) {
	r := engineRepo(t)
	r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, nil)
	h.settle("feat/a") // the first Run is certainly running
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.e.Run(ctx); err == nil {
		t.Fatal("second Run should fail")
	}
}

// TestEngineSlowCheckDoesNotBlock: while a merge check runs, file events,
// snapshots and worktree changes carry on, and a result made stale by an
// edit during the check is checked again rather than reported.
func TestEngineSlowCheckDoesNotBlock(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	b := r.AddWorktree("agent-b", "feat/b")
	c := r.AddWorktree("agent-c", "feat/c")
	release, started := make(chan struct{}), make(chan struct{}, 1)
	h := newHarness(t, r, func(e *Engine) {
		e.WrapCheck(func(next CheckFunc) CheckFunc {
			return func(ctx context.Context, pairs []overlap.Pair, sides map[string]merge.Side) []merge.PairResult {
				select {
				case started <- struct{}{}:
				default:
				}
				select { // the first check hangs until released
				case <-release:
				case <-ctx.Done():
				}
				return next(ctx, pairs, sides)
			}
		})
	})
	h.settle("feat/a", "feat/b", "feat/c")

	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatalf("the merge check never started:\n%s", h.dump())
	}

	// The check is stuck. Edits elsewhere are still seen within 2 s...
	from := h.mark()
	start := time.Now()
	r.Write(c, "c.go", "package c\n")
	h.waitFor(from, 2*time.Second, "for an edit during a slow check", updatedWith("feat/c", "c.go"))
	t.Logf("edit reported after %s while a check was stuck", time.Since(start).Round(time.Millisecond))
	// ...a new worktree is found...
	r.AddWorktree("agent-d", "feat/d")
	h.waitFor(from, 3*time.Second, "for a worktree added during a slow check", func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.Name == "feat/d"
	})
	// ...and B resolves the conflict while the stuck check still uses its old work.
	r.Write(b, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "b-fixed.go", "package b\n") // marks the update that carries the fix
	h.waitFor(from, 2*time.Second, "for B's fix", updatedWith("feat/b", "b-fixed.go"))

	from = h.mark()
	close(release)
	res := h.waitFor(from, 4*time.Second, "for the re-check", func(res Result) bool { return res.Kind == ResultChecked })
	if len(res.Conflicts) != 0 {
		t.Fatalf("a stale result was reported: %+v", res.Conflicts)
	}
	time.Sleep(500 * time.Millisecond)
	if n := h.checks.Load(); n != 2 {
		t.Errorf("%d merge checks, want 2 (the stale one and the re-check)", n)
	}
	if m := h.maxChecks.Load(); m != 1 {
		t.Errorf("up to %d merge checks ran at once, want 1", m)
	}
	for _, got := range h.resultsSince(0) {
		if len(got.Conflicts) > 0 {
			t.Errorf("a result reported the stale conflict: %s", got)
		}
	}
}

// TestEngineStalledConsumer: a reader that stops reading never blocks the
// engine, and when it resumes it gets the latest state, not a backlog.
func TestEngineStalledConsumer(t *testing.T) {
	gittest.Slow(t)
	r := engineRepo(t)
	dirs := []string{r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b"), r.AddWorktree("agent-c", "feat/c")}
	e := NewEngine(r.Git(), r.Dir, Config{})
	var snaps atomic.Int64
	snapshot := e.snapshot
	e.snapshot = func(ctx context.Context, a Agent) (Snapshot, error) {
		snaps.Add(1)
		return snapshot(ctx, a)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	defer func() {
		cancel()
		for range e.Results() {
		}
		if err := <-done; err != nil {
			t.Errorf("Run returned %v", err)
		}
	}()

	// Nobody reads for 3 rounds of edits in every worktree.
	time.Sleep(time.Second)
	for round := 1; round <= 3; round++ {
		before := snaps.Load()
		for i, d := range dirs {
			r.Write(d, "shared.go", lines12(map[int]string{round: fmt.Sprint("round ", round, " by ", i)}))
			r.Write(d, fmt.Sprintf("round%d.go", round), "package x\n")
		}
		deadline := time.Now().Add(3 * time.Second)
		for snaps.Load() < before+3 {
			if time.Now().After(deadline) {
				t.Fatalf("round %d: %d of 3 snapshots ran while the reader was stalled: the engine is blocked", round, snaps.Load()-before)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	time.Sleep(time.Second) // let the last checks finish
	if n := e.out.len(); n > 2*len(dirs)+3 {
		t.Errorf("%d results queued for a stalled reader, want a few per agent at most", n)
	}

	// The reader resumes: what it gets ends with the latest state.
	latest := map[string]Result{}
	var last Result
	for {
		select {
		case res := <-e.Results():
			last = res
			if res.Kind == ResultUpdated {
				latest[res.Agent.Name] = res
			}
			continue
		case <-time.After(300 * time.Millisecond):
		}
		break
	}
	for _, name := range []string{"feat/a", "feat/b", "feat/c"} {
		if !hasChange(latest[name], "round3.go") {
			t.Errorf("latest result for %s misses the last edit: %s", name, latest[name])
		}
	}
	if len(last.Overlaps) == 0 || len(last.Conflicts) != 3 {
		t.Errorf("last result should show the shared file and 3 conflicting pairs: %s", last)
	}
}

// TestEngineBaseMoveRechecks: when the base branch moves, every agent is
// re-snapshotted against the new base and every overlapping pair is
// checked again. Merging A's work into main removes A's committed changes
// from its list, so the overlap and conflict go away.
func TestEngineBaseMoveRechecks(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	b := r.AddWorktree("agent-b", "feat/b")
	var diffs atomic.Int64
	h := newHarness(t, r, countBaseDiffs(&diffs))
	h.settle("feat/a", "feat/b")

	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Commit(a, "A's change")
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	h.waitFor(0, 4*time.Second, "with the conflict", func(res Result) bool { return len(res.Conflicts) == 1 })
	time.Sleep(500 * time.Millisecond)

	if got := diffs.Load(); got != 0 {
		t.Errorf("%d base diffs before main moved, want 0", got)
	}

	// main moves forward with an unrelated commit: both agents are
	// re-snapshotted and the pair is checked again, once. Main changed
	// none of the agents' files, so neither is merged with main, and the
	// files main changed are listed once for the merge base both share.
	checks, snapsA, snapsB := h.checks.Load(), h.snapshotCount("feat/a"), h.snapshotCount("feat/b")
	from := h.mark()
	r.Write(r.Dir, "unrelated.txt", "x\n")
	r.Commit(r.Dir, "unrelated")
	h.waitFor(from, 3*time.Second, "for the re-check after main moved", func(res Result) bool { return res.Kind == ResultChecked })
	time.Sleep(500 * time.Millisecond)
	if got := h.checks.Load() - checks; got != 1 {
		t.Errorf("%d merge checks after main moved, want 1", got)
	}
	if got := diffs.Load(); got != 1 {
		t.Errorf("%d base diffs after main moved, want 1 (cached per merge base and tip)", got)
	}
	if h.snapshotCount("feat/a") == snapsA || h.snapshotCount("feat/b") == snapsB {
		t.Errorf("agents were not re-snapshotted after main moved:\n%s", h.dump())
	}
	for _, res := range h.resultsSince(from) {
		if len(res.Conflicts) != 1 || res.Conflicts[0].B.Base {
			t.Fatalf("the A x B conflict should stay, alone, while main moves: %s\n%s", res, h.dump())
		}
	}

	// main takes A's work. A has nothing left to merge, so A x B goes, but
	// B still conflicts with main: B vs main replaces A x B, with no
	// moment where no conflict is reported.
	from = h.mark()
	start := time.Now()
	r.Run(r.Dir, "merge", "--no-edit", "feat/a")
	h.waitFor(from, 3*time.Second, "for A's merged work to drop out", func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.Name == "feat/a" && !hasChange(res, "shared.go")
	})
	final := h.waitFor(from, 4*time.Second, "for B vs main to replace A x B", func(res Result) bool {
		return len(res.Overlaps) == 0 && len(res.Conflicts) == 1 && res.Conflicts[0].B.Base
	})
	t.Logf("B vs main reported %s after main took A's work", time.Since(start).Round(time.Millisecond))
	cf := final.Conflicts[0]
	if cf.A.Name != "feat/b" || cf.B.Name != "main" || conflictFiles(cf) != "[shared.go content]" {
		t.Errorf("conflict = %+v, want feat/b vs main on shared.go (content)", cf)
	}
	for _, res := range h.resultsSince(from) {
		if len(res.Conflicts) == 0 {
			t.Fatalf("a result reported no conflict while A x B became B vs main: %s\n%s", res, h.dump())
		}
	}
}

// countBaseDiffs counts how often the engine lists the files the base
// branch changed since an agent's merge base.
func countBaseDiffs(n *atomic.Int64) func(*Engine) {
	return func(e *Engine) {
		diff := e.baseDiff
		e.baseDiff = func(ctx context.Context, from, to string) map[string]bool {
			n.Add(1)
			return diff(ctx, from, to)
		}
	}
}

// TestEngineBaseConflict: main moves on with a change that conflicts with
// an agent's uncommitted work, and the agent is reported as conflicting
// with main. Its later edits are checked against main again, re-using the
// list of files main changed, and the conflict goes when the agent's work
// no longer touches main's change.
func TestEngineBaseConflict(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	var diffs atomic.Int64
	h := newHarness(t, r, countBaseDiffs(&diffs))
	h.settle("feat/a")

	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	h.waitFor(0, 3*time.Second, "for A's edit", updatedWith("feat/a", "shared.go"))
	if diffs.Load() != 0 || h.checks.Load() != 0 {
		t.Fatalf("%d base diffs and %d checks while main had not moved, want none", diffs.Load(), h.checks.Load())
	}

	from := h.mark()
	start := time.Now()
	r.Write(r.Dir, "shared.go", lines12(map[int]string{4: "main"}))
	r.Commit(r.Dir, "main changes line 4")
	res := h.waitFor(from, 4*time.Second, "for feat/a vs main", func(res Result) bool { return len(res.Conflicts) == 1 })
	t.Logf("conflict with main reported %s after the commit", time.Since(start).Round(time.Millisecond))
	cf := res.Conflicts[0]
	wantA, wantB := merge.AgentRef{ID: a, Name: "feat/a"}, merge.AgentRef{ID: "base:main", Name: "main", Base: true}
	if cf.A != wantA || cf.B != wantB || conflictFiles(cf) != "[shared.go content]" {
		t.Errorf("conflict = %+v, want feat/a vs main on shared.go (content)", cf)
	}
	// The inputs the daemon re-checks: A's head and blob, main's tip.
	f := cf.Files[0]
	if cf.HeadA != r.Run(a, "rev-parse", "HEAD") || cf.HeadB != r.Run(r.Dir, "rev-parse", "main") ||
		f.A.Blob != r.Run(a, "hash-object", "shared.go") || f.B.Blob != r.Run(r.Dir, "rev-parse", "main:shared.go") || f.Base.Blob == "" {
		t.Errorf("conflict inputs = heads %s %s, %+v", cf.HeadA, cf.HeadB, f)
	}
	if got := res.String(); !strings.Contains(got, "conflicts: feat/a vs main: shared.go (content)") {
		t.Errorf("result line %q should name the conflict with main", got)
	}

	// Another edit by A is checked against main again; the files main
	// changed since A's merge base are not listed again.
	checks := h.checks.Load()
	from = h.mark()
	r.Write(a, "shared.go", lines12(map[int]string{4: "A", 10: "A ten"}))
	h.waitFor(from, 3*time.Second, "for the re-check of A's new edit", func(res Result) bool { return res.Kind == ResultChecked })
	if got := h.checks.Load() - checks; got != 1 {
		t.Errorf("%d merge checks after A's edit, want 1", got)
	}
	if got := diffs.Load(); got != 1 {
		t.Errorf("%d base diffs, want 1 (cached per merge base and tip)", got)
	}

	// A undoes its work: nothing left to conflict with main.
	from = h.mark()
	r.Write(a, "shared.go", lines12(nil))
	h.waitFor(from, 3*time.Second, "for the conflict with main to go", func(res Result) bool {
		return res.Kind == ResultUpdated && len(res.Changes) == 0 && len(res.Conflicts) == 0
	})
}

// TestEngineBranchSwitch: switching branch changes HEAD but no working
// file; the worktree is re-snapshotted and reported under its new name.
func TestEngineBranchSwitch(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, nil)
	h.settle("feat/a")
	before := h.totalSnapshots()

	from := h.mark()
	r.Run(a, "switch", "-q", "-c", "feat/renamed")
	res := h.waitFor(from, 3*time.Second, "under the new branch name", func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.Name == "feat/renamed"
	})
	if res.Agent.ID != a || res.Agent.Worktree.Branch != "refs/heads/feat/renamed" {
		t.Errorf("agent = %+v, want %s on feat/renamed", res.Agent, a)
	}
	time.Sleep(time.Second)
	if got := h.totalSnapshots() - before; got != 1 {
		t.Errorf("branch switch caused %d snapshots, want 1", got)
	}

	// A detached HEAD that moves is seen too.
	r.Write(r.Dir, "later.txt", "x\n")
	r.Commit(r.Dir, "later")
	main := r.Run(r.Dir, "rev-parse", "HEAD")
	from = h.mark()
	r.Run(a, "switch", "-q", "--detach", main)
	h.waitFor(from, 3*time.Second, "for the detached HEAD", func(res Result) bool {
		return res.Kind == ResultUpdated && res.Agent.ID == a && res.Agent.Worktree.Detached
	})
}

// TestEngineCommitMovesHead: a commit changes no working file, but it
// moves the agent's branch. The agent is re-snapshotted once, and the
// result carries the new head. Still true after `git pack-refs` removed
// the branch's loose ref and its folder, which the next commit recreates.
func TestEngineCommitMovesHead(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	h := newHarness(t, r, nil)
	h.settle("feat/a")

	commit := func(file string) {
		t.Helper()
		from := h.mark()
		r.Write(a, file, "package app\n")
		h.waitFor(from, 3*time.Second, "for the edit to "+file, updatedWith("feat/a", file))
		time.Sleep(time.Second) // the edit's events are over
		before := h.snapshotCount("feat/a")

		from = h.mark()
		r.Commit(a, "add "+file)
		head := r.Run(a, "rev-parse", "HEAD")
		res := h.waitFor(from, 3*time.Second, "with the head after committing "+file, func(res Result) bool {
			return res.Kind == ResultUpdated && res.Agent.ID == a && res.Agent.Worktree.Head == head
		})
		if !hasChange(res, file) {
			t.Errorf("committed %s is no longer the agent's change: %s", file, res)
		}
		time.Sleep(time.Second)
		if got := h.snapshotCount("feat/a") - before; got != 1 {
			t.Errorf("committing %s caused %d snapshots, want 1", file, got)
		}
	}
	commit("src/one.go")

	r.Run(r.Dir, "pack-refs", "--all")
	if _, err := os.Stat(filepath.Join(r.Dir, ".git", "refs", "heads", "feat")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pack-refs kept the refs/heads/feat folder (%v); the test needs it gone", err)
	}
	commit("src/two.go")
}

// TestEngineReady: ResultReady comes once, after every agent's first
// snapshot.
func TestEngineReady(t *testing.T) {
	r := engineRepo(t)
	r.AddWorktree("agent-a", "feat/a")
	r.AddWorktree("agent-b", "feat/b")
	h := newHarness(t, r, nil)
	ready := h.waitFor(0, 5*time.Second, "ready", func(res Result) bool { return res.Kind == ResultReady })
	seen := map[string]bool{}
	for _, res := range h.resultsSince(0) {
		if res.Kind == ResultReady {
			break
		}
		if res.Kind == ResultUpdated {
			seen[res.Agent.Name] = true
		}
	}
	if !seen["feat/a"] || !seen["feat/b"] {
		t.Errorf("ready came before every first snapshot: %s\n%s", ready, h.dump())
	}
}

// TestEngineReadyWaitsForChecks proves Ready is not sent while the merge
// checks the first snapshots called for are still running, and that it
// carries their conflicts: a reader acting on Ready (as `enodia up` does)
// must never see "no conflicts" just because a check had not finished.
func TestEngineReadyWaitsForChecks(t *testing.T) {
	r := engineRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	b := r.AddWorktree("agent-b", "feat/b")
	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	release, started := make(chan struct{}), make(chan struct{}, 1)
	h := newHarness(t, r, func(e *Engine) {
		e.WrapCheck(func(next CheckFunc) CheckFunc {
			return func(ctx context.Context, pairs []overlap.Pair, sides map[string]merge.Side) []merge.PairResult {
				select {
				case started <- struct{}{}:
				default:
				}
				select { // checks hang until released
				case <-release:
				case <-ctx.Done():
				}
				return next(ctx, pairs, sides)
			}
		})
	})
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatalf("the first merge check never started:\n%s", h.dump())
	}
	time.Sleep(300 * time.Millisecond) // time for a wrong Ready to arrive
	for _, res := range h.resultsSince(0) {
		if res.Kind == ResultReady {
			t.Fatalf("ready was sent while the first merge check was still running:\n%s", h.dump())
		}
	}

	close(release)
	ready := h.waitFor(0, 4*time.Second, "ready after the check", func(res Result) bool { return res.Kind == ResultReady })
	if len(ready.Conflicts) != 1 || fmt.Sprint(ready.Conflicts[0].Paths()) != "[shared.go]" {
		t.Errorf("ready should carry the conflict on shared.go: %s\n%s", ready, h.dump())
	}
}

// conflictFiles lists a conflict's files as path and type, leaving out
// the blobs: [path type ...].
func conflictFiles(c merge.Conflict) string {
	var out []string
	for _, f := range c.Files {
		out = append(out, f.Path+" "+string(f.Type))
	}
	return "[" + strings.Join(out, " ") + "]"
}
