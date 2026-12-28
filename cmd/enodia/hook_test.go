package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/hooks"
)

// failOpenBound is how long a failing hook may take in these tests: its
// 200 ms deadline plus room for a busy test machine to wake it.
const failOpenBound = hooks.Deadline + 60*time.Millisecond

// loadBudget replaces the hook's deadline where a test checks what the hook
// sends or prints, not how fast, so a loaded machine cannot fail it. It also
// bounds the 16 MiB cases, whose time is mostly the machine's.
const loadBudget = 10 * time.Second

// hookResult is one in-process run of `enodia hook`.
type hookResult struct {
	code           int
	stdout, stderr string
	took           time.Duration
}

func runHook(t testing.TB, args []string, stdin io.Reader) hookResult {
	t.Helper()
	return runHookWithin(t, hooks.Deadline, args, stdin)
}

// runHookWithin runs the hook with budget to finish in instead of
// hooks.Deadline: the hook counts its deadline from the start it is given.
func runHookWithin(t testing.TB, budget time.Duration, args []string, stdin io.Reader) hookResult {
	t.Helper()
	var out, errOut bytes.Buffer
	start := time.Now()
	code := hook(args, stdin, &out, &errOut, start.Add(budget-hooks.Deadline))
	return hookResult{code: code, stdout: out.String(), stderr: errOut.String(), took: time.Since(start)}
}

// payload is a recorded Claude Code payload with the spike's repository
// replaced by repo and, if given, its cwd replaced by cwd.
func payload(t testing.TB, fixture, repo, cwd string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "hooks", "testdata", "claude-code", fixture))
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("/home/user/enodia-spike/repo"), []byte(filepath.ToSlash(repo)))
	if cwd != "" {
		var p map[string]any
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		p["cwd"] = cwd
		if data, err = json.Marshal(p); err != nil {
			t.Fatal(err)
		}
	}
	return data
}

// fakeRepo makes a folder git would take for a repository (a .git folder
// with a HEAD), without running git, and returns it and the socket path
// its hooks look for.
func fakeRepo(t *testing.T) (dir, socket string) {
	t.Helper()
	isolate(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo, err := daemon.FindRepoNoGit(dir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := daemon.DefaultPaths(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.EnsurePrivateDir(paths.RuntimeDir); err != nil {
		t.Fatal(err)
	}
	return dir, paths.Socket
}

// fakeDaemon listens on socket and answers each request line with
// answer(line); an empty answer means never answer.
func fakeDaemon(t *testing.T, socket string, answer func(string) string) {
	t.Helper()
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
			go func() {
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if a := answer(line); a != "" {
						conn.Write([]byte(a + "\n"))
					}
				}
			}()
		}
	}()
}

// TestHookFailsOpen: whatever goes wrong, `enodia hook claude-code`
// prints nothing and exits 0 within 200 ms.
func TestHookFailsOpen(t *testing.T) {
	dir, socket := fakeRepo(t)
	edit := payload(t, "edit-main-thread.json", dir, "")
	bigWrite := func(size int) []byte { // a Write payload of exactly size bytes
		head := `{"session_id":"s","cwd":"` + dir + `","hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":"` + dir + `/big.txt","content":"`
		tail := `"},"tool_use_id":"t"}`
		return []byte(head + strings.Repeat("x", size-len(head)-len(tail)) + tail)
	}

	cases := []struct {
		name  string
		slow  bool // waits for the deadline
		big   bool // 16 MiB of stdin: bounded by loadBudget
		stdin func() io.Reader
		fake  func(string) string // nil: no daemon
	}{
		{name: "no daemon", stdin: func() io.Reader { return bytes.NewReader(edit) }},
		{name: "empty input", stdin: func() io.Reader { return strings.NewReader("") }},
		{name: "malformed input", stdin: func() io.Reader { return strings.NewReader(`{"cwd": 5, "tool_input": [`) }},
		{name: "not a repository", stdin: func() io.Reader {
			return bytes.NewReader(payload(t, "edit-main-thread.json", t.TempDir(), ""))
		}},
		{name: "16 MiB Write, no daemon", big: true, stdin: func() io.Reader { return bytes.NewReader(bigWrite(hooks.MaxPayload)) }},
		{name: "over 16 MiB", big: true, stdin: func() io.Reader { return bytes.NewReader(bigWrite(hooks.MaxPayload + 1)) }},
		{name: "daemon without check_edit", stdin: func() io.Reader { return bytes.NewReader(edit) },
			fake: func(string) string {
				return `{"v":1,"id":"1","type":"check_edit","ok":false,"error":{"code":"unknown_type","message":"unknown request type \"check_edit\""}}`
			}},
		{name: "unexpected answer", stdin: func() io.Reader { return bytes.NewReader(edit) },
			fake: func(string) string { return `{"v":1,"id":"1","type":"check_edit","ok":true}` }},
		{name: "garbage answer", stdin: func() io.Reader { return bytes.NewReader(edit) },
			fake: func(string) string { return `<html>` }},
		{name: "daemon never answers", slow: true, stdin: func() io.Reader { return bytes.NewReader(edit) },
			fake: func(string) string { return "" }},
		{name: "stdin never closes", slow: true, stdin: func() io.Reader {
			r, w := io.Pipe()
			t.Cleanup(func() { w.Close() })
			return r
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.slow {
				gittest.Slow(t)
			}
			if tc.fake != nil {
				fakeDaemon(t, socket, tc.fake)
			}
			res := runHook(t, []string{"claude-code"}, tc.stdin())
			t.Logf("took %s", res.took.Round(time.Millisecond))
			if res.code != 0 || res.stdout != "" || res.stderr != "" {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit 0 and no output", res.code, res.stdout, res.stderr)
			}
			bound := failOpenBound
			if tc.big {
				bound = loadBudget
			}
			if res.took > bound {
				t.Errorf("took %s, want at most %s", res.took, bound)
			}
			if tc.slow && res.took < hooks.Deadline {
				t.Errorf("returned after %s, before the deadline: the slow case was not slow", res.took)
			}
		})
	}
}

