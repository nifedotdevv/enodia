package daemon

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nifedotdevv/enodia/internal/merge"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

// store holds the latest state, built from the engine's results. The
// daemon applies every result as soon as it arrives, so the engine never
// waits, and answers status requests from here alone: no git command
// runs on the request path. Each result carries the full overlap and
// conflict picture, so the latest one wins.
type store struct {
	repo, base, version string
	repoRoot            string // the main checkout's folder, symlinks resolved
	pid                 int
	started             time.Time

	mu        sync.RWMutex
	ready     bool
	agents    map[string]*agentState // by agent ID
	overlaps  []watcher.OverlapRef
	conflicts []merge.Conflict
	lastCheck time.Time
	lastError string

	hooks hookTimes // its own lock: recording never waits on a status
}

type agentState struct {
	agent    watcher.Agent
	root     string // the worktree's folder, symlinks resolved, for matching hook paths
	changes  []watcher.FileChange
	modified time.Time // newest modification time of the changed files
	seen     time.Time // when this work was reported
	err      string
}

// newStore keeps started as a wall-clock time only (Round(0) drops Go's
// monotonic clock reading). Go measures between two time.Now() readings
// with a clock that stops while the machine sleeps, which would make
// uptime leave out the time asleep and disagree with every other time in
// status.
func newStore(repo, base, version string, pid int, started time.Time) *store {
	return &store{repo: repo, base: base, version: version, repoRoot: resolve(repo), pid: pid, started: started.Round(0), agents: map[string]*agentState{}}
}

// apply folds one engine result into the state.
func (s *store) apply(r watcher.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Kind {
	case watcher.ResultUpdated:
		a := s.agent(r.Agent)
		a.changes, a.modified, a.seen, a.err = r.Changes, r.Modified, r.Time, ""
	case watcher.ResultRemoved:
		delete(s.agents, r.Agent.ID)
	case watcher.ResultChecked:
		s.lastCheck = r.Time
	case watcher.ResultReady:
		s.ready = true
	case watcher.ResultError:
		msg := "unknown error"
		if r.Err != nil {
			msg = r.Err.Error()
		}
		if r.Agent.ID != "" {
			s.agent(r.Agent).err = msg
		} else {
			s.lastError = msg
		}
	}
	s.overlaps, s.conflicts = r.Overlaps, r.Conflicts
}

// agent returns the state for a, creating it, and records a's latest
// name and branch. The caller holds s.mu.
func (s *store) agent(a watcher.Agent) *agentState {
	st, ok := s.agents[a.ID]
	if !ok {
		st = &agentState{}
		s.agents[a.ID] = st
	}
	if !ok || st.agent.Worktree.Path != a.Worktree.Path {
		// Resolved here, as results arrive, so check_edit reads no files.
		st.root = resolve(a.Worktree.Path)
	}
	st.agent = a
	return st
}

// resolve returns path cleaned, with symlinks resolved if it exists.
func resolve(path string) string {
	if path == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return filepath.Clean(path)
}

