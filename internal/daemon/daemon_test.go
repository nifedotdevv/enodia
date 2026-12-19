package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/merge"
	"github.com/nifedotdevv/enodia/internal/overlap"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

func TestMain(m *testing.M) {
	if os.Getenv("ENODIA_TEST_NICE") == "1" { // see TestLowerPriority
		if err := LowerPriority(); err != nil {
			fmt.Println("error:", err)
		}
		// Threads started after the change must inherit it. Each goroutine
		// holds its own thread until the count is done (a locked goroutine
		// that exits takes its thread with it).
		done, hold := make(chan bool), make(chan bool)
		for i := 0; i < 4; i++ {
			go func() { runtime.LockOSThread(); done <- true; <-hold }()
		}
		for i := 0; i < 4; i++ {
			<-done
		}
		printThreadNice()
		close(hold)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testPaths keeps a test's daemon files in its own temp folder.
func testPaths(t *testing.T) Paths {
	dir, err := os.MkdirTemp("", "ed-") // short: socket paths have a length limit, and test names are long
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	run := filepath.Join(dir, "run")
	return Paths{
		RuntimeDir: run,
		Socket:     filepath.Join(run, "d.sock"),
		Lock:       filepath.Join(run, "d.lock"),
		StateDir:   filepath.Join(dir, "state"),
		Log:        filepath.Join(dir, "state", "daemon.log"),
	}
}

type testDaemon struct {
	t      *testing.T
	paths  Paths
	cancel context.CancelFunc
	done   chan error
	logs   *syncBuffer
}

// startDaemon runs a daemon in this process and waits until it is ready.
func startDaemon(t *testing.T, r *gittest.Repo, paths Paths, mod func(*Options)) *testDaemon {
	t.Helper()
	d := &testDaemon{t: t, paths: paths, done: make(chan error, 1), logs: &syncBuffer{}}
	ready := make(chan struct{})
	opts := Options{Dir: r.Dir, Git: r.Git(), Paths: &paths, Version: "test", Log: d.logs,
		Ready: func(Ping) { close(ready) }}
	if mod != nil {
		mod(&opts)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() { d.done <- Run(ctx, opts) }()
	select {
	case <-ready:
	case err := <-d.done:
		t.Fatalf("daemon stopped before it was ready: %v\nlog:\n%s", err, d.logs)
	case <-time.After(10 * time.Second):
		t.Fatalf("daemon not ready within 10s\nlog:\n%s", d.logs)
	}
	t.Cleanup(func() {
		if err := d.stop(); err != nil {
			t.Errorf("daemon returned %v", err)
		}
	})
	return d
}

// stop cancels the daemon and waits for Run to return. Safe to repeat.
func (d *testDaemon) stop() error {
	d.cancel()
	select {
	case err := <-d.done:
		d.done <- err
		return err
	case <-time.After(10 * time.Second):
		d.t.Fatal("daemon did not stop within 10s")
		return nil
	}
}

func (d *testDaemon) client() *Client {
	d.t.Helper()
	c, err := Dial(d.paths.Socket, 2*time.Second)
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(func() { c.Close() })
	return c
}

// waitStatus asks for status until cond holds. Tests may poll; Enodia never does.
func (d *testDaemon) waitStatus(timeout time.Duration, what string, cond func(Status) bool) Status {
	d.t.Helper()
	c := d.client()
	deadline := time.Now().Add(timeout)
	for {
		st, err := c.Status()
		if err != nil {
			d.t.Fatal(err)
		}
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("status never showed %s within %s: %+v\nlog:\n%s", what, timeout, st, d.logs)
		}
		time.Sleep(50 * time.Millisecond)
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

func daemonRepo(t *testing.T) *gittest.Repo {
	t.Helper()
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "shared.go", lines12(nil))
	r.Commit(r.Dir, "base")
	return r
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestStatusOverSocket: two agents edit the same lines and a third
// deletes the file; status over the socket shows all three agents, the
// overlap and each typed conflict.
// TestStatusCompleteWhenReady proves a status asked the moment the daemon
// says it is ready (when `enodia up` returns) already has the conflicts
// that existed when it started.
func TestStatusCompleteWhenReady(t *testing.T) {
	r := daemonRepo(t)
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	d := startDaemon(t, r, testPaths(t), nil)

	st, err := d.client().Status()
	if err != nil {
		t.Fatal(err)
	}
	if !st.Ready || st.Daemon.LastCheck == nil || len(st.Conflicts) != 1 || st.Conflicts[0].File != "shared.go" {
		t.Errorf("status right after ready: ready %v, last check %v, conflicts %+v; want the conflict on shared.go",
			st.Ready, st.Daemon.LastCheck, st.Conflicts)
	}
}

func TestStatusOverSocket(t *testing.T) {
	gittest.Slow(t)
	r := daemonRepo(t)
	a, b, c := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b"), r.AddWorktree("agent-c", "feat/c")
	d := startDaemon(t, r, testPaths(t), nil)

	p, err := d.client().Ping()
	if err != nil || p.PID != os.Getpid() || p.Protocol != ProtocolVersion || p.Version != "test" || !p.Ready {
		t.Fatalf("ping = %+v, %v", p, err)
	}

	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	r.Write(c, "c.go", "package c\n")
	r.Remove(c, "shared.go")
	st := d.waitStatus(5*time.Second, "three conflicts and C's work", func(st Status) bool {
		return len(st.Conflicts) == 3 && len(st.Agents) == 3 && st.Agents[2].ChangedFiles == 2
	})

	if st.Repo != realPath(t, r.Dir) || st.Base != "main" || !st.Ready {
		t.Errorf("repo/base/ready = %q, %q, %v", st.Repo, st.Base, st.Ready)
	}
	var agents []string
	for _, ag := range st.Agents {
		agents = append(agents, fmt.Sprintf("%s|%s|%d", ag.Name, ag.Branch, ag.ChangedFiles))
		if ag.LastChange == nil || time.Since(*ag.LastChange) > time.Minute {
			t.Errorf("%s: last change = %v, want just now", ag.Name, ag.LastChange)
		}
	}
	if want := "feat/a|feat/a|1 feat/b|feat/b|1 feat/c|feat/c|2"; strings.Join(agents, " ") != want {
		t.Errorf("agents = %q, want %q", agents, want)
	}
	if got := fmt.Sprint(st.Agents[2].Changes); got != "[{A c.go } {D shared.go }]" {
		t.Errorf("C's changes = %s", got)
	}
	if len(st.Overlaps) != 1 || st.Overlaps[0].File != "shared.go" || len(st.Overlaps[0].Agents) != 3 {
		t.Errorf("overlaps = %+v, want shared.go by all three", st.Overlaps)
	}
	refA, refB, refC := AgentRef{ID: a, Name: "feat/a"}, AgentRef{ID: b, Name: "feat/b"}, AgentRef{ID: c, Name: "feat/c"}
	wantConflicts := []ConflictStatus{
		{Type: "content", File: "shared.go", A: refA, B: refB},
		{Type: "modify/delete", File: "shared.go", A: refA, B: refC},
		{Type: "modify/delete", File: "shared.go", A: refB, B: refC},
	}
	for i, want := range wantConflicts {
		if st.Conflicts[i] != want {
			t.Errorf("conflict %d = %+v, want %+v", i, st.Conflicts[i], want)
		}
	}
	if st.Daemon.PID != os.Getpid() || st.Daemon.LastCheck == nil || st.Daemon.Protocol != ProtocolVersion {
		t.Errorf("daemon = %+v", st.Daemon)
	}
}

// TestStatusHeadIsCurrent: status shows the commit each agent has checked
// out after a commit and after a merge, not the one it had when the
// daemon found it.
func TestStatusHeadIsCurrent(t *testing.T) {
	gittest.Slow(t)
	r := daemonRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	d := startDaemon(t, r, testPaths(t), nil)
	headIs := func(want string) func(Status) bool {
		return func(st Status) bool { return len(st.Agents) == 1 && st.Agents[0].Head == want }
	}
	d.waitStatus(2*time.Second, "the first head", headIs(r.Run(a, "rev-parse", "HEAD")))

	r.Write(a, "a.go", "package a\n")
	r.Commit(a, "A's work")
	d.waitStatus(3*time.Second, "the head after a commit", headIs(r.Run(a, "rev-parse", "HEAD")))

	r.Write(r.Dir, "main.txt", "x\n")
	r.Commit(r.Dir, "main moves")
	r.Run(a, "merge", "-q", "--no-edit", "main")
	d.waitStatus(3*time.Second, "the head after a merge", headIs(r.Run(a, "rev-parse", "HEAD")))
}

func TestSecondDaemonRefuses(t *testing.T) {
	r := daemonRepo(t)
	paths := testPaths(t)
	d := startDaemon(t, r, paths, nil)

	err := Run(context.Background(), Options{Dir: r.Dir, Git: r.Git(), Paths: &paths})
	if !errors.Is(err, ErrAlreadyRunning) || !strings.Contains(err.Error(), fmt.Sprintf("pid %d", os.Getpid())) {
		t.Fatalf("second Run = %v, want ErrAlreadyRunning with the pid", err)
	}
	if _, err := d.client().Ping(); err != nil {
		t.Fatalf("first daemon stopped answering: %v", err)
	}
}

// TestStaleSocket: a socket file left by a crashed daemon is removed and
// the new daemon starts.
func TestStaleSocket(t *testing.T) {
	r := daemonRepo(t)
	paths := testPaths(t)
	if err := EnsurePrivateDir(paths.RuntimeDir); err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: paths.Socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	ln.Close() // the file stays, with nothing listening: a crash's leftovers
	if _, err := Dial(paths.Socket, time.Second); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("dialing a stale socket = %v, want ErrNotRunning", err)
	}

	d := startDaemon(t, r, paths, nil)
	if _, err := d.client().Ping(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.logs.String(), "removed a stale socket") {
		t.Errorf("log should mention the stale socket:\n%s", d.logs)
	}
}

// TestShutdown: a shutdown request stops the daemon; the client hears back
// only once the socket is gone and the lock released, and no goroutine
// is left behind.
func TestShutdown(t *testing.T) {
	r := daemonRepo(t)
	r.AddWorktree("agent-a", "feat/a")
	paths := testPaths(t)
	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	d := startDaemon(t, r, paths, nil)
	c := d.client()
	if _, err := c.Status(); err != nil {
		t.Fatal(err)
	}
	if err := c.Shutdown(5 * time.Second); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if _, err := os.Lstat(paths.Socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("socket still there after shutdown returned: %v", err)
	}
	f, err := lockFile(paths.Lock)
	if err != nil {
		t.Fatalf("lock still held after shutdown returned: %v", err)
	}
	f.Close()
	select {
	case err := <-d.done:
		d.done <- err
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after shutdown")
	}
	if _, err := Dial(paths.Socket, time.Second); !errors.Is(err, ErrNotRunning) {
		t.Errorf("dial after shutdown = %v, want ErrNotRunning", err)
	}
	c.Close()

	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > baseline {
		buf := make([]byte, 1<<16)
		t.Fatalf("%d goroutines after shutdown, %d before start:\n%s", n, baseline, buf[:runtime.Stack(buf, true)])
	}
}

func TestPermissions(t *testing.T) {
	r := daemonRepo(t)
	paths := testPaths(t)
	if err := os.MkdirAll(paths.RuntimeDir, 0o755); err != nil { // too open: tightened
		t.Fatal(err)
	}
	startDaemon(t, r, paths, nil)
	for path, want := range map[string]os.FileMode{paths.RuntimeDir: 0o700, paths.Socket: 0o600, paths.Lock: 0o600} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", path, got, want)
		}
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateDir(file); err == nil {
		t.Error("EnsurePrivateDir accepted a file")
	}
}

// TestOtherUserRefused: connections from another user ID are closed
// without an answer. Tests cannot switch users, so the daemon is told to
// expect a different one.
func TestOtherUserRefused(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("peer credentials are checked on Linux only")
	}
	r := daemonRepo(t)
	other := os.Getuid() + 1
	d := startDaemon(t, r, testPaths(t), func(o *Options) { o.allowUID = &other })
	c := d.client()
	if _, err := c.Ping(); err == nil {
		t.Fatal("a connection from another user was answered")
	}
	if !strings.Contains(d.logs.String(), fmt.Sprintf("refused a connection from user %d", os.Getuid())) {
		t.Errorf("log should record the refusal:\n%s", d.logs)
	}
}

func TestProtocol(t *testing.T) {
	r := daemonRepo(t)
	d := startDaemon(t, r, testPaths(t), nil)
	conn, err := net.Dial("unix", d.paths.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 1<<16)
	read := func(after string) string {
		t.Helper()
		var out []byte
		for !bytes.HasSuffix(out, []byte("\n")) {
			n, err := conn.Read(buf)
			if err != nil {
				t.Fatalf("after %s: %v (read %q)", after, err, out)
			}
			out = append(out, buf[:n]...)
		}
		return string(out)
	}
	ask := func(line string) string {
		t.Helper()
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
		return read(fmt.Sprintf("%q", line))
	}
	// Several requests on one connection, each answered on one line.
	tests := []struct{ req, want string }{
		{`{"v":1,"id":"a","type":"ping"}`, `"id":"a","type":"ping","ok":true,"ping":{`},
		{`{"v":1,"type":"check_edit","check_edit":{"cwd":"/nowhere","path":"/nowhere/x"}}`, `"type":"check_edit","ok":true,"check_edit":{"ready":true,"changes":[],"conflicts":[],"enforce":"once"}`},
		{`{"v":1,"type":"check_edit"}`, `"type":"check_edit","ok":false,"error":{"code":"bad_request"`},
		{`{"v":1,"type":"claim_everything"}`, `"type":"claim_everything","ok":false,"error":{"code":"unknown_type"`},
		{`{"type":"ping"}`, `"ok":false,"error":{"code":"bad_request","message":"missing protocol version`},
		{`{"v":2,"type":"ping"}`, `"ok":false,"error":{"code":"unsupported_version"`},
		{`not json`, `"ok":false,"error":{"code":"bad_request"`},
		{`{"v":1,"type":"status","future_field":true}`, `"type":"status","ok":true,"status":{`},
	}
	for _, tt := range tests {
		if got := ask(tt.req); !strings.Contains(got, tt.want) || strings.Count(got, "\n") != 1 {
			t.Errorf("%s\n got  %s want %s", tt.req, got, tt.want)
		}
	}
	// A request too long to be real gets an error, then the connection closes.
	// The daemon answers as soon as maxRequestBytes have arrived with no
	// newline, so the test sends exactly that much: a longer write races
	// the close and, with macOS's small socket buffers, can fail with a
	// broken pipe after the daemon has already answered.
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	long := `{"v":1,"type":"` + strings.Repeat("x", maxRequestBytes)
	if _, err := conn.Write([]byte(long[:maxRequestBytes])); err != nil {
		t.Fatal(err)
	}
	got := read("a too-long request")
	if !strings.Contains(got, `"code":"bad_request","message":"request longer than`) {
		t.Errorf("long request: %s", got)
	}
	if _, err := conn.Read(buf); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("connection still open after a too-long request (read: %v)", err)
	}
}

