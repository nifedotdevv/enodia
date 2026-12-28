package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gittest"
)

// TestMain lets the end-to-end test run this test binary as enodia: `up`
// re-executes itself to start the background daemon.
func TestMain(m *testing.M) {
	if os.Getenv("ENODIA_TEST_MAIN") == "1" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// TestRunExitCodes covers usage errors, which return before any git runs.
func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		args []string
		want int
	}{
		{[]string{"version"}, 0},
		{[]string{"help"}, 0},
		{[]string{}, 2},
		{[]string{"bogus"}, 2},
		{[]string{"watch"}, 2},
		// Only usage errors for init, claim, install, uninstall and
		// doctor: run here, they would find this real repository (their
		// own tests use temp repos).
		{[]string{"init", "extra"}, 2},
		{[]string{"claim"}, 2},
		{[]string{"claim", "--release"}, 2},
		{[]string{"claim", "--bogus", "x.go"}, 2},
		{[]string{"install"}, 2},
		{[]string{"install", "codex"}, 2},
		{[]string{"install", "claude-code", "extra"}, 2},
		{[]string{"install", "--force"}, 2},
		{[]string{"uninstall"}, 2},
		{[]string{"uninstall", "cursor"}, 2},
		{[]string{"doctor", "extra"}, 2},
		{[]string{"doctor", "--bogus"}, 2},
		{[]string{"up", "--bogus"}, 2},
		{[]string{"up", "extra"}, 2},
		{[]string{"down", "extra"}, 2},
		{[]string{"status", "--bogus"}, 2},
		{[]string{"status", "extra"}, 2},
		{[]string{"merge-driver"}, 2},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var out, errOut bytes.Buffer
			if got := run(tt.args, &out, &errOut); got != tt.want {
				t.Errorf("run(%v) = %d, want %d; stderr: %s", tt.args, got, tt.want, errOut.String())
			}
		})
	}
}

func TestVersionOutput(t *testing.T) {
	var out, errOut bytes.Buffer
	run([]string{"version"}, &out, &errOut)
	if !strings.Contains(out.String(), "0.0.1-dev") {
		t.Errorf("version output = %q, want it to contain 0.0.1-dev", out.String())
	}
}

// isolate points the daemon's runtime and state folders at temp folders.
func isolate(t testing.TB) {
	t.Helper()
	dir, err := os.MkdirTemp("", "enodia-cli-") // short: the socket path has a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
}

func testCLI(r *gittest.Repo) (*cli, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return &cli{git: r.Git(), dir: r.Dir, stdout: &out, stderr: &errOut}, &out, &errOut
}

func TestNoDaemon(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)

	c, out, errOut := testCLI(r)
	if code := c.status(nil); code != exitNotRunning {
		t.Fatalf("status exit %d, want %d", code, exitNotRunning)
	}
	if got := errOut.String(); !strings.Contains(got, "not running for "+r.Dir) || !strings.Contains(got, "enodia up") {
		t.Errorf("status should say no daemon runs and suggest enodia up: %q", got)
	}
	if out.Len() != 0 {
		t.Errorf("nothing should go to stdout: %q", out)
	}

	c, out, _ = testCLI(r)
	if code := c.down(nil); code != 0 || !strings.Contains(out.String(), "not running") {
		t.Errorf("down with no daemon: exit %d, %q", code, out)
	}

	c, _, errOut = testCLI(r)
	c.dir = t.TempDir() // not a repository
	if code := c.status(nil); code != 1 || !strings.Contains(errOut.String(), "not inside a git repository") {
		t.Errorf("status outside a repository: exit %d, %q", code, errOut)
	}
}