// within returns path relative to root, slash-separated, if path is root
// or inside it.
func within(root, path string) (string, bool) {
	if root == "" {
		return "", false
	}
	if path == root {
		return "", true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	rel, ok := strings.CutPrefix(path, prefix)
	if !ok {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// checkEdit answers a hook from memory: the agent whose worktree holds
// the caller's cwd, and every change and conflict in the file. Worktrees
// can nest (Claude Code puts subagents' worktrees inside the main
// checkout), so the deepest one holding a path wins.
func (s *store) checkEdit(req CheckEditRequest) CheckEdit {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ans := CheckEdit{Ready: s.ready, Changes: []AgentChange{}, Conflicts: []ConflictStatus{}}

	var caller *agentState
	for _, a := range s.agents {
		if _, ok := within(a.root, req.Cwd); ok && (caller == nil || len(a.root) > len(caller.root)) {
			caller = a
		}
	}
	if caller != nil {
		ans.Agent = &AgentRef{ID: caller.agent.ID, Name: caller.agent.Name}
	}

	if req.Path == "" {
		return ans
	}
	file, found, depth := "", false, -1
	try := func(root string) {
		if rel, ok := within(root, req.Path); ok && rel != "" && len(root) > depth {
			file, found, depth = rel, true, len(root)
		}
	}
	try(s.repoRoot)
	for _, a := range s.agents {
		try(a.root)
	}
	if !found {
		return ans
	}
	ans.File = file

	for _, a := range s.agents {
		for _, c := range a.changes {
			if c.Path == file || c.OldPath == file {
				ans.Changes = append(ans.Changes, AgentChange{
					Agent: AgentRef{ID: a.agent.ID, Name: a.agent.Name},
					Kind:  c.Kind.String(), Path: c.Path, OldPath: c.OldPath,
				})
			}
		}
	}
	sort.Slice(ans.Changes, func(i, j int) bool {
		a, b := ans.Changes[i].Agent, ans.Changes[j].Agent
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	for _, c := range s.conflicts {
		for _, f := range c.Files {
			if f.Path == file {
				ans.Conflicts = append(ans.Conflicts, ConflictStatus{
					Type: string(f.Type), File: f.Path,
					A: AgentRef{ID: c.A.ID, Name: c.A.Name, Base: c.A.Base}, B: AgentRef{ID: c.B.ID, Name: c.B.Name, Base: c.B.Base},
				})
			}
		}
	}
	return ans
}

// hookWindow is how many recent check_edit requests the timings cover.
const hookWindow = 1024

// hookTimes keeps the daemon's time for the most recent check_edit
// requests, and how many there have been.
type hookTimes struct {
	mu    sync.Mutex
	calls int64
	ring  [hookWindow]time.Duration
}

func (h *hookTimes) record(d time.Duration) {
	h.mu.Lock()
	h.ring[h.calls%hookWindow] = d
	h.calls++
	h.mu.Unlock()
}

// stats returns nil before the first call.
func (h *hookTimes) stats() *HookStats {
	h.mu.Lock()
	n := min(h.calls, hookWindow)
	recent := make([]time.Duration, n)
	copy(recent, h.ring[:n])
	calls := h.calls
	h.mu.Unlock()
	if n == 0 {
		return nil
	}
	sort.Slice(recent, func(i, j int) bool { return recent[i] < recent[j] })
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	return &HookStats{
		Calls: calls,
		P50Ms: ms(recent[(n-1)/2]),
		P99Ms: ms(recent[(n*99+99)/100-1]),
		MaxMs: ms(recent[n-1]),
	}
}

func (s *store) isReady() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ready
}

func (s *store) ping() Ping {
	return Ping{PID: s.pid, Version: s.version, Protocol: ProtocolVersion, Repo: s.repo, Started: s.started, Ready: s.isReady()}
}

// status returns a copy of the current state.
func (s *store) status(now time.Time) Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Status{
		Repo:      s.repo,
		Base:      s.base,
		Ready:     s.ready,
		Agents:    []AgentStatus{},
		Overlaps:  []OverlapStatus{},
		Conflicts: []ConflictStatus{},
		Daemon: DaemonStatus{
			PID: s.pid, Version: s.version, Protocol: ProtocolVersion, Started: s.started,
			UptimeSeconds: int64(now.Sub(s.started) / time.Second), LastError: s.lastError,
			Hooks: s.hooks.stats(),
		},
	}
	if !s.lastCheck.IsZero() {
		t := s.lastCheck
		st.Daemon.LastCheck = &t
	}
	for _, a := range s.agents {
		as := AgentStatus{
			ID:           a.agent.ID,
			Name:         a.agent.Name,
			Branch:       strings.TrimPrefix(a.agent.Worktree.Branch, "refs/heads/"),
			Detached:     a.agent.Worktree.Detached,
			Head:         a.agent.Worktree.Head,
			ChangedFiles: len(a.changes),
			Changes:      make([]FileChange, len(a.changes)),
			Error:        a.err,
		}
		for i, c := range a.changes {
			as.Changes[i] = FileChange{Kind: c.Kind.String(), Path: c.Path, OldPath: c.OldPath}
		}
		switch {
		case !a.modified.IsZero():
			t := a.modified
			as.LastChange = &t
		case len(a.changes) > 0: // only deletions: no file left to date
			t := a.seen
			as.LastChange = &t
		}
		st.Agents = append(st.Agents, as)
	}
	sort.Slice(st.Agents, func(i, j int) bool {
		if st.Agents[i].Name != st.Agents[j].Name {
			return st.Agents[i].Name < st.Agents[j].Name
		}
		return st.Agents[i].ID < st.Agents[j].ID
	})
	for _, o := range s.overlaps {
		os := OverlapStatus{File: o.File, Agents: make([]AgentRef, len(o.Agents))}
		for i, a := range o.Agents {
			os.Agents[i] = AgentRef{ID: a.ID, Name: a.Name}
		}
		st.Overlaps = append(st.Overlaps, os)
	}
	for _, c := range s.conflicts {
		for _, f := range c.Files {
			st.Conflicts = append(st.Conflicts, ConflictStatus{
				Type: string(f.Type), File: f.Path,
				A: AgentRef{ID: c.A.ID, Name: c.A.Name, Base: c.A.Base}, B: AgentRef{ID: c.B.ID, Name: c.B.Name, Base: c.B.Base},
			})
		}
	}
	return st
}
