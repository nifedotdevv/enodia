package daemon

import (
	"fmt"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// TestCheckEdit: the daemon names the calling agent from its cwd and gives
// every change and conflict in the file, from memory.
func TestCheckEdit(t *testing.T) {
	r := daemonRepo(t)
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	// A worktree nested in the main checkout, as Claude Code makes them.
	nested := filepath.Join(r.Dir, ".claude", "worktrees", "agent-n")
	r.Run(r.Dir, "worktree", "add", "-q", "-b", "worktree-agent-n", nested, "main")
	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	r.Write(b, "only-b.go", "package b\n")
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "the conflict", func(st Status) bool { return len(st.Conflicts) == 1 })
	c := d.client()

	ask := func(cwd, path string) CheckEdit {
		t.Helper()
		ans, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: "PreToolUse", Tool: "Edit", Cwd: cwd, Path: path})
		if err != nil {
			t.Fatal(err)
		}
		return ans
	}
	names := func(ans CheckEdit) []string {
		var out []string
		for _, ch := range ans.Changes {
			out = append(out, ch.Agent.Name+":"+ch.Kind)
		}
		return out
	}

	// Agent A, in a subfolder of its worktree, about to edit the shared file.
	ans := ask(filepath.Join(a, "sub"), filepath.Join(a, "shared.go"))
	if !ans.Ready || ans.Agent == nil || ans.Agent.ID != a || ans.Agent.Name != "feat/a" || ans.File != "shared.go" {
		t.Fatalf("A on shared.go: %+v", ans)
	}
	if got := fmt.Sprint(names(ans)); got != "[feat/a:M feat/b:M]" {
		t.Errorf("changes = %s, want both agents", got)
	}
	if len(ans.Conflicts) != 1 || ans.Conflicts[0].File != "shared.go" || ans.Conflicts[0].Type != "content" {
		t.Errorf("conflicts = %+v, want the content conflict", ans.Conflicts)
	}

	// The same file, read through the main checkout by agent B: the path
	// maps to the repository's file, wherever it is opened.
	ans = ask(b, filepath.Join(r.Dir, "shared.go"))
	if ans.Agent == nil || ans.Agent.ID != b || ans.File != "shared.go" || len(ans.Changes) != 2 || len(ans.Conflicts) != 1 {
		t.Errorf("B on the main checkout's shared.go: %+v", ans)
	}

	// A file only B changes, asked about by the nested worktree's agent:
	// the deepest worktree holding the cwd is the caller.
	ans = ask(nested, filepath.Join(nested, "only-b.go"))
	if ans.Agent == nil || ans.Agent.ID != nested || ans.File != "only-b.go" {
		t.Errorf("nested agent: %+v, want agent %s", ans, nested)
	}
	if got := fmt.Sprint(names(ans)); got != "[feat/b:A]" || len(ans.Conflicts) != 0 {
		t.Errorf("only-b.go: changes %s, conflicts %+v", got, ans.Conflicts)
	}

	// The main checkout on the base branch is no agent, and a file no one
	// changed has no facts.
	ans = ask(r.Dir, filepath.Join(r.Dir, "README.md"))
	if ans.Agent != nil || ans.File != "README.md" || len(ans.Changes) != 0 || len(ans.Conflicts) != 0 {
		t.Errorf("main checkout, README.md: %+v", ans)
	}
	// A path outside every worktree, and a call with no path.
	ans = ask(a, filepath.Join(filepath.Dir(r.Dir), "elsewhere.go"))
	if ans.Agent == nil || ans.File != "" || len(ans.Changes) != 0 {
		t.Errorf("outside every worktree: %+v", ans)
	}
	if ans = ask(a, ""); ans.Agent == nil || ans.File != "" {
		t.Errorf("no path: %+v", ans)
	}

	st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
	if h := st.Daemon.Hooks; h == nil || h.Calls != 6 || h.MaxMs <= 0 || h.P50Ms > h.P99Ms || h.P99Ms > h.MaxMs {
		t.Errorf("hook stats after 6 calls = %+v", h)
	}
}