// TestHookUsage: a usage error is exit 1, never 2, which Claude Code would
// take as "block this tool call".
func TestHookUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"codex"}, {"claude-code", "extra"}} {
		res := runHook(t, args, strings.NewReader("{}"))
		if res.code != 1 || res.stdout != "" || !strings.Contains(res.stderr, "usage: enodia hook claude-code") {
			t.Errorf("hook %v: exit %d, stdout %q, stderr %q", args, res.code, res.stdout, res.stderr)
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"hook"}, &out, &errOut); code != 1 {
		t.Errorf("enodia hook: exit %d, want 1", code)
	}
}

// liveDaemon starts a real daemon for r in this process, with git found
// once by absolute path, so the test can then take git off PATH.
func liveDaemon(t testing.TB, r *gittest.Repo) {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	var logs bytes.Buffer
	go func() {
		done <- daemon.Run(ctx, daemon.Options{
			Dir: r.Dir, Git: &gitx.Git{Bin: gitBin, Env: r.Vars()}, Version: "test", Log: &syncWriter{w: &logs},
			Ready: func(daemon.Ping) { close(ready) },
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("daemon stopped: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("daemon not ready within 10s")
	}
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("daemon: %v", err)
		}
	})
}

func daemonStatus(t testing.TB, dir string) daemon.Status {
	t.Helper()
	repo, err := daemon.FindRepoNoGit(dir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := daemon.DefaultPaths(repo)
	if err != nil {
		t.Fatal(err)
	}
	c, err := daemon.Dial(paths.Socket, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	st, err := c.Status()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// TestHookAsksDaemon: with a real daemon and no git on PATH, each recorded
// payload reaches the daemon, and the daemon's answer names the right
// agent and file. Edits of files no other agent touches print nothing; the
// subagent starting gets a roster of the two agents changing shared.go.
// It checks what arrives, not how fast, so every call has loadBudget:
// TestHookFailsOpen checks the deadline and TestHookOwnTime the speed.
func TestHookAsksDaemon(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "shared.go", "one\ntwo\nthree\n")
	r.Commit(r.Dir, "base")
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	nested := filepath.Join(r.Dir, ".claude", "worktrees", "agent-a63d0f083f7c624f3")
	r.Run(r.Dir, "worktree", "add", "-q", "-b", "worktree-agent-a63d0f083f7c624f3", nested, "main")
	r.Write(a, "shared.go", "one\nA\nthree\n")
	r.Write(b, "shared.go", "one\nB\nthree\n")
	link := filepath.Join(filepath.Dir(r.Dir), "link-to-a")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	liveDaemon(t, r)
	deadline := time.Now().Add(10 * time.Second)
	for len(daemonStatus(t, r.Dir).Conflicts) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("no conflict within 10s")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Setenv("PATH", t.TempDir()) // an empty folder: no git for the hook

	cases := []struct {
		name      string
		stdin     []byte
		wantAgent string // "" for no agent
		wantFile  string
		wantOut   []string // what stdout holds; nothing if empty
	}{
		{"Edit in a worktree", payload(t, "edit-main-thread.json", a, ""), a, "notes/a.txt", nil},
		{"Write of a new file in a new folder", payload(t, "write-main-thread.json", a, ""), a, "notes/b.txt", nil},
		{"NotebookEdit", payload(t, "notebookedit-main-thread.json", a, ""), a, "notes/n.ipynb", nil},
		{"cwd and path through a symlink", payload(t, "edit-main-thread.json", link, ""), a, "notes/a.txt", nil},
		{"subagent in the shared main checkout", payload(t, "edit-shared-folder-subagent.json", r.Dir, ""),
			"session:c56bd543-eec5-4d50-afbf-32da5486b6a9/a3ae9d3148873591e", "shared/one.txt", nil}, // in no agent's worktree: the subagent itself
		{"worktree subagent nested in the checkout", payload(t, "edit-worktree-subagent.json", r.Dir, ""), nested, "shared.txt", nil},
		{"SubagentStart, no file", payload(t, "subagent-start.json", r.Dir, nested), nested, "", []string{
			`{"hookSpecificOutput":{"hookEventName":"SubagentStart","additionalContext":"Enodia: other agents are working in this repository.\n`,
			`Enodia: feat/a (worktree ../../../../agent-a) is working on shared.go (changed `,
			`Enodia: feat/b (worktree ../../../../agent-b) is working on shared.go (changed `}},
	}
	before := daemonStatus(t, r.Dir).Daemon.Hooks
	for i, tc := range cases {
		res := runHookWithin(t, loadBudget, []string{"claude-code"}, bytes.NewReader(tc.stdin))
		out := res.stdout != ""
		for _, want := range tc.wantOut {
			out = out && strings.Contains(res.stdout, want)
		}
		if res.code != 0 || out != (len(tc.wantOut) > 0) || res.stderr != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 0 and stdout with %q", tc.name, res.code, res.stdout, res.stderr, tc.wantOut)
		}
		st := daemonStatus(t, r.Dir)
		calls := int64(0)
		if st.Daemon.Hooks != nil {
			calls = st.Daemon.Hooks.Calls
		}
		if before != nil {
			calls -= before.Calls
		}
		if want := int64(2*i + 1); calls != want { // each case before this one also asked through hooks.Ask
			t.Errorf("%s: the daemon counted %d hook calls, want %d: the request never arrived", tc.name, calls, want)
		}

		// The same request through hooks.Ask shows what the daemon answered.
		req, err := hooks.ParseClaudeCode(tc.stdin)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), loadBudget)
		ans, err := hooks.Ask(ctx, req)
		cancel()
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		gotAgent := ""
		if ans.Agent != nil {
			gotAgent = ans.Agent.ID
		}
		if gotAgent != tc.wantAgent || ans.File != tc.wantFile {
			t.Errorf("%s: agent %q, file %q; want %q, %q", tc.name, gotAgent, ans.File, tc.wantAgent, tc.wantFile)
		}
	}

	// The conflicting file, from agent A's worktree through the symlink.
	ctx, cancel := context.WithTimeout(context.Background(), loadBudget)
	defer cancel()
	ans, err := hooks.Ask(ctx, daemon.CheckEditRequest{Harness: "claude-code", Tool: "Read", Cwd: link, Path: "shared.go"})
	if err != nil || ans.Agent == nil || ans.Agent.ID != a || ans.File != "shared.go" || len(ans.Changes) != 2 || len(ans.Conflicts) != 1 {
		t.Errorf("Read of shared.go, relative to a symlinked cwd: %+v, %v", ans, err)
	}

	// A 16 MiB Write is read whole and still reaches the daemon.
	big := bytes.Replace(payload(t, "write-main-thread.json", a, ""), []byte(`"bravo\n"`),
		[]byte(`"`+strings.Repeat("y", hooks.MaxPayload-1000)+`"`), 1)
	callsBefore := daemonStatus(t, r.Dir).Daemon.Hooks.Calls
	res := runHookWithin(t, loadBudget, []string{"claude-code"}, bytes.NewReader(big))
	reached := daemonStatus(t, r.Dir).Daemon.Hooks.Calls > callsBefore
	t.Logf("16 MiB Write (%d bytes): exit %d in %s, reached the daemon: %v", len(big), res.code, res.took.Round(time.Millisecond), reached)
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Errorf("16 MiB Write: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	if !reached {
		t.Errorf("16 MiB Write never reached the daemon")
	}
}