// TestStatusLatency: 200 status requests, each on a new connection as the
// CLI makes them, answered from memory.
func TestStatusLatency(t *testing.T) {
	r := daemonRepo(t)
	for _, name := range []string{"a", "b", "c"} {
		dir := r.AddWorktree("agent-"+name, "feat/"+name)
		r.Write(dir, "shared.go", lines12(map[int]string{4: name}))
		r.Write(dir, name+".go", "package "+name+"\n")
	}
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "three agents with changes", func(st Status) bool {
		return len(st.Agents) == 3 && st.Agents[2].ChangedFiles == 2
	})
	p := measureStatus(t, d.paths.Socket, 200)
	t.Logf("status latency over 200 requests (dial + request + response): %s", p)
	if p.p99 > 50*time.Millisecond {
		t.Errorf("p99 latency %s, want under 50ms", p.p99)
	}
}

type latencies struct{ p50, p99, max time.Duration }

func (l latencies) String() string {
	return fmt.Sprintf("p50 %s, p99 %s, max %s", l.p50.Round(time.Microsecond), l.p99.Round(time.Microsecond), l.max.Round(time.Microsecond))
}

func measureStatus(t *testing.T, socket string, n int) latencies {
	t.Helper()
	d := make([]time.Duration, n)
	for i := range d {
		start := time.Now()
		c, err := Dial(socket, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Status(); err != nil {
			t.Fatal(err)
		}
		c.Close()
		d[i] = time.Since(start)
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return latencies{p50: d[n/2], p99: d[(n*99+99)/100-1], max: d[n-1]}
}

// TestSlowCheckDoesNotDelayStatus: while a merge check is stuck, status
// still answers fast and file events are still handled.
func TestSlowCheckDoesNotDelayStatus(t *testing.T) {
	gittest.Slow(t)
	r := daemonRepo(t)
	a, b, c := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b"), r.AddWorktree("agent-c", "feat/c")
	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	d := startDaemon(t, r, testPaths(t), func(o *Options) {
		// The first check never finishes on its own, so the daemon is
		// only ready through its fallback timeout.
		o.readyTimeout = 300 * time.Millisecond
		o.wrapCheck = func(next watcher.CheckFunc) watcher.CheckFunc {
			return func(ctx context.Context, pairs []overlap.Pair, sides map[string]merge.Side) []merge.PairResult {
				once.Do(func() { close(started) })
				select {
				case <-release:
				case <-ctx.Done():
				}
				return next(ctx, pairs, sides)
			}
		}
	})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the merge check never started")
	}
	// The daemon serves, but says it is not ready: conflicts are unknown.
	if st, err := d.client().Status(); err != nil || st.Ready || st.Daemon.LastCheck != nil {
		t.Fatalf("status during the stuck first check = ready %v, last check %v, %v; want not ready, no check", st.Ready, st.Daemon.LastCheck, err)
	}

	p := measureStatus(t, d.paths.Socket, 100)
	t.Logf("status latency while a merge check is stuck: %s", p)
	if p.p99 > 50*time.Millisecond {
		t.Errorf("p99 latency %s during a stuck check, want under 50ms", p.p99)
	}
	start := time.Now()
	r.Write(c, "c.go", "package c\n")
	d.waitStatus(2*time.Second, "C's edit during the stuck check", func(st Status) bool {
		for _, ag := range st.Agents {
			if ag.Name == "feat/c" && ag.ChangedFiles == 1 {
				return true
			}
		}
		return false
	})
	t.Logf("edit visible in status after %s while the check was stuck", time.Since(start).Round(time.Millisecond))
	if st := d.waitStatus(time.Second, "anything", func(Status) bool { return true }); len(st.Conflicts) != 0 || st.Daemon.LastCheck != nil {
		t.Errorf("a check result appeared before the check finished: %+v", st)
	}

	close(release)
	d.waitStatus(5*time.Second, "the conflict and ready once the check finished", func(st Status) bool {
		return len(st.Conflicts) == 1 && st.Ready
	})
}

func TestDefaultPaths(t *testing.T) {
	repo := Repo{CommonDir: "/home/u/src/app/.git", Root: "/home/u/src/app"}
	other := Repo{CommonDir: "/home/u/src/other/.git"}
	if k := repo.Key(); len(k) != 12 || k == other.Key() || k != (Repo{CommonDir: repo.CommonDir}).Key() {
		t.Fatalf("key %q: want 12 hex characters, stable per repository and different between them", k)
	}

	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	t.Setenv("XDG_STATE_HOME", "/home/u/.state")
	p, err := DefaultPaths(repo)
	if err != nil {
		t.Fatal(err)
	}
	k := repo.Key()
	want := Paths{
		RuntimeDir: "/run/user/1000/enodia", Socket: "/run/user/1000/enodia/" + k + ".sock", Lock: "/run/user/1000/enodia/" + k + ".lock",
		StateDir: "/home/u/.state/enodia/" + k, Log: "/home/u/.state/enodia/" + k + "/daemon.log",
	}
	if p != want {
		t.Errorf("paths = %+v\nwant    %+v", p, want)
	}

	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/u")
	p, err = DefaultPaths(repo)
	if err != nil {
		t.Fatal(err)
	}
	if wantDir := filepath.Join(os.TempDir(), "enodia-"+strconv.Itoa(os.Getuid())); p.RuntimeDir != wantDir || filepath.Dir(p.Socket) != wantDir {
		t.Errorf("without XDG_RUNTIME_DIR: %+v, want the socket in %s", p, wantDir)
	}
	if p.Log != "/home/u/.local/state/enodia/"+k+"/daemon.log" {
		t.Errorf("without XDG_STATE_HOME: log at %s", p.Log)
	}

	t.Setenv("XDG_RUNTIME_DIR", "/"+strings.Repeat("x", 100))
	if _, err := DefaultPaths(repo); err == nil || !strings.Contains(err.Error(), "too long") && !strings.Contains(err.Error(), "limit") {
		t.Errorf("long socket path: err = %v, want a clear error", err)
	}
}

// TestLowerPriority runs in a child process, since a process cannot raise
// its own priority back.
func TestLowerPriority(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "ENODIA_TEST_NICE=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 5 {
		t.Fatalf("too few threads reported: %q", out)
	}
	for _, f := range fields {
		if f != "10" {
			t.Fatalf("thread nice values %q, want all 10", out)
		}
	}
}

// printThreadNice prints each thread's nice value (field 19 of its stat).
func printThreadNice() {
	tasks, _ := os.ReadDir("/proc/self/task")
	for _, task := range tasks {
		data, err := os.ReadFile(filepath.Join("/proc/self/task", task.Name(), "stat"))
		if err != nil {
			continue
		}
		rest := string(data[bytes.LastIndexByte(data, ')')+2:]) // the name may contain spaces
		fields := strings.Fields(rest)
		fmt.Print(fields[16], " ") // nice is field 19; rest starts at field 3
	}
	fmt.Println()
}
