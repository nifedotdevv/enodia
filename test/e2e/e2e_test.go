//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gittest"
)

const (
	pollEvery   = 20 * time.Millisecond
	pollTimeout = 10 * time.Second
	file        = "calc.go"
)

// bin is the enodia binary TestMain builds.
var bin string

func TestMain(m *testing.M) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err == nil {
		_, err = os.Stat(filepath.Join(root, "go.mod"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: cannot find the module root:", err)
		os.Exit(1)
	}
	bin = filepath.Join(root, "bin", "enodia")
	build := exec.Command("go", "build", "-o", bin, "./cmd/enodia")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: building %s: %v\n%s", bin, err, out)
		os.Exit(1)
	}

	// Ctrl-C or a kill still stops every daemon and removes every temp
	// folder: t.Cleanup does not run when the test process is signalled.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		sig := <-sigs
		fmt.Fprintf(os.Stderr, "e2e: %v: stopping daemons and removing temp folders\n", sig)
		runTraps()
		os.Exit(130)
	}()
	os.Exit(m.Run())
}

var traps struct {
	sync.Mutex
	fns []func()
}

// always registers fn to run once, when the test ends (pass or fail) or
// when the test process is interrupted, whichever comes first.
func always(t *testing.T, fn func()) {
	once := sync.OnceFunc(fn)
	traps.Lock()
	traps.fns = append(traps.fns, once)
	traps.Unlock()
	t.Cleanup(once)
}

func runTraps() {
	traps.Lock()
	defer traps.Unlock()
	for i := len(traps.fns) - 1; i >= 0; i-- {
		traps.fns[i]()
	}
}

// harness is one repository with agents A and B, and its daemon.
type harness struct {
	t    *testing.T
	r    *gittest.Repo
	a, b string // worktrees
	env  []string
	pid  int
}

// calc is the shared file: 20 small functions, one per line, with the
// given lines replaced.
func calc(edits map[int]string) string {
	var b strings.Builder
	b.WriteString("package calc\n")
	for i := 2; i <= 20; i++ {
		if e, ok := edits[i]; ok {
			b.WriteString(e + "\n")
		} else {
			fmt.Fprintf(&b, "func f%02d() int { return %d }\n", i, i)
		}
	}
	return b.String()
}

func newHarness(t *testing.T) *harness {
	r := gittest.NewRepo(t)
	// t.TempDir's own removal does not run when the process is signalled:
	// remove the repository's temp folder, and the (then empty) folder the
	// testing package made for it.
	tmp := filepath.Dir(r.Dir)
	always(t, func() { os.RemoveAll(tmp); os.Remove(filepath.Dir(tmp)) })
	run, err := os.MkdirTemp("", "enodia-e2e-") // short: socket paths have a length limit
	if err != nil {
		t.Fatal(err)
	}
	always(t, func() { os.RemoveAll(run) })

	r.Write(r.Dir, file, calc(nil))
	r.Commit(r.Dir, "add calc.go")
	h := &harness{t: t, r: r, a: r.AddWorktree("agent-a", "feat/a"), b: r.AddWorktree("agent-b", "feat/b")}
	// The daemon inherits this environment: the same isolated git config
	// as every git call in the tests, and private socket and log folders.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "ENODIA_") && !strings.HasPrefix(kv, "XDG_") {
			h.env = append(h.env, kv)
		}
	}
	h.env = append(h.env, r.Vars()...)
	h.env = append(h.env, "XDG_RUNTIME_DIR="+filepath.Join(run, "run"), "XDG_STATE_HOME="+filepath.Join(run, "state"))
	return h
}

// enodia runs the real binary in the main worktree.
func (h *harness) enodia(args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	return h.enodiaIn(h.r.Dir, args...)
}

// enodiaIn runs the real binary in dir.
func (h *harness) enodiaIn(dir string, args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir, cmd.Env = dir, h.env
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		code = exit.ExitCode()
	default:
		h.t.Fatalf("enodia %s: %v", strings.Join(args, " "), err)
	}
	return out.String(), errOut.String(), code
}

func (h *harness) status() daemon.Status {
	h.t.Helper()
	out, errOut, code := h.enodia("status", "--json")
	if code != 0 && code != 1 {
		h.t.Fatalf("enodia status --json: exit %d\n%s%s", code, out, errOut)
	}
	var st daemon.Status
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		h.t.Fatalf("enodia status --json: %v\n%s", err, out)
	}
	return st
}

// poll reads `enodia status --json` until ok accepts it, failing after
// pollTimeout. It returns the accepted status, the time since start, and
// every status read on the way.
func (h *harness) poll(what string, start time.Time, ok func(daemon.Status) bool) (daemon.Status, time.Duration, []daemon.Status) {
	h.t.Helper()
	var seen []daemon.Status
	for {
		st := h.status()
		seen = append(seen, st)
		if ok(st) {
			return st, time.Since(start), seen
		}
		if time.Since(start) > pollTimeout {
			h.t.Fatalf("no %s within %s; last status:\n%s\ndaemon log:\n%s", what, pollTimeout, describe(st), h.log())
		}
		time.Sleep(pollEvery)
	}
}

func (h *harness) up() {
	h.t.Helper()
	always(h.t, h.down)
	out, errOut, code := h.enodia("up")
	if code != 0 || !strings.Contains(out, "running for") {
		h.t.Fatalf("enodia up: exit %d\n%s%s", code, out, errOut)
	}
	st, took, _ := h.poll("ready status", time.Now(), func(st daemon.Status) bool { return st.Ready })
	h.pid = st.Daemon.PID
	h.t.Logf("daemon pid %d ready; status --json answered ready after %s", h.pid, took.Round(time.Millisecond))
}

// down stops the daemon, killing it if `enodia down` cannot.
func (h *harness) down() {
	out, errOut, code := h.enodia("down")
	if code != 0 {
		h.t.Errorf("enodia down: exit %d\n%s%s", code, out, errOut)
	}
	if h.pid == 0 {
		return
	}
	p, err := os.FindProcess(h.pid)
	if err != nil {
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for p.Signal(syscall.Signal(0)) == nil {
		if time.Now().After(deadline) {
			h.t.Errorf("daemon %d still running after enodia down; killing it", h.pid)
			p.Kill()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *harness) log() string {
	matches, _ := filepath.Glob(filepath.Join(h.envValue("XDG_STATE_HOME"), "enodia", "*", "daemon.log"))
	var b strings.Builder
	for _, m := range matches {
		data, _ := os.ReadFile(m)
		b.Write(data)
	}
	return b.String()
}

func (h *harness) envValue(key string) string {
	for _, kv := range h.env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v
		}
	}
	return ""
}

// gitState is everything a merge or commit would change: every ref, each
// worktree's HEAD, any merge in progress, and the number of commits. Refs
// under refs/enodia/, Enodia's own, are left out.
func (h *harness) gitState() string {
	h.t.Helper()
	var b strings.Builder
	for _, line := range strings.Split(h.r.Run(h.r.Dir, "for-each-ref", "--format=%(refname) %(objectname)"), "\n") {
		if !strings.HasPrefix(line, "refs/enodia/") {
			b.WriteString(line + "\n")
		}
	}
	for _, wt := range []string{h.r.Dir, h.a, h.b} {
		fmt.Fprintf(&b, "\n%s HEAD %s", filepath.Base(wt), h.r.Run(wt, "rev-parse", "HEAD"))
		for _, f := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD"} {
			if _, err := os.Stat(h.r.Run(wt, "rev-parse", "--path-format=absolute", "--git-path", f)); err == nil {
				b.WriteString(" " + f)
			}
		}
	}
	b.WriteString("\ncommits " + h.r.Run(h.r.Dir, "rev-list", "--exclude=refs/enodia/*", "--all", "--count"))
	return b.String()
}