// timeHook runs the hook n times against a real daemon, with a recorded
// Edit payload, and returns its own times, sorted, and the daemon's stats.
// Process start is not included: Go cannot time it from inside, and
// Enodia cannot make it faster.
func timeHook(tb testing.TB, n int) ([]time.Duration, *daemon.HookStats) {
	isolate(tb)
	r := gittest.NewRepo(tb)
	a := r.AddWorktree("agent-a", "feat/a")
	r.Write(a, "notes/a.txt", "alpha\n")
	liveDaemon(tb, r)
	in := payload(tb, "edit-main-thread.json", a, "")
	if b, ok := tb.(*testing.B); ok {
		b.ResetTimer()
	}
	took := make([]time.Duration, n)
	for i := range took {
		res := runHook(tb, []string{"claude-code"}, bytes.NewReader(in))
		if res.code != 0 || res.stdout != "" {
			tb.Fatalf("call %d: exit %d, stdout %q", i, res.code, res.stdout)
		}
		took[i] = res.took
	}
	if b, ok := tb.(*testing.B); ok {
		b.StopTimer()
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	return took, daemonStatus(tb, a).Daemon.Hooks
}

func percentile(sorted []time.Duration, p int) time.Duration {
	return sorted[(len(sorted)*p+99)/100-1]
}

// TestHookOwnTime: the hook's own time, from its start to its exit, is
// under 10 ms at p99 over 1,000 calls against a real daemon (the plan's
// target since step 2.8; 5 ms was within reach of starting a process).
func TestHookOwnTime(t *testing.T) {
	const n = 1000
	took, h := timeHook(t, n)
	p50, p99, max := percentile(took, 50), percentile(took, 99), took[n-1]
	t.Logf("hook's own time over %d calls: p50 %s, p99 %s, max %s", n, p50.Round(time.Microsecond), p99.Round(time.Microsecond), max.Round(time.Microsecond))
	t.Logf("daemon's time per check_edit (status): p50 %.3f ms, p99 %.3f ms, max %.3f ms, %d calls", h.P50Ms, h.P99Ms, h.MaxMs, h.Calls)
	if h.Calls != n {
		t.Errorf("daemon counted %d calls, want %d", h.Calls, n)
	}
	if raceEnabled {
		t.Log("race detector on: timings are not checked")
		return
	}
	if p99 >= 10*time.Millisecond {
		t.Errorf("hook's own time p99 %s, want under 10 ms", p99)
	}
	if h.P99Ms >= 1 {
		t.Errorf("daemon's p99 %.3f ms, want under 1 ms", h.P99Ms)
	}
}

// BenchmarkHook reports the hook's own time per call and its p50 and p99:
//
//	go test -run '^$' -bench Hook ./cmd/enodia
func BenchmarkHook(b *testing.B) {
	took, h := timeHook(b, b.N)
	b.ReportMetric(float64(percentile(took, 50).Microseconds())/1000, "p50-ms")
	b.ReportMetric(float64(percentile(took, 99).Microseconds())/1000, "p99-ms")
	b.ReportMetric(h.P99Ms, "daemon-p99-ms")
}

// syncWriter is an io.Writer safe for the daemon's goroutines.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// TestHookRefusesSharedSocketFolder: a socket in a folder other users can
// write to may not be the daemon's, so the hook never talks to it.
func TestHookRefusesSharedSocketFolder(t *testing.T) {
	dir, socket := fakeRepo(t)
	if err := os.Chmod(filepath.Dir(socket), 0o777); err != nil {
		t.Fatal(err)
	}
	asked := make(chan string, 1)
	fakeDaemon(t, socket, func(line string) string {
		asked <- line
		return `{"v":1,"id":"1","type":"check_edit","ok":true,"check_edit":{"ready":true,"changes":[],"conflicts":[]}}`
	})
	res := runHook(t, []string{"claude-code"}, bytes.NewReader(payload(t, "edit-main-thread.json", dir, "")))
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 0 and no output", res.code, res.stdout, res.stderr)
	}
	select {
	case line := <-asked:
		t.Errorf("the hook sent %q to a socket in a folder open to other users", line)
	case <-time.After(50 * time.Millisecond):
	}
}
