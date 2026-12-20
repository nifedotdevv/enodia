package daemon

import (
	"errors"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/merge"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

func TestStore(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	s := newStore("/repo", "main", "v", 42, t0)
	a := watcher.Agent{ID: "/wt/a", Name: "feat/a", Worktree: watcher.Worktree{Path: "/wt/a", Branch: "refs/heads/feat/a", Head: "abc"}}
	b := watcher.Agent{ID: "/wt/b", Name: "wt-b", Worktree: watcher.Worktree{Path: "/wt/b", Detached: true, Head: "def"}}
	ra, rb := merge.AgentRef{ID: a.ID, Name: a.Name}, merge.AgentRef{ID: b.ID, Name: b.Name}
	conflict := merge.Conflict{A: ra, B: rb, Files: []merge.FileConflict{{Path: "x.go", Type: merge.ConflictContent}, {Path: "y.go", Type: merge.ConflictModifyDelete}}}
	main := merge.AgentRef{ID: "base:main", Name: "main", Base: true}
	withMain := merge.Conflict{A: rb, B: main, Files: []merge.FileConflict{{Path: "z.go", Type: merge.ConflictContent}}}

	s.apply(watcher.Result{Kind: watcher.ResultUpdated, Time: t0.Add(time.Minute), Agent: a, Modified: t0.Add(30 * time.Second),
		Changes: []watcher.FileChange{{Kind: watcher.Modified, Path: "x.go"}}})
	s.apply(watcher.Result{Kind: watcher.ResultUpdated, Time: t0.Add(2 * time.Minute), Agent: b,
		Changes: []watcher.FileChange{{Kind: watcher.Deleted, Path: "y.go"}}}) // only a deletion: no file to date
	s.apply(watcher.Result{Kind: watcher.ResultError, Time: t0.Add(3 * time.Minute), Agent: a, Err: errors.New("snapshot failed")})
	s.apply(watcher.Result{Kind: watcher.ResultChecked, Time: t0.Add(4 * time.Minute),
		Overlaps: []watcher.OverlapRef{{File: "x.go", Agents: []merge.AgentRef{ra, rb}}}, Conflicts: []merge.Conflict{conflict}})
	s.apply(watcher.Result{Kind: watcher.ResultError, Time: t0.Add(5 * time.Minute), Err: errors.New("file watcher: overflow"),
		Overlaps: []watcher.OverlapRef{{File: "x.go", Agents: []merge.AgentRef{ra, rb}}}, Conflicts: []merge.Conflict{conflict, withMain}})

	st := s.status(t0.Add(10 * time.Minute))
	if st.Ready || st.Repo != "/repo" || st.Base != "main" {
		t.Errorf("header = %q %q ready=%v", st.Repo, st.Base, st.Ready)
	}
	if len(st.Agents) != 2 {
		t.Fatalf("agents = %+v", st.Agents)
	}
	ga, gb := st.Agents[0], st.Agents[1]
	if ga.Name != "feat/a" || ga.Branch != "feat/a" || ga.Detached || ga.ChangedFiles != 1 || ga.Error != "snapshot failed" ||
		ga.LastChange == nil || !ga.LastChange.Equal(t0.Add(30*time.Second)) {
		t.Errorf("agent a = %+v", ga)
	}
	if gb.Name != "wt-b" || gb.Branch != "" || !gb.Detached || gb.LastChange == nil || !gb.LastChange.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("agent b = %+v (a deletion dates from when it was seen)", gb)
	}
	if len(st.Conflicts) != 3 || st.Conflicts[0] != (ConflictStatus{Type: "content", File: "x.go", A: AgentRef{ID: ra.ID, Name: ra.Name}, B: AgentRef{ID: rb.ID, Name: rb.Name}}) ||
		st.Conflicts[1].Type != "modify/delete" || st.Conflicts[1].File != "y.go" ||
		st.Conflicts[2] != (ConflictStatus{Type: "content", File: "z.go", A: AgentRef{ID: rb.ID, Name: rb.Name}, B: AgentRef{ID: "base:main", Name: "main", Base: true}}) {
		t.Errorf("conflicts = %+v, want one per file with its type, the last with main", st.Conflicts)
	}
	if len(st.Overlaps) != 1 || st.Overlaps[0].File != "x.go" {
		t.Errorf("overlaps = %+v", st.Overlaps)
	}
	if st.Daemon.UptimeSeconds != 600 || st.Daemon.LastCheck == nil || !st.Daemon.LastCheck.Equal(t0.Add(4*time.Minute)) ||
		st.Daemon.LastError != "file watcher: overflow" || st.Daemon.PID != 42 {
		t.Errorf("daemon = %+v", st.Daemon)
	}

	// A new snapshot clears the agent's error; removal and ready land too.
	s.apply(watcher.Result{Kind: watcher.ResultUpdated, Time: t0.Add(6 * time.Minute), Agent: a})
	s.apply(watcher.Result{Kind: watcher.ResultRemoved, Time: t0.Add(7 * time.Minute), Agent: b})
	s.apply(watcher.Result{Kind: watcher.ResultReady, Time: t0.Add(8 * time.Minute)})
	st = s.status(t0.Add(10 * time.Minute))
	if !st.Ready || len(st.Agents) != 1 || st.Agents[0].Error != "" || st.Agents[0].LastChange != nil || len(st.Conflicts) != 0 {
		t.Errorf("after update, removal and ready: %+v", st)
	}
}

// TestStoreUptimeUsesWallClock proves uptime counts time the machine slept.
// Go cannot build two times whose monotonic and wall clocks disagree, so
// the test checks the cause: the start time carries no monotonic reading,
// which makes every uptime a wall-clock difference.
func TestStoreUptimeUsesWallClock(t *testing.T) {
	started := time.Now()
	s := newStore("/repo", "main", "v", 1, started)
	if s.started != started.Round(0) {
		t.Fatal("the start time keeps Go's monotonic clock reading, so uptime would leave out time the machine slept")
	}
	if got := s.status(started.Add(2 * time.Hour)).Daemon.UptimeSeconds; got != 7200 {
		t.Errorf("uptime after 2h = %ds, want 7200", got)
	}
}
