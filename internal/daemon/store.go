package daemon

import (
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
	pid                 int
	started             time.Time

	mu        sync.RWMutex
	ready     bool
	agents    map[string]*agentState // by agent ID
	overlaps  []watcher.OverlapRef
	conflicts []merge.Conflict
	lastCheck time.Time
	lastError string
}

type agentState struct {
	agent    watcher.Agent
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
	return &store{repo: repo, base: base, version: version, pid: pid, started: started.Round(0), agents: map[string]*agentState{}}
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
	st.agent = a
	return st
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
