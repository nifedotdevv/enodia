package daemon

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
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
	commonDir           string // the shared .git folder, for reading the base's tip
	enforce             string // enodia.enforce; once if empty
	pid                 int
	started             time.Time

	// refresh asks the engine to snapshot agents now; nil if there is no
	// engine. Called without s.mu held.
	refresh func(ids ...string)

	mu        sync.RWMutex
	ready     bool
	agents    map[string]*agentState // by agent ID
	overlaps  []watcher.OverlapRef
	conflicts []merge.Conflict
	lastCheck time.Time
	lastError string

	// Claims are kept here too, so claim and status requests are answered
	// from memory; the server's claims writer takes the pending events
	// and writes them to the log.
	claims    *claims.Tracker
	claimsLog claimsLogState
	notify    func() // tells the claims writer there are events to write; nil if there is none

	// What each listener has been told, which facts exist, and the
	// counters; guarded by mu.
	mem memory
	sub subagents // agents known from hook events: sessions' main threads and subagents
	// sweep wakes the mark sweeper (runMarkSweeper); nil when none runs.
	sweep chan struct{}

	hooks hookTimes // its own lock: recording never waits on a status
}

// claimsLogState is what the store knows about the claims log in git.
type claimsLogState struct {
	commit   string    // where the ref was when last read or written
	written  time.Time // when this daemon last wrote it
	err      string    // the last failure, until the next success
	disabled bool      // the log could not be read at start: claims stay in memory
}

type agentState struct {
	agent    watcher.Agent
	root     string // the worktree's folder, symlinks resolved, for matching hook paths
	gitDir   string // its git folder, for reading HEAD without git; "" if unknown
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
	return &store{repo: repo, base: base, version: version, repoRoot: resolve(repo), pid: pid, started: started.Round(0),
		agents: map[string]*agentState{}, claims: claims.NewTracker(), mem: newMemory(), sub: newSubagents()}
}

// enforceMode returns enodia.enforce, once by default.
func (s *store) enforceMode() string {
	if s.enforce == "" {
		return watcher.EnforceOnce
	}
	return s.enforce
}