// TestCheckEditLatency: the daemon's own time per check_edit, as status
// reports it, for an Edit of a file with three conflicts. Each request
// comes on a new connection, as each hook process makes one. Two paths:
// a listener that has been told every fact (no file is read: under 1 ms
// at p99), and a new listener on every call, so every call re-checks
// three conflicts and three changes by hashing files and reading HEADs,
// and blocks (under 5 ms at p99, a tenth of the hook's 50 ms budget).
func TestCheckEditLatency(t *testing.T) {
	r := daemonRepo(t)
	var dirs []string
	for _, name := range []string{"a", "b", "c", "d"} {
		dir := r.AddWorktree("agent-"+name, "feat/"+name)
		r.Write(dir, "shared.go", lines12(map[int]string{4: name}))
		for i := 0; i < 50; i++ {
			r.Write(dir, fmt.Sprintf("%s/f%02d.go", name, i), "package "+name+"\n")
		}
		dirs = append(dirs, dir)
	}
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(10*time.Second, "four agents with 51 changes each and their conflicts", func(st Status) bool {
		if len(st.Agents) != 4 || len(st.Conflicts) != 6 {
			return false
		}
		for _, a := range st.Agents {
			if a.ChangedFiles != 51 {
				return false
			}
		}
		return true
	})

	const n = 1000
	measure := func(what string, session func(i int) string, want string) *HookStats {
		t.Helper()
		rtt := make([]time.Duration, n)
		for i := range rtt {
			start := time.Now()
			c, err := Dial(d.paths.Socket, 2*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			dir := dirs[i%len(dirs)]
			ans, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventPreToolUse, Tool: "Edit",
				SessionID: session(i), Cwd: dir, Path: filepath.Join(dir, "shared.go")})
			if err != nil {
				t.Fatal(err)
			}
			c.Close()
			rtt[i] = time.Since(start)
			if i >= len(dirs) && ans.Decision != want {
				t.Fatalf("%s, call %d: decision %q, want %q", what, i, ans.Decision, want)
			}
		}
		sort.Slice(rtt, func(i, j int) bool { return rtt[i] < rtt[j] })
		st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
		h := st.Daemon.Hooks
		t.Logf("check_edit, %s, daemon's own time over the last %d: p50 %.3f ms, p99 %.3f ms, max %.3f ms", what, min(n, hookWindow), h.P50Ms, h.P99Ms, h.MaxMs)
		t.Logf("check_edit, %s, client round trip with dial over %d: p50 %s, p99 %s, max %s", what, n,
			rtt[n/2].Round(time.Microsecond), rtt[n*99/100-1].Round(time.Microsecond), rtt[n-1].Round(time.Microsecond))
		return h
	}
	told := measure("facts already told", func(int) string { return "one-session" }, "")
	if told.Calls != n {
		t.Fatalf("hook stats = %+v, want %d calls", told, n)
	}
	rechecked := measure("re-check and block on every call", func(i int) string { return fmt.Sprintf("session-%d", i) }, DecisionBlock)
	if rechecked.Calls != 2*n {
		t.Fatalf("hook stats = %+v, want %d calls", rechecked, 2*n)
	}
	// The targets are for a quiet machine (the plan's words). Under -short
	// (make test-fast, and CI's shared macOS runner, where scheduling
	// noise alone has pushed the slowest 1% past them) and under the race
	// detector the numbers are measured and logged, not checked, as with
	// every other test that depends on real time.
	switch {
	case raceEnabled:
		t.Log("race detector on: the time targets are not checked")
		return
	case testing.Short():
		t.Log("-short: the time targets are not checked; make test checks them")
		return
	}
	if told.P99Ms >= 1 {
		t.Errorf("facts already told: daemon's p99 %.3f ms, want under 1 ms", told.P99Ms)
	}
	if rechecked.P99Ms >= 5 {
		t.Errorf("re-check on every call: daemon's p99 %.3f ms, want under 5 ms", rechecked.P99Ms)
	}
}

func TestHookTimes(t *testing.T) {
	var h hookTimes
	if h.stats() != nil {
		t.Fatal("stats before any call should be nil")
	}
	for i := 1; i <= 100; i++ {
		h.record(time.Duration(i) * time.Millisecond)
	}
	if s := h.stats(); s.Calls != 100 || s.P50Ms != 50 || s.P99Ms != 99 || s.MaxMs != 100 {
		t.Errorf("1..100 ms: %+v, want p50 50, p99 99, max 100", s)
	}
	// Past the window, only the most recent calls count; calls keeps counting.
	for i := 0; i < hookWindow; i++ {
		h.record(time.Millisecond)
	}
	if s := h.stats(); s.Calls != 100+hookWindow || s.MaxMs != 1 {
		t.Errorf("after a full window of 1 ms: %+v", s)
	}
}

func TestWithin(t *testing.T) {
	tests := []struct {
		root, path, rel string
		ok              bool
	}{
		{"/r", "/r", "", true},
		{"/r", "/r/a/b.go", "a/b.go", true},
		{"/r", "/rx/a.go", "", false},
		{"/r", "/a.go", "", false},
		{"", "/r/a.go", "", false},
		{"/", "/a.go", "a.go", true},
	}
	for _, tt := range tests {
		if rel, ok := within(tt.root, tt.path); rel != tt.rel || ok != tt.ok {
			t.Errorf("within(%q, %q) = %q, %v; want %q, %v", tt.root, tt.path, rel, ok, tt.rel, tt.ok)
		}
	}
}