func (h *harness) checkExit(want int) {
	h.t.Helper()
	out, errOut, code := h.enodia("status", "--check")
	if code != want {
		h.t.Errorf("enodia status --check: exit %d, want %d\n%s%s", code, want, out, errOut)
	}
}

func describe(st daemon.Status) string {
	var b strings.Builder
	fmt.Fprintf(&b, "ready %v\n", st.Ready)
	for _, a := range st.Agents {
		fmt.Fprintf(&b, "agent %s: %d changed\n", a.Name, a.ChangedFiles)
	}
	for _, o := range st.Overlaps {
		fmt.Fprintf(&b, "overlap %s: %v\n", o.File, names(o.Agents))
	}
	for _, c := range st.Conflicts {
		fmt.Fprintf(&b, "conflict %s\n", conflictString(c))
	}
	return b.String()
}

func names(refs []daemon.AgentRef) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Name
	}
	return out
}

func conflictString(c daemon.ConflictStatus) string {
	with := " x "
	if c.B.Base {
		with = " vs "
	}
	return c.A.Name + with + c.B.Name + ": " + c.File + " (" + c.Type + ")"
}

func conflicts(st daemon.Status) []string {
	out := []string{}
	for _, c := range st.Conflicts {
		out = append(out, conflictString(c))
	}
	return out
}

func overlapOf(st daemon.Status, f string) []string {
	for _, o := range st.Overlaps {
		if o.File == f {
			return names(o.Agents)
		}
	}
	return nil
}

// changedSince reports whether the agent's newest change is from since or
// later. File times come from a coarse kernel clock that can lag
// time.Now() by a few milliseconds, hence the margin.
func changedSince(st daemon.Status, name string, since time.Time) bool {
	for _, a := range st.Agents {
		if a.Name == name {
			return a.LastChange != nil && !a.LastChange.Before(since.Add(-50*time.Millisecond))
		}
	}
	return false
}