func TestPrintStatus(t *testing.T) {
	now := time.Date(2026, 12, 13, 15, 10, 0, 0, time.Local)
	at := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	a := daemon.AgentRef{ID: "/w/pay", Name: "feat/payments"}
	b := daemon.AgentRef{ID: "/w/bill", Name: "feat/billing-ui"}
	st := daemon.Status{
		Repo: "/src/app", Base: "main", Ready: true,
		Agents: []daemon.AgentStatus{
			{ID: b.ID, Name: b.Name, Branch: "feat/billing-ui", ChangedFiles: 1, LastChange: at(2 * time.Minute),
				Counters: daemon.Counters{Warnings: 3, Blocks: 1, Retries: 1}},
			{ID: a.ID, Name: a.Name, Branch: "feat/payments", ChangedFiles: 3, LastChange: at(5 * time.Second),
				Counters: daemon.Counters{Warnings: 1, EditsAfterWarning: 1}},
			{ID: "/w/c", Name: "c", Detached: true, Error: "snapshot failed:\nfatal: bad"},
		},
		Overlaps: []daemon.OverlapStatus{{File: "shared.go", Agents: []daemon.AgentRef{b, a}}},
		Conflicts: []daemon.ConflictStatus{
			{Type: "content", File: "shared.go", A: b, B: a},
			{Type: "modify/delete", File: "old.go", A: a, B: daemon.AgentRef{ID: "base:main", Name: "main", Base: true}},
		},
		Claims: []daemon.ClaimStatus{
			{File: "api/routes.go", Agent: b, Kind: daemon.ClaimExplicit, Since: *at(20 * time.Minute)},
			{File: "shared.go", Agent: a, Kind: daemon.ClaimFirstChange, Since: *at(4 * time.Minute)},
		},
		Daemon: daemon.DaemonStatus{PID: 4242, UptimeSeconds: 312, LastCheck: at(12 * time.Second),
			Hooks:     &daemon.HookStats{Calls: 1204, P50Ms: 0.031, P99Ms: 0.142, MaxMs: 0.9},
			ClaimsLog: daemon.ClaimsLog{Ref: "refs/enodia/claims", Error: "moving refs/enodia/claims:\nfatal: x"},
			Enforce:   "once", Counters: daemon.Counters{Warnings: 4, Blocks: 1, Retries: 1, EditsAfterWarning: 1}},
	}
	var out bytes.Buffer
	printStatus(&out, st, now)
	want := `/src/app (base main)

AGENT            BRANCH           CHANGED  LAST CHANGE
feat/billing-ui  feat/billing-ui  1        15:08:00 (2m ago)
feat/payments    feat/payments    3        15:09:55 (5s ago)
c                (detached)       0        -
  ! c: snapshot failed:\nfatal: bad

Overlaps (1)
  shared.go  feat/billing-ui, feat/payments

Conflicts (2)
  content        shared.go  feat/billing-ui x feat/payments
  modify/delete  old.go     feat/payments vs main

Claims (2)
  api/routes.go  feat/billing-ui  explicit      14:50:00 (20m ago)
  shared.go      feat/payments    first change  15:06:00 (4m ago)
  ! claims log refs/enodia/claims: moving refs/enodia/claims:\nfatal: x

Warnings (enodia.enforce=once): 4 sent, 1 block, 1 retry, 1 edit after a warning
  feat/billing-ui  3 sent  1 block   1 retry    0 edits after a warning
  feat/payments    1 sent  0 blocks  0 retries  1 edit after a warning

Daemon: pid 4242, up 5m12s, last check 15:09:48 (12s ago)
Hooks: 1204 calls, answered in 0.03 ms (p50), 0.14 ms (p99)
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}

	// Agents share a file but no check has run: not "none".
	out.Reset()
	st.Conflicts, st.Daemon.LastCheck = nil, nil
	printStatus(&out, st, now)
	if !strings.Contains(out.String(), "\nConflicts: not checked yet\n") {
		t.Errorf("overlaps with no check yet should say not checked yet:\n%s", out.String())
	}
	out.Reset()
	st.Daemon.LastCheck = at(time.Second)
	printStatus(&out, st, now)
	if !strings.Contains(out.String(), "\nConflicts: none\n") {
		t.Errorf("overlaps checked clean should say none:\n%s", out.String())
	}

	out.Reset()
	printStatus(&out, daemon.Status{Repo: "/src/app", Base: "main", Daemon: daemon.DaemonStatus{PID: 1}}, now)
	for _, s := range []string{"still taking first snapshots and merge checks", "No agents", "git worktree add", "Overlaps: none", "Conflicts: none", "Claims: none", "Warnings: none yet", "no merge checks yet"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("empty status should contain %q:\n%s", s, out.String())
		}
	}
	if strings.Contains(out.String(), "Hooks:") {
		t.Errorf("no hook line before the first hook call:\n%s", out.String())
	}
}

// TestUpRefusesBadEnforce: any enodia.enforce but off, once or strict
// stops `enodia up` with an error naming the setting, before a daemon
// starts.
func TestUpRefusesBadEnforce(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)
	r.Run(r.Dir, "config", "enodia.enforce", "sometimes")
	for _, args := range [][]string{nil, {"--foreground"}} {
		c, out, errOut := testCLI(r)
		code := c.up(args)
		if code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), `git config enodia.enforce is "sometimes": use off, once or strict`) {
			t.Errorf("up %v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	repo, _ := daemon.FindRepo(t.Context(), r.Git(), r.Dir)
	paths, _ := daemon.DefaultPaths(repo)
	if _, ok := ping(paths); ok {
		t.Error("a daemon is running")
	}
}

// TestUpStatusDown runs the real flow: `up` starts a background daemon in
// a new session, status shows two agents' conflict, a second `up` says it
// is running, `down` stops it, and status then says nothing is running.
func TestUpStatusDown(t *testing.T) {
	gittest.Slow(t)
	isolate(t)
	r := gittest.NewRepo(t)
	for _, kv := range r.Vars() { // the daemon process inherits the isolated git config
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	t.Setenv("ENODIA_TEST_MAIN", "1")
	r.Write(r.Dir, "shared.go", "one\ntwo\nthree\n")
	r.Commit(r.Dir, "base")
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	r.Write(a, "shared.go", "one\nA\nthree\n")
	r.Write(b, "shared.go", "one\nB\nthree\n")

	c, out, errOut := testCLI(r)
	if code := c.up(nil); code != 0 {
		t.Fatalf("up: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if !strings.Contains(out.String(), "running for "+r.Dir) {
		t.Fatalf("up output: %q", out)
	}
	var pid int
	t.Cleanup(func() { // never leave a daemon behind, even if the test fails
		if pid > 0 && syscall.Kill(pid, 0) == nil {
			c, _, _ := testCLI(r)
			if c.down(nil) != 0 {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	repo, _ := daemon.FindRepo(t.Context(), r.Git(), r.Dir)
	paths, _ := daemon.DefaultPaths(repo)
	p, ok := ping(paths)
	if !ok {
		t.Fatal("no daemon answers after up")
	}
	pid = p.PID
	if pid == os.Getpid() {
		t.Fatal("the daemon runs in the test process, not in the background")
	}
	if !strings.Contains(out.String(), fmt.Sprintf("(pid %d)", pid)) {
		t.Errorf("up should report the daemon's pid %d: %q", pid, out)
	}
	if pgid, _ := syscall.Getpgid(pid); pgid != pid { // setsid makes it a session and group leader
		t.Errorf("daemon process group %d, want its own (%d): not detached", pgid, pid)
	}

	// Straight after up, with no waiting, status shows the conflict and
	// --check reports it.
	c, out, _ = testCLI(r)
	if code := c.status([]string{"--check"}); code != 1 {
		t.Fatalf("status --check straight after up: exit %d, want 1 (conflict):\n%s", code, out)
	}
	for _, s := range []string{"feat/a", "feat/b", "Overlaps (1)", "Conflicts (1)", "content  shared.go  feat/a x feat/b", "Daemon: pid"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("status should contain %q:\n%s", s, out)
		}
	}
	c, out, _ = testCLI(r)
	if code := c.status([]string{"--json"}); code != 0 {
		t.Fatalf("status --json: exit %d", code)
	}
	var st daemon.Status
	if err := json.Unmarshal(out.Bytes(), &st); err != nil || len(st.Conflicts) != 1 || st.Conflicts[0].Type != "content" || st.Daemon.PID != pid {
		t.Fatalf("status --json: %v\n%s", err, out)
	}

	c, out, _ = testCLI(r)
	if code := c.up(nil); code != 0 || !strings.Contains(out.String(), "already running") {
		t.Errorf("second up: exit %d, %q", code, out)
	}

	c, out, errOut = testCLI(r)
	if code := c.down(nil); code != 0 || !strings.Contains(out.String(), "stopped") {
		t.Fatalf("down: exit %d, %q %q", code, out, errOut)
	}
	// down returns once the socket and lock are gone; the process exits
	// just after. Here the test process is its parent, so reap it.
	exited := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var ws syscall.WaitStatus
		if wpid, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil); wpid == pid || err != nil {
			exited = true
			if wpid == pid && ws.ExitStatus() != 0 {
				t.Errorf("daemon exited with status %d", ws.ExitStatus())
			}
			break
		}
	}
	if !exited {
		t.Errorf("daemon pid %d still running after down", pid)
	}
	c, _, _ = testCLI(r)
	if code := c.status(nil); code != exitNotRunning {
		t.Errorf("status after down: exit %d, want %d", code, exitNotRunning)
	}

	log, err := os.ReadFile(paths.Log)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"enodia: watching " + r.Dir, "conflicts: feat/a x feat/b: shared.go (content)", "enodia: stopped"} {
		if !strings.Contains(string(log), s) {
			t.Errorf("log should contain %q:\n%s", s, log)
		}
	}
	if strings.Contains(string(log), "hooks will not find") {
		t.Errorf("the daemon says hooks will not find it:\n%s", log)
	}
	if strings.Contains(string(log), "DATA RACE") {
		t.Errorf("the daemon process reported a data race:\n%s", log)
	}
	if info, err := os.Stat(paths.Log); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("log mode: %v %v", info.Mode(), err)
	}
}

// TestPrintStatusSubagents: agents known from hooks show their session
// instead of a branch, where they work, and their launch description; a
// worktree that sessions work in counts the changes no hook saw made.
func TestPrintStatusSubagents(t *testing.T) {
	now := time.Date(2026, 12, 13, 15, 10, 0, 0, time.Local)
	at := now.Add(-time.Minute)
	st := daemon.Status{
		Repo: "/src/app", Base: "main", Ready: true,
		Agents: []daemon.AgentStatus{
			{ID: "/src/app", Name: "work", Branch: "work", ChangedFiles: 3, LastChange: &at,
				Sessions: []string{"c56bd543-eec5-4d50"}, Unattributed: 1},
			{ID: "session:c56bd543-eec5-4d50/a00f06ba2da9374a6", Name: "general-purpose #74a6", ChangedFiles: 2, LastChange: &at,
				Session: "c56bd543-eec5-4d50", Subagent: "a00f06ba2da9374a6", Type: "general-purpose",
				Description: "Create the button", Folder: "/src/app", Stopped: true, Done: &at},
		},
		Overlaps: []daemon.OverlapStatus{{File: "notes.txt", Agents: []daemon.AgentRef{
			{ID: "session:c56bd543-eec5-4d50/a00f06ba2da9374a6", Name: "general-purpose #74a6"},
			{ID: "session:c56bd543-eec5-4d50/af9cd429d4e31b938", Name: "general-purpose #b938"}}}},
		Daemon: daemon.DaemonStatus{PID: 1},
	}
	var out bytes.Buffer
	printStatus(&out, st, now)
	for _, want := range []string{
		"general-purpose #74a6  session c56bd543, stopped  2        15:09:00 (1m ago)\n",
		`  - general-purpose #74a6 works in the main checkout: "Create the button"` + "\n",
		"  - work: 1 changed file no hook saw made (Bash, or by hand), in the folder of session c56bd543\n",
		"  notes.txt  general-purpose #74a6, general-purpose #b938\n",
		"\nConflicts: none\n", // one folder: nothing to merge, so nothing waits on a check
		"  - general-purpose #74a6 reported done at 15:09:00 (1m ago)\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status lacks %q:\n%s", want, out.String())
		}
	}
}