// apply folds one engine result into the state.
func (s *store) apply(r watcher.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Kind {
	case watcher.ResultUpdated:
		a := s.agent(r.Agent)
		a.changes, a.modified, a.seen, a.err = r.Changes, r.Modified, r.Time, ""
		s.claims.Changed(claimAgent(r.Agent), changedPaths(r.Changes), r.Time)
		s.kickSweep() // a snapshot follows every commit: look for committed marks
	case watcher.ResultRemoved:
		delete(s.agents, r.Agent.ID)
		s.claims.Removed(r.Agent.ID, r.Time)
	case watcher.ResultChecked:
		s.lastCheck = r.Time
	case watcher.ResultReady:
		s.ready = true
		live := make(map[string]bool, len(s.agents))
		for id := range s.agents {
			live[id] = true
		}
		s.claims.Ready(live, r.Time)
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
	s.claimsChanged()
	s.mem.note(s.currentFacts(), r.Time)
}

// currentFacts lists every fact the stored state holds, for every
// listener alike. The caller holds s.mu.
func (s *store) currentFacts() map[factKey]bool {
	cur := map[factKey]bool{}
	for id, a := range s.agents {
		for _, c := range a.changes {
			kind := FactChanging
			if c.Kind == watcher.Added {
				kind = FactCreated
			}
			cur[factKey{kind, id, c.Path}] = true
			if c.OldPath != "" {
				cur[factKey{FactChanging, id, c.OldPath}] = true
			}
		}
	}
	for _, c := range s.claims.Claims() {
		cur[factKey{FactClaimed, c.Agent.ID, c.Path}] = true
	}
	for _, cf := range s.conflicts {
		for _, f := range cf.Files {
			cur[factKey{FactConflict, conflictAgents(cf), f.Path}] = true
		}
	}
	for _, m := range s.sub.marks {
		cur[factKey{m.kind, m.agent, m.file}] = true
	}
	return cur
}

// claimAgent names a for the claims log.
func claimAgent(a watcher.Agent) claims.Agent {
	return claims.Agent{ID: a.ID, Name: a.Name, Branch: strings.TrimPrefix(a.Worktree.Branch, "refs/heads/")}
}

// changedPaths lists every file the changes touch, a rename's old path
// included.
func changedPaths(changes []watcher.FileChange) []string {
	paths := make([]string, 0, len(changes))
	for _, c := range changes {
		paths = append(paths, c.Path)
		if c.OldPath != "" {
			paths = append(paths, c.OldPath)
		}
	}
	return paths
}

// claimsChanged wakes the claims writer if there are events to write.
// The caller holds s.mu.
func (s *store) claimsChanged() {
	if s.claims.Pending() > 0 && s.notify != nil {
		s.notify()
	}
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
		// Resolved here, as results arrive, so check_edit reads only the
		// files its re-check needs.
		st.root = resolve(a.Worktree.Path)
		st.gitDir, _ = gitDirOf(st.root)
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

// callerOf returns the agent whose worktree holds dir: the deepest one,
// since worktrees can nest. The caller holds s.mu.
func (s *store) callerOf(dir string) *agentState {
	var caller *agentState
	for _, a := range s.agents {
		if _, ok := within(a.root, dir); ok && (caller == nil || len(a.root) > len(caller.root)) {
			caller = a
		}
	}
	return caller
}

// fileIn returns path relative to a's worktree, if the deepest worktree
// holding path is a's and path names a file there: not the worktree
// itself, and nothing in .git. The caller holds s.mu.
func (s *store) fileIn(a *agentState, path string) (string, bool) {
	file, depth := "", -1
	owner := ""
	try := func(root string) {
		if rel, ok := within(root, path); ok && len(root) > depth {
			file, depth, owner = rel, len(root), root
		}
	}
	try(s.repoRoot)
	for _, other := range s.agents {
		try(other.root)
	}
	if owner != a.root || file == "" || file == ".git" || strings.HasPrefix(file, ".git/") {
		return "", false
	}
	return file, true
}

// claimResults maps the tracker's results to the protocol's.
var claimResults = map[string]string{
	claims.Claimed:     ClaimClaimed,
	claims.Already:     ClaimAlready,
	claims.Taken:       ClaimTaken,
	claims.Released:    ClaimReleased,
	claims.NotClaimed:  ClaimNotClaimed,
	claims.WhileChange: ClaimWhileChange,
}

// claim makes or releases explicit claims for the agent whose worktree
// holds the caller's folder. It answers from memory; the claims writer
// puts the change in the log within a second.
func (s *store) claim(req ClaimRequest, now time.Time) (Claim, *Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	caller, h, cwd := s.mcpCaller(req.ToolUseID, req.Cwd)
	if caller == nil {
		return Claim{}, &Error{Code: CodeNotAgent, Message: fmt.Sprintf("%s is not in an agent's worktree", cwd)}
	}
	ans := Claim{Agent: s.ref(caller.agent.ID, caller.agent.Name, false), Results: make([]ClaimResult, len(req.Paths))}
	if s.sharesFolder(h) {
		r := h.ref()
		ans.By = &r
	}
	delete(s.sub.done, s.doneKey(caller, h)) // working again
	var files []string
	var at []int // each file's index in the results
	for i, p := range req.Paths {
		ans.Results[i].Path = p
		if !filepath.IsAbs(p) { // from the MCP server: relative to the caller's folder
			p = ResolvePath(filepath.Join(cwd, p))
		}
		file, ok := s.fileIn(caller, p)
		if !ok {
			ans.Results[i].Result = ClaimOutside
			continue
		}
		ans.Results[i].File = file
		if sib := s.siblingClaim(caller, h, file); sib != nil {
			// The folder's agent holds it, but for another subagent: to this
			// one it is taken, never "already" its own, and not its to release.
			c, _ := s.claims.On(file)
			cs := s.claimStatus(c)
			ans.Results[i].Result, ans.Results[i].Claim, ans.Results[i].ClaimedBy = ClaimTaken, &cs, sib
			continue
		}
		files, at = append(files, file), append(at, i)
	}
	var outcomes []claims.Outcome
	if req.Release {
		outcomes = s.claims.Release(claimAgent(caller.agent), files, now)
	} else {
		outcomes = s.claims.Claim(claimAgent(caller.agent), files, now)
	}
	for k, o := range outcomes {
		r := &ans.Results[at[k]]
		r.Result = claimResults[o.Result]
		switch key := o.Path; {
		case o.Result == claims.Claimed && s.sharesFolder(h):
			s.sub.claimedBy[key] = h.key()
		case o.Result == claims.Claimed, o.Result == claims.Released:
			delete(s.sub.claimedBy, key)
		}
		if o.Claim != nil {
			cs := s.claimStatus(*o.Claim)
			r.Claim = &cs
		}
	}
	s.claimsChanged()
	s.mem.note(s.currentFacts(), now)
	return ans, nil
}

// siblingClaim names the subagent that made the explicit claim on file,
// held by the caller's worktree agent, when the caller is another
// subagent sharing that folder; otherwise nil. The caller holds s.mu.
func (s *store) siblingClaim(caller *agentState, h *hookAgent, file string) *AgentRef {
	if !s.sharesFolder(h) {
		return nil
	}
	by := s.sub.claimedBy[file]
	c, ok := s.claims.On(file)
	if by == "" || by == h.key() || !ok || c.Kind != claims.Explicit || c.Agent.ID != caller.agent.ID {
		return nil
	}
	if bh := s.sub.agents[by]; bh != nil {
		r := bh.ref()
		return &r
	}
	return &AgentRef{ID: by, Name: by}
}

// claimStatus shows a claim with its agent's current name, if the agent
// is still here. The caller holds s.mu.
func (s *store) claimStatus(c claims.Claim) ClaimStatus {
	ref := s.ref(c.Agent.ID, c.Agent.Name, false)
	return ClaimStatus{File: c.Path, Agent: ref, Branch: c.Agent.Branch, Kind: c.Kind, Since: c.Since}
}

// loadClaims starts from the claims read from the log at commit.
func (s *store) loadClaims(commit string, cs []claims.Claim) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claims.Load(cs)
	s.claimsLog.commit = commit
	s.mem.note(s.currentFacts(), time.Now())
}

// claimsUnreadable records that the log could not be read at start, so
// it is never written: claims stay in memory until the daemon restarts.
func (s *store) claimsUnreadable(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimsLog.disabled = true
	s.claimsLog.err = err.Error() + "; claims are kept in memory only"
}

// takeClaims hands the claims writer the pending events, every live
// claim, and the commit to write on top of. ok is false when there is
// nothing to write, or the log cannot be written.
func (s *store) takeClaims() (batch []claims.Event, live []claims.Claim, old string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimsLog.disabled || s.claims.Pending() == 0 {
		return nil, nil, "", false
	}
	return s.claims.Take(), s.claims.Claims(), s.claimsLog.commit, true
}

// claimsWritten records a successful write.
func (s *store) claimsWritten(commit string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimsLog.commit, s.claimsLog.written, s.claimsLog.err = commit, at.Round(0), ""
}

// claimsFailed puts a batch that could not be written back in front of
// the pending events, for the next try.
func (s *store) claimsFailed(batch []claims.Event, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claims.Requeue(batch)
	s.claimsLog.err = err.Error()
}

// rebaseClaims builds on a log something else moved to commit: its claims
// win, and batch and the newer pending events are applied on top.
func (s *store) rebaseClaims(commit string, theirs []claims.Claim, batch []claims.Event, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	live := make(map[string]bool, len(s.agents))
	for id := range s.agents {
		live[id] = true
	}
	s.claims.Rebase(theirs, batch, live, now)
	s.claimsLog.commit = commit
	s.mem.note(s.currentFacts(), now)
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
	return s.statusLocked(now)
}

// statusLocked is status for a caller that holds s.mu.
func (s *store) statusLocked(now time.Time) Status {
	st := Status{
		Repo:      s.repo,
		Base:      s.base,
		Ready:     s.ready,
		Agents:    []AgentStatus{},
		Overlaps:  []OverlapStatus{},
		Conflicts: []ConflictStatus{},
		Claims:    []ClaimStatus{},
		Daemon: DaemonStatus{
			PID: s.pid, Version: s.version, Protocol: ProtocolVersion, Started: s.started,
			UptimeSeconds: int64(now.Sub(s.started) / time.Second), LastError: s.lastError,
			Hooks:     s.hooks.stats(),
			ClaimsLog: ClaimsLog{Ref: claims.Ref, Commit: s.claimsLog.commit, Pending: s.claims.Pending(), Error: s.claimsLog.err},
			Enforce:   s.enforceMode(),
			Counters:  s.mem.total,
		},
	}
	if !s.claimsLog.written.IsZero() {
		t := s.claimsLog.written
		st.Daemon.ClaimsLog.Written = &t
	}
	for _, c := range s.claims.Claims() {
		st.Claims = append(st.Claims, s.claimStatus(c))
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
		if c, ok := s.mem.counters[a.agent.ID]; ok {
			as.Counters = *c
		}
		if t, ok := s.sub.done[a.agent.ID]; ok {
			as.Done = &t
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
		if r := s.ref(a.agent.ID, a.agent.Name, false); r.Session != "" {
			h := s.sub.agents[hookID(r.Session, r.Subagent)]
			as.Name, as.Session, as.Subagent, as.Type, as.Stopped = r.Name, r.Session, r.Subagent, r.Type, h.stopped
			as.Description = h.desc
		}
		st.Agents = append(st.Agents, as)
	}
	s.hookStatus(&st)
	sort.Slice(st.Agents, func(i, j int) bool {
		if st.Agents[i].Name != st.Agents[j].Name {
			return st.Agents[i].Name < st.Agents[j].Name
		}
		return st.Agents[i].ID < st.Agents[j].ID
	})
	for _, o := range s.overlaps {
		os := OverlapStatus{File: o.File, Agents: make([]AgentRef, len(o.Agents))}
		for i, a := range o.Agents {
			os.Agents[i] = s.ref(a.ID, a.Name, false)
		}
		st.Overlaps = append(st.Overlaps, os)
	}
	for _, c := range s.conflicts {
		for _, f := range c.Files {
			st.Conflicts = append(st.Conflicts, ConflictStatus{
				Type: string(f.Type), File: f.Path,
				A: s.ref(c.A.ID, c.A.Name, c.A.Base), B: s.ref(c.B.ID, c.B.Name, c.B.Base),
			})
		}
	}
	return st
}