// TestGate runs the Phase 1 gate with the real binary: Enodia flags a
// conflict between two agents, and between an agent and main, before
// any merge, and never merges or commits anything itself.
func TestGate(t *testing.T) {
	h := newHarness(t)
	h.up()
	var timings []string
	record := func(name string, d time.Duration, note string) {
		if name == "" {
			timings = append(timings, fmt.Sprintf("  %-34s %6s%s", "", "", note))
			return
		}
		timings = append(timings, fmt.Sprintf("  %-34s %6s%s", name, d.Round(time.Millisecond), note))
	}
	defer func() {
		t.Logf("detection times (edit or commit -> visible in enodia status):\n%s", strings.Join(timings, "\n"))
	}()

	// Scenario 1: A and B change the same lines differently.
	before := h.gitState()
	h.r.Write(h.a, file, calc(map[int]string{8: "func f08() int { return 800 } // A", 9: "func f09() int { return 900 } // A"}))
	time.Sleep(100 * time.Millisecond) // agents rarely save in the same instant
	start := time.Now()
	h.r.Write(h.b, file, calc(map[int]string{8: "func f08() int { return -8 } // B", 9: "func f09() int { return -9 } // B"}))
	st, took, _ := h.poll("conflict between A and B", start, func(st daemon.Status) bool { return len(st.Conflicts) > 0 })
	record("1. conflict A x B", took, "")
	if got, want := conflicts(st), []string{"feat/a x feat/b: calc.go (content)"}; !equal(got, want) {
		t.Fatalf("scenario 1 conflicts = %q, want %q", got, want)
	}
	if after := h.gitState(); after != before {
		t.Fatalf("scenario 1: a merge or commit happened:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	h.checkExit(1)

	// Scenario 2: both start again; A changes the top of the file and B the
	// bottom. They overlap on the file but merge cleanly.
	before = h.gitState()
	start = time.Now()
	h.r.Write(h.a, file, calc(map[int]string{2: "func f02() int { return 200 } // A"}))
	h.r.Write(h.b, file, calc(map[int]string{19: "func f19() int { return -19 } // B"}))
	st, took, _ = h.poll("clean overlap", start, func(st daemon.Status) bool {
		return len(st.Conflicts) == 0 && changedSince(st, "feat/a", start) && changedSince(st, "feat/b", start)
	})
	record("2. clean overlap, conflict cleared", took, "")
	if got := overlapOf(st, file); !equal(got, []string{"feat/a", "feat/b"}) {
		t.Fatalf("scenario 2: overlap on %s = %q, want feat/a and feat/b\n%s", file, got, describe(st))
	}
	if after := h.gitState(); after != before {
		t.Fatalf("scenario 2: a merge or commit happened:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	h.checkExit(0)

	// Scenario 3a: main moves on with a change to the line A is changing.
	start = time.Now()
	h.r.Write(h.r.Dir, file, calc(map[int]string{2: "func f02() int { return 2000 } // main"}))
	h.r.Commit(h.r.Dir, "main changes f02")
	st, took, _ = h.poll("conflict between A and main", start, func(st daemon.Status) bool { return len(st.Conflicts) > 0 })
	record("3a. conflict A vs main", took, "")
	if got, want := conflicts(st), []string{"feat/a vs main: calc.go (content)"}; !equal(got, want) {
		t.Fatalf("scenario 3a conflicts = %q, want %q", got, want)
	}
	h.checkExit(1)

	// Scenario 3b: A drops its change, catches up with main, then A and B
	// change the same line differently. A's work is merged into main: the
	// A x B conflict must turn into B vs main, with no status in between
	// that shows no conflict.
	h.r.Write(h.a, file, calc(nil))
	h.r.Run(h.a, "merge", "-q", "--ff-only", "main")
	start = time.Now()
	h.poll("no conflict once A caught up with main", start, func(st daemon.Status) bool { return len(st.Conflicts) == 0 })
	h.r.Write(h.a, file, calc(map[int]string{2: "func f02() int { return 2000 } // main", 12: "func f12() int { return 1200 } // A"}))
	h.r.Write(h.b, file, calc(map[int]string{12: "func f12() int { return -12 } // B", 19: "func f19() int { return -19 } // B"}))
	start = time.Now()
	st, _, _ = h.poll("conflict between A and B", start, func(st daemon.Status) bool { return len(st.Conflicts) > 0 })
	if got, want := conflicts(st), []string{"feat/a x feat/b: calc.go (content)"}; !equal(got, want) {
		t.Fatalf("scenario 3b conflicts before the merge = %q, want %q", got, want)
	}
	h.r.Commit(h.a, "A's work")
	h.poll("the A x B conflict after A's commit", time.Now(), func(st daemon.Status) bool {
		return changedSince(st, "feat/a", time.Time{}) && len(st.Conflicts) == 1 && !st.Conflicts[0].B.Base
	})
	logFrom := len(h.log())
	start = time.Now()
	h.r.Run(h.r.Dir, "merge", "-q", "--ff-only", "feat/a")
	st, took, seen := h.poll("B vs main after A's work landed", start, func(st daemon.Status) bool {
		got := conflicts(st)
		return len(got) == 1 && got[0] == "feat/b vs main: calc.go (content)"
	})
	record("3b. A lands on main: B vs main", took, fmt.Sprintf(" (%d status reads, none without a conflict)", len(seen)))
	for _, s := range seen {
		if len(s.Conflicts) == 0 {
			t.Fatalf("scenario 3b: a status showed no conflict while A x B became B vs main:\n%s", describe(s))
		}
	}
	// Status reads are samples; the daemon log has one line per result.
	results := 0
	for _, line := range strings.Split(h.log()[logFrom:], "\n") {
		if strings.Contains(line, " | conflicts: ") {
			results++
			if strings.HasSuffix(line, " | conflicts: none") {
				t.Fatalf("scenario 3b: a result reported no conflict while A x B became B vs main:\n%s", line)
			}
		}
	}
	if results == 0 {
		t.Fatalf("scenario 3b: no results logged after the merge; log:\n%s", h.log())
	}
	record("", 0, fmt.Sprintf("     (and %d daemon results, none without a conflict)", results))
	h.checkExit(1)
}

// claimOf returns "agent(kind)" for the claim on f, or "".
func claimOf(st daemon.Status, f string) string {
	for _, c := range st.Claims {
		if c.File == f {
			return c.Agent.Name + "(" + c.Kind + ")"
		}
	}
	return ""
}

// TestClaims runs claims with the real binary: enodia init, a first-change
// claim, enodia claim and a refusal, status, enodia down and up with the
// claims read back from git, and a claim passing on when its owner's
// change is gone. No ref outside refs/enodia/ moves, and refs/enodia/
// holds only the claims log.
func TestClaims(t *testing.T) {
	h := newHarness(t)
	out, errOut, code := h.enodia("init")
	if code != 0 || !strings.Contains(out, "claims log refs/enodia/claims created") {
		t.Fatalf("enodia init: exit %d\n%s%s", code, out, errOut)
	}
	before := h.gitState()
	h.up()

	start := time.Now()
	h.r.Write(h.a, file, calc(map[int]string{3: "func f03() int { return 300 } // A"}))
	_, took, _ := h.poll("A's first-change claim", start, func(st daemon.Status) bool { return claimOf(st, file) == "feat/a(first_change)" })
	t.Logf("edit -> first-change claim in enodia status: %s", took.Round(time.Millisecond))
	h.r.Write(h.b, file, calc(map[int]string{17: "func f17() int { return -17 } // B"}))
	st, _, _ := h.poll("the overlap", time.Now(), func(st daemon.Status) bool { return len(overlapOf(st, file)) == 2 })
	if got := claimOf(st, file); got != "feat/a(first_change)" {
		t.Fatalf("after B changes %s too, its claim is %q; want A's", file, got)
	}
	since := st.Claims[0].Since

	claimed := time.Now()
	if out, errOut, code := h.enodiaIn(filepath.Join(h.a), "claim", "docs/PLAN.md"); code != 0 || !strings.Contains(out, "claimed  docs/PLAN.md") {
		t.Fatalf("enodia claim in A's worktree: exit %d\n%s%s", code, out, errOut)
	}
	if out, _, code := h.enodiaIn(h.b, "claim", file); code != 1 || !strings.Contains(out, "taken  "+file+"  feat/a, first change since") {
		t.Errorf("enodia claim of A's file in B's worktree: exit %d, want 1\n%s", code, out)
	}
	if _, errOut, code := h.enodia("claim", file); code != 1 || !strings.Contains(errOut, "not in an agent's worktree") {
		t.Errorf("enodia claim in the main checkout: exit %d\n%s", code, errOut)
	}
	st, _, _ = h.poll("the claims written", time.Now(), func(st daemon.Status) bool {
		return st.Daemon.ClaimsLog.Pending == 0 && claimOf(st, "docs/PLAN.md") != "" && st.Daemon.ClaimsLog.Written != nil && st.Daemon.ClaimsLog.Written.After(claimed)
	})
	t.Logf("enodia claim -> refs/enodia/claims written: %s (gathered for up to 1 s)", st.Daemon.ClaimsLog.Written.Sub(claimed).Round(time.Millisecond))
	out, _, _ = h.enodia("status")
	for _, s := range []string{"Claims (2)", "calc.go       feat/a  first change", "docs/PLAN.md  feat/a  explicit"} {
		if !strings.Contains(out, s) {
			t.Errorf("enodia status should contain %q:\n%s", s, out)
		}
	}

	// Restart: the next daemon reads the claims back from git.
	h.down()
	logged := h.r.Run(h.r.Dir, "cat-file", "blob", "refs/enodia/claims:claims.json")
	for _, s := range []string{`"path": "calc.go"`, `"path": "docs/PLAN.md"`} {
		if !strings.Contains(logged, s) {
			t.Errorf("claims.json after enodia down should contain %s:\n%s", s, logged)
		}
	}
	h.up()
	st = h.status()
	if got := []string{claimOf(st, file), claimOf(st, "docs/PLAN.md")}; !equal(got, []string{"feat/a(first_change)", "feat/a(explicit)"}) || len(st.Claims) != 2 {
		t.Fatalf("claims after a restart = %q\n%s", got, describe(st))
	}
	if !st.Claims[0].Since.Equal(since) {
		t.Errorf("calc.go claimed since %v after the restart, want %v", st.Claims[0].Since, since)
	}

	// A drops its change: the claim passes to B, which still changes the file.
	start = time.Now()
	h.r.Write(h.a, file, calc(nil))
	_, took, _ = h.poll("the claim passing to B", start, func(st daemon.Status) bool { return claimOf(st, file) == "feat/b(first_change)" })
	t.Logf("owner's change undone -> claim passed on: %s", took.Round(time.Millisecond))
	h.down()

	if after := h.gitState(); after != before {
		t.Errorf("a ref outside refs/enodia/ moved:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if refs := h.r.Run(h.r.Dir, "for-each-ref", "--format=%(refname)", "refs/enodia/"); refs != "refs/enodia/claims" {
		t.Errorf("refs under refs/enodia/: %q, want only the claims log", refs)
	}
	t.Logf("claims log: %s commits", h.r.Run(h.r.Dir, "rev-list", "--count", "refs/enodia/claims"))
}

func equal(a, b []string) bool {
	return strings.Join(a, "\x00") == strings.Join(b, "\x00") && len(a) == len(b)
}

// hook runs the real `enodia hook claude-code` in dir with payload on
// stdin and no git on PATH, as Claude Code would run it, and returns its
// output and its whole time, process start included.
func (h *harness) hook(dir string, payload []byte) (stdout, stderr string, code int, took time.Duration) {
	h.t.Helper()
	cmd := exec.Command(bin, "hook", "claude-code")
	cmd.Dir = dir
	noGit := h.t.TempDir()
	for _, kv := range h.env {
		if !strings.HasPrefix(kv, "PATH=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "PATH="+noGit)
	cmd.Stdin = bytes.NewReader(payload)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	start := time.Now()
	err := cmd.Run()
	took = time.Since(start)
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		code = exit.ExitCode()
	default:
		h.t.Fatalf("enodia hook claude-code: %v", err)
	}
	return out.String(), errOut.String(), code, took
}

// recorded is a payload Claude Code sent in the hooks spike, moved into
// worktree and, if it names a file, aimed at its calc.go.
func recorded(t *testing.T, fixture, worktree string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "hooks", "testdata", "claude-code", fixture))
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("/home/user/enodia-spike/repo"), []byte(worktree))
	return bytes.ReplaceAll(data, []byte(worktree+"/notes/a.txt"), []byte(worktree+"/"+file))
}

// recordedEdit is the PreToolUse payload Claude Code sent for an Edit in
// the hooks spike, moved into worktree and aimed at its calc.go.
func recordedEdit(t *testing.T, worktree string) []byte {
	return recorded(t, "edit-main-thread.json", worktree)
}

// recordedSession is the session's ID in the main-thread fixtures.
const recordedSession = "590d90c2-e71c-410a-9b12-569ab80ac354"

// inSession gives a recorded main-thread payload another session ID: a
// new listener, told nothing yet.
func inSession(payload []byte, session string) []byte {
	return bytes.ReplaceAll(payload, []byte(recordedSession), []byte(session))
}

// hookOut is what the hook printed, as Claude Code reads it.
type hookOut struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		AdditionalContext        string `json:"additionalContext"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

// runHook runs the hook and decodes what it printed; "" decodes to zero.
func (h *harness) runHook(dir string, payload []byte) (hookOut, time.Duration) {
	h.t.Helper()
	out, errOut, code, took := h.hook(dir, payload)
	var o hookOut
	if code != 0 || errOut != "" {
		h.t.Fatalf("hook: exit %d, stderr %q", code, errOut)
	}
	if out != "" {
		if err := json.Unmarshal([]byte(out), &o); err != nil || !strings.HasSuffix(out, "\n") || strings.Count(out, "\n") != 1 {
			h.t.Fatalf("hook printed %q: not one JSON line (%v)", out, err)
		}
		if d := o.HookSpecificOutput.PermissionDecision; d != "" && d != "deny" {
			h.t.Fatalf("hook answered %q: Enodia never answers allow or ask", d)
		}
	}
	return o, took
}

// TestHook: the real binary as a Claude Code hook, with no git on PATH.
// With the daemon up it reaches the daemon, and status counts the calls:
// an edit into a conflict from a session never told about it is blocked,
// each call re-checking the conflict by reading files; from one session
// the retry and every later call print nothing. With the daemon down it
// prints nothing and exits 0. Prints the hook's whole time per call,
// process start included, for both paths.
func TestHook(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.r.Write(h.a, file, calc(map[int]string{8: "func f08() int { return 800 } // A"}))
	h.r.Write(h.b, file, calc(map[int]string{8: "func f08() int { return -8 } // B"}))
	h.poll("conflict between A and B", time.Now(), func(st daemon.Status) bool { return len(st.Conflicts) == 1 })

	const n = 300
	payload := recordedEdit(t, h.a)
	measure := func(what string, payloadFor func(i int) []byte, check func(i int, o hookOut)) (p50, p99, max time.Duration) {
		took := make([]time.Duration, n)
		for i := range took {
			o, d := h.runHook(h.a, payloadFor(i))
			check(i, o)
			took[i] = d
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		p50, p99, max = took[n/2], took[n*99/100-1], took[n-1]
		t.Logf("hook, whole process (exec to exit), %s, %d calls: p50 %s, p99 %s, max %s (PRD budget 50 ms; fails open at 200 ms)",
			what, n, p50.Round(100*time.Microsecond), p99.Round(100*time.Microsecond), max.Round(100*time.Microsecond))
		return p50, p99, max
	}
	_, p99, _ := measure("new session each call: re-check and block", func(i int) []byte { return inSession(payload, fmt.Sprintf("s-%d", i)) },
		func(i int, o hookOut) {
			if o.HookSpecificOutput.PermissionDecision != "deny" || !strings.HasPrefix(o.HookSpecificOutput.PermissionDecisionReason, "Enodia blocked this edit once: ") {
				t.Fatalf("call %d: %+v, want a block", i, o)
			}
		})
	st := h.status()
	if hs := st.Daemon.Hooks; hs != nil {
		t.Logf("daemon's time per check_edit, re-check and block: p50 %.3f ms, p99 %.3f ms, max %.3f ms", hs.P50Ms, hs.P99Ms, hs.MaxMs)
	}
	_, p99told, _ := measure("one session: blocked once, then told", func(int) []byte { return payload },
		func(i int, o hookOut) {
			if blocked := o.HookSpecificOutput.PermissionDecision == "deny"; blocked != (i == 0) || i > 0 && o != (hookOut{}) {
				t.Fatalf("call %d: %+v, want a block on the first call only, then nothing", i, o)
			}
		})

	st = h.status()
	hs := st.Daemon.Hooks
	if hs == nil || hs.Calls != 2*n {
		t.Fatalf("status counts %+v hook calls, want %d: the hook did not reach the daemon\nlog:\n%s", hs, 2*n, h.log())
	}
	t.Logf("daemon's time per check_edit, mostly told: p50 %.3f ms, p99 %.3f ms, max %.3f ms", hs.P50Ms, hs.P99Ms, hs.MaxMs)
	if c := st.Daemon.Counters; c.Blocks != n+1 || c.Retries != 1 {
		t.Errorf("counters %+v, want %d blocks and 1 retry", c, n+1)
	}
	out, errOut, code := h.enodia("status")
	if code != 0 || !strings.Contains(out, fmt.Sprintf("Hooks: %d calls, answered in ", 2*n)) {
		t.Errorf("enodia status: exit %d, want 0 and a Hooks line:\n%s%s", code, out, errOut)
	}
	if strings.Contains(h.log(), "hooks will not find") {
		t.Errorf("the daemon says hooks will not find it:\n%s", h.log())
	}
	for what, d := range map[string]time.Duration{"re-check and block": p99, "told": p99told} {
		if d > 200*time.Millisecond {
			t.Errorf("hook p99 %s (%s), over the 200 ms fail-open limit", d, what)
		}
	}

	h.down()
	o, d := h.runHook(h.a, payload)
	t.Logf("hook with no daemon: printed %v in %s", o != (hookOut{}), d.Round(100*time.Microsecond))
	if o != (hookOut{}) || d > 200*time.Millisecond {
		t.Errorf("hook with no daemon: %+v, took %s; want no output, under 200 ms", o, d)
	}
}

// TestWarnings: what agents see, through the real binary and recorded
// payloads. With the default enodia.enforce (once): a session starting in
// B gets a roster; B's Read of the conflicted file is warned with the
// conflict (re-checked) and A's change, and B's first edit is still
// blocked once (a Read's warning is easy to carry on past), its retry going
// through; A, never told, is blocked once and its retry goes through; an
// edit made right after a change, before
// the conflict is checked again, is not blocked; status counts it all.
// Then strict blocks every edit while the conflict lasts, off never
// blocks, and a clean overlap is never blocked.
func TestWarnings(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.r.Write(h.a, file, calc(map[int]string{8: "func f08() int { return 800 } // A"}))
	h.r.Write(h.b, file, calc(map[int]string{8: "func f08() int { return -8 } // B"}))
	h.poll("conflict between A and B", time.Now(), func(st daemon.Status) bool { return len(st.Conflicts) == 1 })

	// B's session is its own listener; A's edits use the recorded session.
	const startSession = "be953a12-4366-45db-acea-2362bb83f49d" // in the SessionStart fixtures
	start := bytes.ReplaceAll(recorded(t, "session-start-startup.json", h.b), []byte(startSession), []byte("session-b"))
	read := inSession(recorded(t, "read-main-thread.json", h.b), "session-b")
	o, _ := h.runHook(h.b, start)
	if c := o.HookSpecificOutput; c.HookEventName != "SessionStart" ||
		!strings.Contains(c.AdditionalContext, "Enodia: feat/a (worktree ../agent-a) is working on calc.go (changed ") {
		t.Errorf("session start in B: %+v, want a roster naming A's calc.go", c)
	}
	o, _ = h.runHook(h.b, read)
	if c := o.HookSpecificOutput; c.HookEventName != "PreToolUse" || c.PermissionDecision != "" ||
		c.AdditionalContext != "Enodia: your changes to calc.go conflict with feat/a (content conflict, re-checked just now)." {
		t.Errorf("B's Read: %+v, want the conflict as context (A's change came with the roster)", c)
	}
	if o, _ = h.runHook(h.b, read); o != (hookOut{}) {
		t.Errorf("B reads again: %+v, want nothing", o)
	}
	editB := inSession(recordedEdit(t, h.b), "session-b")
	o, _ = h.runHook(h.b, editB)
	if c := o.HookSpecificOutput; c.PermissionDecision != "deny" || !strings.HasPrefix(c.PermissionDecisionReason,
		"Enodia blocked this edit once: your changes to calc.go conflict with feat/a (content conflict, re-checked just now).") {
		t.Errorf("B's first edit after the warning: %+v, want a block", c)
	}
	if o, _ = h.runHook(h.b, editB); o != (hookOut{}) {
		t.Errorf("B's retry: %+v, want nothing", o)
	}

	edit := recordedEdit(t, h.a)
	o, _ = h.runHook(h.a, edit)
	if c := o.HookSpecificOutput; c.PermissionDecision != "deny" || !strings.HasPrefix(c.PermissionDecisionReason,
		"Enodia blocked this edit once: your changes to calc.go conflict with feat/b (content conflict, re-checked just now).") ||
		!strings.HasSuffix(c.PermissionDecisionReason, "Retrying the edit will go through.") {
		t.Errorf("A's first edit: %+v, want a block", c)
	}
	if o, _ = h.runHook(h.a, edit); o != (hookOut{}) {
		t.Errorf("A's retry: %+v, want nothing", o)
	}

	// Stale: A changes the file again and edits at once, inside the
	// debounce: the stored conflict no longer matches what is on disk.
	h.r.Write(h.a, file, calc(map[int]string{8: "func f08() int { return 801 } // A again"}))
	o, _ = h.runHook(h.a, inSession(edit, "fresh-session"))
	if c := o.HookSpecificOutput; c.PermissionDecision != "" || strings.Contains(c.AdditionalContext, "conflict") {
		t.Errorf("edit right after a change: %+v, want no block and no conflict", c)
	}
	if !strings.Contains(h.log(), `conflict "feat/b" content "calc.go": feat/a's copy changed`) {
		t.Errorf("the daemon log has no stale re-check:\n%s", h.log())
	}

	st := h.status()
	if st.Daemon.Enforce != "once" || st.Daemon.Counters.Blocks != 2 || st.Daemon.Counters.Retries != 2 || st.Daemon.Counters.Warnings < 2 {
		t.Errorf("status: enforce %q, counters %+v", st.Daemon.Enforce, st.Daemon.Counters)
	}
	out, _, _ := h.enodia("status")
	if !strings.Contains(out, "Warnings (enodia.enforce=once): ") || !strings.Contains(out, "2 blocks, 2 retries") {
		t.Errorf("enodia status has no counters line:\n%s", out)
	}
	h.down()

	// strict: every edit of the file is blocked while the conflict lasts.
	h.r.Run(h.r.Dir, "config", "enodia.enforce", "strict")
	h.up()
	h.poll("the conflict again", time.Now(), func(st daemon.Status) bool { return len(st.Conflicts) == 1 })
	for i := range 3 {
		o, _ = h.runHook(h.a, edit)
		reason := o.HookSpecificOutput.PermissionDecisionReason
		if o.HookSpecificOutput.PermissionDecision != "deny" || !strings.HasPrefix(reason, "Enodia blocked this edit: ") ||
			!strings.HasSuffix(reason, "Edits to this file are blocked while the conflict lasts (enodia.enforce=strict).") {
			t.Errorf("strict, edit %d: %+v, want a block", i, o.HookSpecificOutput)
		}
	}
	h.down()

	// off: a warning, never a block.
	h.r.Run(h.r.Dir, "config", "enodia.enforce", "off")
	h.up()
	h.poll("the conflict again", time.Now(), func(st daemon.Status) bool { return len(st.Conflicts) == 1 })
	o, _ = h.runHook(h.a, edit)
	if c := o.HookSpecificOutput; c.PermissionDecision != "" || !strings.HasPrefix(c.AdditionalContext, "Enodia: your changes to calc.go conflict with feat/b") {
		t.Errorf("off, edit: %+v, want a warning", c)
	}
	h.down()

	// A clean overlap, in strict: a warning, never a block.
	h.r.Run(h.r.Dir, "config", "enodia.enforce", "strict")
	h.r.Write(h.b, file, calc(map[int]string{18: "func f18() int { return -18 } // B"}))
	h.up()
	h.poll("a clean overlap", time.Now(), func(st daemon.Status) bool {
		return len(st.Overlaps) == 1 && len(st.Conflicts) == 0 && st.Daemon.LastCheck != nil
	})
	o, _ = h.runHook(h.a, edit)
	if c := o.HookSpecificOutput; c.PermissionDecision != "" || !strings.Contains(c.AdditionalContext, "Enodia: feat/b (worktree ../agent-b) is also changing calc.go") {
		t.Errorf("clean overlap, strict: %+v, want a warning about B's change", c)
	}
	if o, _ = h.runHook(h.a, edit); o != (hookOut{}) {
		t.Errorf("clean overlap, second edit: %+v, want nothing", o)
	}
}

// TestInstall: `enodia install claude-code`, run in a linked worktree,
// merges the hooks into the main checkout's settings.local.json next to
// the user's own. Each hook, run exactly as the file says (command, args,
// in another worktree, with no git on PATH), reaches the daemon: a Read
// there is warned about the conflict, and a session starting there gets a
// roster. doctor reports everything working; uninstall gives back the
// user's file byte for byte, and doctor then says the hooks are gone.
func TestInstall(t *testing.T) {
	h := newHarness(t)
	const own = "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(make test:*)\"\n    ]\n  },\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\n        \"matcher\": \"Bash\",\n        \"hooks\": [\n          {\n            \"type\": \"command\",\n            \"command\": \"/home/user/bin/audit-bash\"\n          }\n        ]\n      }\n    ]\n  }\n}\n"
	settings := filepath.Join(h.r.Dir, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	// doctor reads Claude Code's version; no test runs Claude Code itself.
	fake := t.TempDir()
	os.WriteFile(filepath.Join(fake, "claude"), []byte("#!/bin/sh\necho '2.1.353 (Claude Code)'\n"), 0o755)
	for i, kv := range h.env {
		if strings.HasPrefix(kv, "PATH=") {
			h.env[i] = "PATH=" + fake + string(os.PathListSeparator) + strings.TrimPrefix(kv, "PATH=")
		}
	}

	out, errOut, code := h.enodiaIn(h.b, "install", "claude-code")
	if code != 0 || !strings.Contains(out, "installed Claude Code hooks in "+settings) {
		t.Fatalf("install in a worktree: exit %d\n%s%s", code, out, errOut)
	}
	t.Logf("enodia install claude-code:\n%s", out)
	if _, err := os.Stat(filepath.Join(h.b, ".claude")); !os.IsNotExist(err) {
		t.Errorf("install wrote into the linked worktree: %v", err)
	}

	h.up()
	h.r.Write(h.a, file, calc(map[int]string{8: "func f08() int { return 800 } // A"}))
	h.r.Write(h.b, file, calc(map[int]string{8: "func f08() int { return -8 } // B"}))
	h.poll("conflict between A and B", time.Now(), func(st daemon.Status) bool { return len(st.Conflicts) == 1 })

	var s struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type      string   `json:"type"`
				Command   string   `json:"command"`
				Args      []string `json:"args"`
				Timeout   float64  `json:"timeout"`
				OnFailure string   `json:"onFailure"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	data, _ := os.ReadFile(settings)
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("settings: %v\n%s", err, data)
	}
	if len(s.Hooks["PreToolUse"]) != 3 || s.Hooks["PreToolUse"][0].Matcher != "Bash" {
		t.Errorf("the user's PreToolUse hook is not first and kept:\n%s", data)
	}
	run := func(event, dir string, payload []byte) hookOut {
		t.Helper()
		for _, g := range s.Hooks[event] {
			for _, hk := range g.Hooks {
				if hk.Command != bin && !strings.HasSuffix(hk.Command, "/bin/enodia") {
					continue
				}
				if hk.Type != "command" || hk.Timeout != 1 || hk.OnFailure != "continue" {
					t.Errorf("%s hook: %+v", event, hk)
				}
				cmd := exec.Command(hk.Command, hk.Args...)
				cmd.Dir, cmd.Stdin = dir, bytes.NewReader(payload)
				for _, kv := range h.env {
					if !strings.HasPrefix(kv, "PATH=") {
						cmd.Env = append(cmd.Env, kv)
					}
				}
				cmd.Env = append(cmd.Env, "PATH="+t.TempDir()) // no git
				res, err := cmd.Output()
				if err != nil {
					t.Fatalf("%s hook: %v", event, err)
				}
				var o hookOut
				if len(res) > 0 {
					if err := json.Unmarshal(res, &o); err != nil {
						t.Fatalf("%s hook printed %q", event, res)
					}
				}
				return o
			}
		}
		t.Fatalf("no Enodia %s hook in:\n%s", event, data)
		return hookOut{}
	}
	o := run("PreToolUse", h.b, inSession(recorded(t, "read-main-thread.json", h.b), "in-worktree-b"))
	if c := o.HookSpecificOutput.AdditionalContext; !strings.HasPrefix(c, "Enodia: your changes to calc.go conflict with feat/a") {
		t.Errorf("Read in worktree B through the installed hook: %+v", o.HookSpecificOutput)
	}
	start := bytes.ReplaceAll(recorded(t, "session-start-startup.json", h.a), []byte("be953a12-4366-45db-acea-2362bb83f49d"), []byte("in-worktree-a"))
	if c := run("SessionStart", h.a, start).HookSpecificOutput.AdditionalContext; !strings.Contains(c, "Enodia: feat/b (worktree ../agent-b) is working on calc.go") {
		t.Errorf("session start in worktree A through the installed hook: %q", c)
	}

	out, errOut, code = h.enodiaIn(h.a, "doctor")
	if code != 0 || !strings.Contains(out, "✓ the installed hook reaches the daemon from every worktree (3)") || strings.Contains(out, "✗") {
		t.Errorf("doctor: exit %d\n%s%s", code, out, errOut)
	}
	t.Logf("enodia doctor:\n%s", out)

	out, errOut, code = h.enodiaIn(h.a, "uninstall", "claude-code")
	if code != 0 {
		t.Fatalf("uninstall: exit %d\n%s%s", code, out, errOut)
	}
	if got, _ := os.ReadFile(settings); string(got) != own {
		t.Errorf("uninstall did not give back the user's file:\n%s", got)
	}
	out, _, code = h.enodiaIn(h.a, "doctor")
	if code != 1 || !strings.Contains(out, "✗ Claude Code hooks are not installed in "+settings) {
		t.Errorf("doctor after uninstall: exit %d\n%s", code, out)
	}
}

// TestSubagents replays, through the real binary, a recorded session
// whose two subagents worked in one folder: each is its own agent in
// status; the second, reading the file the first changed and creating a
// file of its own, is told of the first's work; no hook answer is a
// block; SubagentStop keeps the first's changes and SessionEnd clears
// the session.
func TestSubagents(t *testing.T) {
	h := newHarness(t)
	h.up()
	dir := h.a // the shared folder
	h.poll("ready", time.Now(), func(st daemon.Status) bool { return st.Ready })
	quiet := func(fixture string) {
		t.Helper()
		if o, _ := h.runHook(dir, recorded(t, fixture, dir)); o != (hookOut{}) {
			t.Errorf("%s: printed %+v, want nothing", fixture, o)
		}
	}
	quiet("subagent-start-shared-1.json")
	quiet("subagent-start-shared-2.json")
	quiet("write-shared-subagent-1.json")
	h.r.Write(dir, "src/button.js", "export const Button = 1;\n")
	quiet("post-write-shared-subagent-1.json")
	quiet("edit-shared-subagent-1.json")
	h.r.Write(dir, "notes.txt", "one\ntwo-A\n")
	quiet("post-edit-shared-subagent-1.json")

	const first = `subagent "general-purpose #74a6" of this session in this folder`
	o, _ := h.runHook(dir, recorded(t, "read-shared-subagent-2.json", dir))
	if c := o.HookSpecificOutput; c.PermissionDecision != "" ||
		!strings.HasPrefix(c.AdditionalContext, "Enodia: "+first+" is also changing notes.txt; last change ") {
		t.Errorf("the second reads notes.txt: %+v, want a notice naming the first", c)
	}
	o, _ = h.runHook(dir, recorded(t, "write-shared-subagent-2.json", dir))
	if c := o.HookSpecificOutput; c.PermissionDecision != "" ||
		!strings.HasPrefix(c.AdditionalContext, "Enodia: "+first+" created src/button.js; last change ") {
		t.Errorf("the second creates card.js: %+v, want the first's new file", c)
	}
	h.r.Write(dir, "src/card.js", "export const Card = 1;\n")
	quiet("post-write-shared-subagent-2.json")
	quiet("post-agent-shared-1.json")
	quiet("subagent-stop-shared-1.json")

	st, _, _ := h.poll("both subagents", time.Now(), func(st daemon.Status) bool {
		n := 0
		for _, a := range st.Agents {
			if a.Session != "" {
				n++
			}
		}
		return n == 2
	})
	rows := map[string]daemon.AgentStatus{}
	for _, a := range st.Agents {
		rows[a.Name] = a
	}
	a1, a2 := rows["general-purpose #74a6"], rows["general-purpose #b938"]
	if len(a1.Changes) != 2 || a1.Changes[0].Path != "notes.txt" || a1.Changes[1] != (daemon.FileChange{Kind: "A", Path: "src/button.js"}) ||
		!a1.Stopped || a1.Description != "Create button.js and edit notes" || a1.Folder != realDir(t, dir) {
		t.Errorf("first subagent: %+v", a1)
	}
	if len(a2.Changes) != 1 || a2.Changes[0] != (daemon.FileChange{Kind: "A", Path: "src/card.js"}) || a2.Stopped || a2.Counters.Warnings != 2 {
		t.Errorf("second subagent: %+v", a2)
	}
	if out, _, _ := h.enodia("status"); !strings.Contains(out, "general-purpose #74a6") || !strings.Contains(out, "session f1b52393, stopped") ||
		!strings.Contains(out, `works in ../agent-a: "Create button.js and edit notes"`) {
		t.Errorf("status text:\n%s", out)
	}

	quiet("session-end.json")
	h.poll("the session gone", time.Now(), func(st daemon.Status) bool {
		for _, a := range st.Agents {
			if a.Session != "" {
				return false
			}
		}
		return true
	})
}

func realDir(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// mcpSession is `enodia mcp` run as Claude Code runs it, from .mcp.json.
type mcpSession struct {
	t   *testing.T
	in  io.WriteCloser
	out *json.Decoder
	id  int
}

func (m *mcpSession) request(method string, params any) json.RawMessage {
	m.t.Helper()
	m.id++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.id, "method": method, "params": params})
	if _, err := m.in.Write(append(data, '\n')); err != nil {
		m.t.Fatal(err)
	}
	var a struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := m.out.Decode(&a); err != nil || a.ID != m.id || a.Error != nil {
		m.t.Fatalf("%s: %+v, %v", method, a, err)
	}
	return a.Result
}

// call runs a tool with a tool use ID; it returns the text the model
// reads, and whether it is an error.
func (m *mcpSession) call(name string, args any, toolUseID string) (string, bool) {
	m.t.Helper()
	var r struct {
		Content []struct{ Text string } `json:"content"`
		IsError bool                    `json:"isError"`
	}
	json.Unmarshal(m.request("tools/call", map[string]any{"name": name, "arguments": args,
		"_meta": map[string]any{"claudecode/toolUseId": toolUseID, "progressToken": 1}}), &r)
	if len(r.Content) != 1 {
		m.t.Fatalf("%s: content %+v", name, r.Content)
	}
	return r.Content[0].Text, r.IsError
}

// TestMCP: install registers `enodia mcp` in every worktree's .mcp.json;
// the server, run from the main checkout as Claude Code runs it, does
// the handshake and lists its four tools. Calls whose PreToolUse went
// through the installed hook are the subagents': one claims a file in
// worktree A, another (in B) asks who owns it and who its peers are, the
// first reports done. With the daemon stopped, a tool fails at once.
func TestMCP(t *testing.T) {
	h := newHarness(t)
	h.up()
	out, errOut, code := h.enodia("install", "claude-code")
	if code != 0 || !strings.Contains(out, "in .mcp.json of 3 worktrees") {
		t.Fatalf("install: exit %d\n%s%s", code, out, errOut)
	}
	var reg struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	for _, dir := range []string{h.r.Dir, h.a, h.b} {
		data, _ := os.ReadFile(filepath.Join(dir, ".mcp.json"))
		if err := json.Unmarshal(data, &reg); err != nil || reg.MCPServers["enodia"].Command != bin {
			t.Fatalf("%s/.mcp.json: %s, %v", dir, data, err)
		}
	}
	srv := reg.MCPServers["enodia"]
	cmd := exec.Command(srv.Command, srv.Args...)
	cmd.Dir, cmd.Env = h.r.Dir, h.env // Claude Code starts it in the session's project folder
	in, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	always(t, func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	m := &mcpSession{t: t, in: in, out: json.NewDecoder(stdout)}
	m.request("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "e2e", "version": "0"}})
	in.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"))
	var tl struct{ Tools []struct{ Name string } }
	json.Unmarshal(m.request("tools/list", nil), &tl)
	if len(tl.Tools) != 4 {
		t.Fatalf("tools: %+v", tl.Tools)
	}

	// The PreToolUse Claude Code sends for an MCP tool in a subagent
	// (spike, run D), through the real hook.
	pre := func(dir, agent, tool, toolUse string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"session_id": "mcp-session", "agent_id": agent, "agent_type": "general-purpose",
			"cwd": dir, "hook_event_name": "PreToolUse", "tool_name": "mcp__enodia__" + tool, "tool_use_id": toolUse,
			"tool_input": map[string]any{}, "mcp_server": map[string]any{"name": "enodia", "source": "project"}})
		if o, _ := h.runHook(dir, payload); o != (hookOut{}) {
			t.Errorf("PreToolUse %s printed %+v", tool, o)
		}
	}
	const subA, subB = "a00000000000c0de", "a00000000000beef"
	pre(h.a, subA, "claim", "toolu_e2e_1")
	text, isErr := m.call("claim", map[string]any{"paths": []string{file}}, "toolu_e2e_1")
	t.Logf("claim: %s", text)
	var cl daemon.Claim
	json.Unmarshal([]byte(text), &cl)
	if isErr || cl.Agent.Name != "feat/a" || cl.By == nil || cl.By.Name != "general-purpose #c0de" || cl.Results[0].Result != daemon.ClaimClaimed {
		t.Fatalf("claim from A's subagent: %s", text)
	}
	pre(h.b, subB, "who_owns", "toolu_e2e_2")
	text, _ = m.call("who_owns", map[string]any{"path": file}, "toolu_e2e_2")
	t.Logf("who_owns: %s", text)
	var wo daemon.WhoOwns
	json.Unmarshal([]byte(text), &wo)
	if wo.Caller == nil || wo.Caller.Name != "general-purpose #beef" || wo.Claim == nil || wo.Claim.Agent.Name != "feat/a" ||
		wo.ClaimedBy == nil || wo.ClaimedBy.Name != "general-purpose #c0de" {
		t.Errorf("who_owns from B's subagent: %s", text)
	}
	pre(h.b, subB, "peers", "toolu_e2e_3")
	text, _ = m.call("peers", map[string]any{}, "toolu_e2e_3")
	t.Logf("peers: %s", text)
	if !strings.Contains(text, `"name":"feat/a"`) || !strings.Contains(text, `"claims":["calc.go"]`) || strings.Contains(text, "description") {
		t.Errorf("peers from B's subagent: %s", text)
	}
	pre(h.a, subA, "report_done", "toolu_e2e_4")
	text, _ = m.call("report_done", map[string]any{}, "toolu_e2e_4")
	t.Logf("report_done: %s", text)
	if !strings.Contains(text, `"released":["calc.go"]`) || !strings.Contains(text, `"name":"general-purpose #c0de"`) {
		t.Errorf("report_done from A's subagent: %s", text)
	}
	if st, _, _ := h.enodia("status"); !strings.Contains(st, "general-purpose #c0de reported done at") || !strings.Contains(st, "Claims: none") {
		t.Errorf("status after report_done:\n%s", st)
	}

	h.down()
	start := time.Now()
	text, isErr = m.call("peers", map[string]any{}, "toolu_e2e_5")
	if took := time.Since(start); !isErr || took > 500*time.Millisecond || !strings.Contains(text, "daemon is not running") {
		t.Errorf("peers with the daemon stopped: %q (error %v) in %s", text, isErr, took)
	}
}

// TestUnreadWrite replays, through the real binary and with the default
// enodia.enforce (once), the recorded shared-folder session with one
// change: the second subagent's Write goes to the file the first created,
// which it never read. The hook denies it once, naming the first and
// saying to read the file; the retry goes through, and status counts the
// block and the retry.
func TestUnreadWrite(t *testing.T) {
	h := newHarness(t)
	h.up()
	dir := h.a
	h.poll("ready", time.Now(), func(st daemon.Status) bool { return st.Ready })
	run := func(payload []byte) hookOut {
		t.Helper()
		o, _ := h.runHook(dir, payload)
		return o
	}
	run(recorded(t, "subagent-start-shared-1.json", dir))
	run(recorded(t, "subagent-start-shared-2.json", dir))
	run(recorded(t, "write-shared-subagent-1.json", dir))
	h.r.Write(dir, "src/button.js", "export const Button = 1;\n")
	run(recorded(t, "post-write-shared-subagent-1.json", dir))

	// The second subagent writes button.js, not card.js.
	write := bytes.ReplaceAll(recorded(t, "write-shared-subagent-2.json", dir), []byte("src/card.js"), []byte("src/button.js"))
	o := run(write)
	const want = `Enodia blocked this write once: subagent "general-purpose #74a6" of this session in this folder created src/button.js, which you have not read; last change `
	if c := o.HookSpecificOutput; c.PermissionDecision != "deny" || !strings.HasPrefix(c.PermissionDecisionReason, want) ||
		!strings.HasSuffix(c.PermissionDecisionReason, "Read the file first, then write it again; retrying the write will go through.") {
		t.Fatalf("the second writes the first's file unread: %+v", c)
	}
	retry := bytes.ReplaceAll(write, []byte("toolu_01VoxQbMtSsUyAhRQxKAogxu"), []byte("toolu_e2e_retry"))
	if o := run(retry); o.HookSpecificOutput.PermissionDecision != "" {
		t.Errorf("the retry: %+v, want it to go through", o.HookSpecificOutput)
	}
	st := h.status()
	if c := st.Daemon.Counters; c.Blocks != 1 || c.Retries != 1 {
		t.Errorf("counters %+v, want one block and its retry", c)
	}
	if log := h.log(); !strings.Contains(log, `PreToolUse Write "src/button.js": unread "general-purpose #74a6" A "src/button.js": current`) ||
		!strings.Contains(log, "-> block (enforce once)") {
		t.Errorf("the daemon log has no block line:\n%s", h.log())
	}
}

// TestBashRead replays, through the real binary, the recorded Bash calls
// in a folder where a subagent created notes.txt: cat notes.txt is warned
// about like a Read, naming the subagent, and counts as reading the file;
// cd src && head ... | grep reads src/a.js, which nobody changed, so it
// gets nothing. Neither is ever denied.
func TestBashRead(t *testing.T) {
	h := newHarness(t)
	h.up()
	dir := h.a
	h.poll("ready", time.Now(), func(st daemon.Status) bool { return st.Ready })
	run := func(payload []byte) hookOut {
		t.Helper()
		o, _ := h.runHook(dir, payload)
		return o
	}
	// The recorded shared-folder subagent creates notes.txt.
	run(recorded(t, "subagent-start-shared-1.json", dir))
	write := bytes.ReplaceAll(recorded(t, "write-shared-subagent-1.json", dir), []byte("src/button.js"), []byte("notes.txt"))
	run(write)
	h.r.Write(dir, "notes.txt", "alpha\n")
	run(bytes.ReplaceAll(recorded(t, "post-write-shared-subagent-1.json", dir), []byte("src/button.js"), []byte("notes.txt")))
	h.r.Write(dir, "src/a.js", "export const A = 1;\n")

	o := run(recorded(t, "bash-cat.json", dir))
	if c := o.HookSpecificOutput; c.PermissionDecision != "" ||
		!strings.HasPrefix(c.AdditionalContext, `Enodia: subagent "general-purpose #74a6" of session f1b52393 in this folder created notes.txt; last change `) {
		t.Errorf("cat notes.txt: %+v, want a notice naming the subagent", c)
	}
	if o := run(recorded(t, "bash-cd-head-grep.json", dir)); o != (hookOut{}) {
		t.Errorf("cd src && head -n 1 a.js | grep export: %+v, want nothing", o.HookSpecificOutput)
	}
	if log := h.log(); !strings.Contains(log, `PreToolUse Bash read "notes.txt": created "general-purpose #74a6" A "notes.txt": current -> warn`) {
		t.Errorf("the daemon log has no Bash read line:\n%s", log)
	}
}

// TestAddAddWrite replays, through the real binary and with the default
// enodia.enforce (once), a recorded subagent Write, moved into worktree
// agent-b and aimed at a new file that worktree agent-a has already
// created. Merging both would be an add/add conflict, which the merge
// check can only confirm after the Write, so the hook denies the Write
// once before it runs, naming agent-a and its worktree; the retry goes
// through, and status counts the block and the retry.
func TestAddAddWrite(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.poll("ready", time.Now(), func(st daemon.Status) bool { return st.Ready })
	h.r.Write(h.a, "src/button.js", "export const Button = 1;\n")
	h.poll("agent-a's new file", time.Now(), func(st daemon.Status) bool {
		for _, a := range st.Agents {
			for _, c := range a.Changes {
				if a.Branch == "feat/a" && c.Kind == "A" && c.Path == "src/button.js" {
					return true
				}
			}
		}
		return false
	})

	write := bytes.ReplaceAll(recorded(t, "write-shared-subagent-2.json", h.b), []byte("src/card.js"), []byte("src/button.js"))
	o, _ := h.runHook(h.b, write)
	const want = `Enodia blocked this write once: feat/a (worktree `
	if c := o.HookSpecificOutput; c.PermissionDecision != "deny" || !strings.HasPrefix(c.PermissionDecisionReason, want) ||
		!strings.Contains(c.PermissionDecisionReason, ") has already created src/button.js, which you have not read; last change ") ||
		!strings.Contains(c.PermissionDecisionReason, "Creating it here too makes an add/add conflict when the worktrees merge.") ||
		!strings.HasSuffix(c.PermissionDecisionReason, "Read its copy first and build on it, or write a different path; retrying the write will go through.") {
		t.Fatalf("agent-b's subagent creates agent-a's new file: %+v", c)
	}
	retry := bytes.ReplaceAll(write, []byte("toolu_01VoxQbMtSsUyAhRQxKAogxu"), []byte("toolu_e2e_retry"))
	if o, _ := h.runHook(h.b, retry); o.HookSpecificOutput.PermissionDecision != "" {
		t.Errorf("the retry: %+v, want it to go through", o.HookSpecificOutput)
	}
	st := h.status()
	if c := st.Daemon.Counters; c.Blocks != 1 || c.Retries != 1 {
		t.Errorf("counters %+v, want one block and its retry", c)
	}
	if log := h.log(); !strings.Contains(log, `PreToolUse Write "src/button.js": add_add "feat/a" A "src/button.js": current`) ||
		!strings.Contains(log, "-> block (enforce once)") {
		t.Errorf("the daemon log has no add_add block line:\n%s", h.log())
	}
}

// The merge driver end to end: installed by the real binary, run by a plain
// `git merge`, reported by the daemon, and gone again after uninstall.
func TestMergeDriver(t *testing.T) {
	h := newHarness(t)
	for dir, line := range map[string]string{h.a: "// a\n", h.b: "// b\n"} {
		h.r.Write(dir, file, calc(nil)+line)
	}
	out, errOut, code := h.enodia("install", "merge-driver")
	if code != 0 {
		t.Fatalf("install merge-driver: exit %d\n%s%s", code, out, errOut)
	}
	h.up()
	st, _, _ := h.poll("the additive conflict", time.Now(), func(st daemon.Status) bool { return len(st.Conflicts) == 1 })
	if got := st.Conflicts[0].Type; got != "additive" {
		t.Errorf("conflict type %q, want additive", got)
	}
	h.down()

	h.r.Commit(h.a, "a")
	h.r.Commit(h.b, "b")
	h.r.Run(h.r.Dir, "merge", "-q", "--no-edit", "feat/a")
	cmd := exec.Command("git", "-C", h.r.Dir, "merge", "--no-edit", "feat/b")
	cmd.Env = h.env
	merged, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(merged), "enodia: combined both sides' additions in "+file+" (1 hunk); review it") {
		t.Fatalf("git merge: %v\n%s", err, merged)
	}
	if data, err := os.ReadFile(filepath.Join(h.r.Dir, file)); err != nil || string(data) != calc(nil)+"// a\n// b\n" {
		t.Errorf("merged %s = %q, %v", file, data, err)
	}

	out, errOut, code = h.enodia("uninstall", "merge-driver")
	if code != 0 {
		t.Fatalf("uninstall merge-driver: exit %d\n%s%s", code, out, errOut)
	}
	if got := h.r.Run(h.r.Dir, "config", "--local", "--list"); strings.Contains(got, "merge.") {
		t.Errorf("left in the config:\n%s", got)
	}
}
