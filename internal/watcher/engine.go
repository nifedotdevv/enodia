package watcher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/merge"
	"github.com/nifedotdevv/enodia/internal/overlap"
)

// rediscoverDelay debounces worktree list and base branch changes: `git
// worktree add` writes several files before the new worktree is usable.
const rediscoverDelay = 300 * time.Millisecond

// ResultKind says what a Result reports.
type ResultKind string

const (
	// ResultUpdated: an agent's work was seen for the first time or
	// changed, or its branch (and so its name) changed.
	ResultUpdated ResultKind = "updated"
	// ResultRemoved: an agent's worktree went away.
	ResultRemoved ResultKind = "removed"
	// ResultChecked: a round of merge checks finished; Conflicts is
	// up to date for the pairs it covered.
	ResultChecked ResultKind = "checked"
	// ResultReady: every agent found at start has had its first snapshot,
	// and the merge checks those snapshots called for have finished, so
	// its Conflicts are complete. Sent once.
	ResultReady ResultKind = "ready"
	// ResultError: a snapshot or check failed; the engine carries on.
	ResultError ResultKind = "error"
)

// OverlapRef is a file that two or more agents are changing.
type OverlapRef struct {
	File   string
	Agents []merge.AgentRef // sorted by ID
}

// Result is one structured fact from the engine. Overlaps and Conflicts
// always describe every agent, not only the one that changed, so the
// latest Result is the full picture.
type Result struct {
	Kind      ResultKind
	Time      time.Time
	Agent     Agent            // the agent this result is about; zero for engine-wide results
	Changes   []FileChange     // the agent's changes since its base (ResultUpdated)
	Modified  time.Time        // newest modification time of the agent's changed files (ResultUpdated); zero if none exist
	Overlaps  []OverlapRef     // every current overlap, sorted by file
	Conflicts []merge.Conflict // every known conflict, sorted by agent IDs
	Err       error            // ResultError only
}

// Side returns what a merge check needs from this snapshot.
func (s Snapshot) Side() merge.Side {
	return merge.Side{ID: s.Agent.ID, Name: s.Agent.Name, Dir: s.Agent.Worktree.Path, Head: s.Head, Tree: s.Tree}
}

// CheckFunc test-merges pairs of agents; merge.CheckPairs does the work by
// default.
type CheckFunc func(ctx context.Context, pairs []overlap.Pair, sides map[string]merge.Side) []merge.PairResult

// Engine watches every agent's worktree and turns file events into
// results: file event → per-worktree debounce → snapshot → overlap index →
// merge check for the pairs whose overlap changed → Result.
//
// It is event-driven: with no file events it runs no git command and does
// no work. Under .git it reacts only to a few files git writes: each
// worktree's HEAD (a branch switch), the base branch's ref and packed-refs
// (the base moved), and the worktrees folder (`git worktree add` and
// `remove`). Everything else there, including the objects Enodia writes
// itself, is ignored, so there is no feedback loop.
//
// Merge checks run one at a time on their own goroutine, so file events,
// worktree changes and results never wait for a check. Results never wait
// for the consumer either: see Results.
type Engine struct {
	git     *gitx.Git
	dir     string
	cfg     Config
	results chan Result
	out     *outbox

	quiet, maxWait, rediscover time.Duration

	// Hooks, replaced in tests.
	snapshot   func(ctx context.Context, a Agent) (Snapshot, error)
	checkPairs CheckFunc
	addWatch   func(w *fsnotify.Watcher, path string) error

	ran       atomic.Bool
	fsw       *fsnotify.Watcher
	commonDir string // the repository's shared .git folder
	wtDir     string // commonDir/worktrees
	baseFile  string // the file holding the base branch's ref; "" if the base is not a ref

	mu    sync.Mutex
	roots map[string]*agentLoop // worktree folder → its loop
	heads map[string]*agentLoop // worktree HEAD file → its loop

	fatalOnce sync.Once
	fatalErr  error
	stop      context.CancelFunc
}

// NewEngine returns an engine for the repository containing dir.
func NewEngine(g *gitx.Git, dir string, cfg Config) *Engine {
	e := &Engine{
		git:        g,
		dir:        dir,
		cfg:        cfg,
		results:    make(chan Result),
		out:        newOutbox(),
		quiet:      DefaultQuiet,
		maxWait:    DefaultMaxWait,
		rediscover: rediscoverDelay,
		roots:      map[string]*agentLoop{},
		heads:      map[string]*agentLoop{},
		addWatch:   func(w *fsnotify.Watcher, path string) error { return w.Add(path) },
	}
	e.snapshot = func(ctx context.Context, a Agent) (Snapshot, error) {
		return TakeSnapshot(ctx, e.git, a, e.cfg.BaseBranch())
	}
	e.checkPairs = func(ctx context.Context, pairs []overlap.Pair, sides map[string]merge.Side) []merge.PairResult {
		return merge.CheckPairs(ctx, e.git, pairs, sides)
	}
	return e
}

// WrapCheck wraps the engine's merge check, for example to observe or
// delay it in tests. Call it before Run.
func (e *Engine) WrapCheck(wrap func(CheckFunc) CheckFunc) { e.checkPairs = wrap(e.checkPairs) }

// Results delivers the engine's results; it is closed when Run returns.
// The engine never waits for the reader: if the reader falls behind, a
// newer result replaces a waiting one about the same thing (see outbox),
// so a slow reader sees fewer, newer results, ending with the latest state.
func (e *Engine) Results() <-chan Result { return e.results }

// Run watches until ctx is cancelled, then stops every goroutine it started
// and returns nil. It returns an error if watching cannot continue, such as
// when the operating system's file-watch limit is reached (the error wraps
// ErrWatchLimit and says how to raise the limit). Run may be called once.
func (e *Engine) Run(ctx context.Context) error {
	if !e.ran.CompareAndSwap(false, true) {
		return errors.New("watcher: Engine.Run called twice")
	}
	defer close(e.results)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.stop = cancel

	common, err := revParse(ctx, e.git, e.dir, "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	e.commonDir = filepath.Clean(common)
	e.wtDir = filepath.Join(e.commonDir, "worktrees")
	e.baseFile = e.baseRefFile(ctx)

	fsw, err := fsnotify.NewBufferedWatcher(1024)
	if err != nil {
		if isWatchLimit(err) {
			return watchLimitError("", err)
		}
		return err
	}
	e.fsw = fsw
	// Folders under .git are watched only for the few files listed in the
	// Engine comment; every other event in them is dropped.
	for _, dir := range e.gitDirs() {
		if err := e.watch(dir); err != nil {
			fsw.Close()
			return err
		}
	}

	c := &coordinator{
		e:          e,
		agents:     map[string]*agentLoop{},
		ix:         overlap.New(),
		snaps:      map[string]Snapshot{},
		conflicts:  map[[2]string]merge.Conflict{},
		checked:    map[[2]string]bool{},
		dirty:      map[[2]string]bool{},
		baseCommit: e.resolveBase(ctx),
		updates:    make(chan update),
		errs:       make(chan error),
		rediscover: make(chan struct{}, 1),
		base:       make(chan struct{}, 1),
		jobs:       make(chan *checkJob, 1),
		done:       make(chan checkDone),
	}
	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); e.pump(ctx, c) }()
	go func() { defer wg.Done(); c.run(ctx, &wg) }()
	go func() { defer wg.Done(); c.worker(ctx) }()
	go func() { defer wg.Done(); e.deliver(ctx) }()

	<-ctx.Done()
	fsw.Close() // ends the pump; later Adds fail with ErrClosed
	wg.Wait()
	return e.fatalErr
}

// gitDirs lists the folders under .git to watch: the shared .git folder
// (HEAD of the main worktree, packed-refs, the worktrees folder appearing),
// the worktrees folder, and the folder holding the base branch's ref.
// Never objects or refs/enodia.
func (e *Engine) gitDirs() []string {
	dirs := []string{e.commonDir, e.wtDir}
	if e.baseFile != "" {
		dirs = append(dirs, filepath.Dir(e.baseFile))
	}
	return dirs
}

// baseRefFile returns the file git keeps the base branch's ref in when it
// is not packed, or "" if the base is not a branch or remote-tracking ref.
func (e *Engine) baseRefFile(ctx context.Context) string {
	full, err := revParse(ctx, e.git, e.dir, "--symbolic-full-name", e.cfg.BaseBranch())
	if err != nil || !strings.HasPrefix(full, "refs/heads/") && !strings.HasPrefix(full, "refs/remotes/") {
		return ""
	}
	path, err := revParse(ctx, e.git, e.dir, "--path-format=absolute", "--git-path", full)
	if err != nil {
		return ""
	}
	return filepath.Clean(path)
}

// resolveBase returns the commit the base branch points at, or "".
func (e *Engine) resolveBase(ctx context.Context) string {
	commit, err := revParse(ctx, e.git, e.dir, "--verify", "--quiet", e.cfg.BaseBranch()+"^{commit}")
	if err != nil {
		return ""
	}
	return commit
}

// fatal stops the engine with err; Run returns the first such error.
func (e *Engine) fatal(err error) {
	e.fatalOnce.Do(func() {
		e.fatalErr = err
		e.stop()
	})
}

// watch adds one directory watch. A missing directory is not an error.
func (e *Engine) watch(dir string) error {
	err := e.addWatch(e.fsw, dir)
	switch {
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return nil
	case isWatchLimit(err):
		return watchLimitError(dir, err)
	default:
		return fmt.Errorf("watching %s: %w", dir, err)
	}
}

// emit queues a result; it never blocks.
func (e *Engine) emit(r Result) {
	r.Time = time.Now()
	e.out.put(r)
}

// deliver hands queued results to the reader of Results.
func (e *Engine) deliver(ctx context.Context) {
	for {
		r, ok := e.out.pop()
		if !ok {
			select {
			case <-e.out.notify:
				continue
			case <-ctx.Done():
				return
			}
		}
		select {
		case e.results <- r:
		case <-ctx.Done():
			return
		}
	}
}

// pump reads file events and hands each to the right agent loop. It never
// blocks on a loop and never runs git.
func (e *Engine) pump(ctx context.Context, c *coordinator) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-e.fsw.Events:
			if !ok {
				return
			}
			e.dispatch(ev, c)
		case err, ok := <-e.fsw.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				// Events were lost: re-check every agent and the base.
				e.mu.Lock()
				for _, l := range e.roots {
					l.push(".", false)
				}
				e.mu.Unlock()
				c.signal(c.base)
				c.signal(c.rediscover)
				continue
			}
			select { // the coordinator owns results; hand the error over
			case c.errs <- fmt.Errorf("file watcher: %w", err):
			case <-ctx.Done():
				return
			}
		}
	}
}

func (e *Engine) dispatch(ev fsnotify.Event, c *coordinator) {
	path := filepath.Clean(ev.Name)
	if within(e.commonDir, path) {
		e.dispatchGit(path, c)
		return
	}

	e.mu.Lock()
	var l *agentLoop
	for root, cand := range e.roots {
		if within(root, path) && (l == nil || len(root) > len(l.root)) {
			l = cand
		}
	}
	e.mu.Unlock()
	if l == nil {
		return
	}
	rel := relSlash(l.root, path)
	if hasGitComponent(rel) {
		return
	}
	l.push(rel, ev.Has(fsnotify.Create))
}

// dispatchGit handles an event under the shared .git folder. Only the
// files named in the Engine comment matter; everything else is dropped.
func (e *Engine) dispatchGit(path string, c *coordinator) {
	e.mu.Lock()
	l := e.heads[path]
	e.mu.Unlock()
	parent := filepath.Dir(path)
	switch {
	case l != nil:
		// A worktree's HEAD changed: a branch switch, or a commit or reset
		// on a detached HEAD. Re-snapshot it, and re-read the worktree
		// list, since its branch and so its name may have changed.
		l.push(".", false)
		c.signal(c.rediscover)
	case path == e.baseFile, path == filepath.Join(e.commonDir, "packed-refs"):
		c.signal(c.base)
	case path == filepath.Join(e.commonDir, "HEAD"):
		// The main worktree is not an agent but switched branch: it may
		// have become one.
		c.signal(c.rediscover)
	case parent == e.commonDir && filepath.Base(path) == "worktrees", parent == e.wtDir:
		c.signal(c.rediscover)
	}
}

// update is an agent loop's report to the coordinator.
type update struct {
	loop  *agentLoop
	snap  Snapshot
	delta map[string]bool // paths changed since the loop's previous snapshot; nil if unknown
	err   error
	gone  bool // the worktree folder no longer exists
}

// checkJob is one round of merge checks, with the inputs it used.
type checkJob struct {
	pairs []overlap.Pair
	keys  map[[2]string]bool
	sides map[string]merge.Side
}

type checkDone struct {
	job     *checkJob
	results []merge.PairResult
}

// coordinator owns all shared state and runs in one goroutine. It never
// runs a merge check itself: it hands them to the worker goroutine, one
// round at a time.
type coordinator struct {
	e          *Engine
	agents     map[string]*agentLoop // by agent ID
	ix         *overlap.Index
	snaps      map[string]Snapshot
	conflicts  map[[2]string]merge.Conflict
	checked    map[[2]string]bool // pairs whose result is current for their agents' work
	dirty      map[[2]string]bool // pairs waiting for a check
	inflight   *checkJob          // the round being checked, if any
	initial    map[string]bool    // agents from the first discovery still waiting for a first update
	snapped    bool               // every agent from the first discovery has had its first update
	ready      bool
	baseCommit string

	updates    chan update
	errs       chan error // from the pump
	rediscover chan struct{}
	base       chan struct{}
	jobs       chan *checkJob // to the worker; holds at most the one round in flight
	done       chan checkDone // from the worker
}

// signal wakes a debounced coordinator task without blocking.
func (c *coordinator) signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (c *coordinator) run(ctx context.Context, wg *sync.WaitGroup) {
	discoverTimer, baseTimer := stoppedTimer(), stoppedTimer()
	defer discoverTimer.Stop()
	defer baseTimer.Stop()
	c.discover(ctx, wg)
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.rediscover:
			discoverTimer.Reset(c.e.rediscover)
		case <-discoverTimer.C:
			c.discover(ctx, wg)
		case <-c.base:
			baseTimer.Reset(c.e.rediscover)
		case <-baseTimer.C:
			c.checkBase(ctx)
		case u := <-c.updates:
			c.handle(u)
		case d := <-c.done:
			c.applyChecks(ctx, d)
		case err := <-c.errs:
			c.engineError(err)
		}
	}
}

func stoppedTimer() *time.Timer {
	t := time.NewTimer(time.Hour)
	t.Stop()
	return t
}

// worker runs merge checks, one round at a time.
func (c *coordinator) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-c.jobs:
			results := c.e.checkPairs(ctx, job.pairs, job.sides)
			select {
			case c.done <- checkDone{job: job, results: results}:
			case <-ctx.Done():
				return
			}
		}
	}
}

// discover lists the worktrees, starts a loop for each new agent, renames
// agents whose display name changed, and removes agents that are gone.
func (c *coordinator) discover(ctx context.Context, wg *sync.WaitGroup) {
	first := c.initial == nil
	if first {
		c.initial = map[string]bool{}
		defer c.settled("")
	}
	wts, err := DiscoverWorktrees(ctx, c.e.git, c.e.dir)
	if err != nil {
		if ctx.Err() == nil {
			c.engineError(err)
		}
		return
	}
	// The worktrees folder, or the base ref's folder, may have just been
	// created; watching an already-watched folder is harmless.
	for _, dir := range c.e.gitDirs()[1:] {
		if err := c.e.watch(dir); err != nil {
			c.e.fatal(err)
			return
		}
	}
	seen := map[string]bool{}
	var renamed []Agent
	for _, a := range Agents(wts, c.e.cfg) {
		seen[a.ID] = true
		if l, ok := c.agents[a.ID]; ok {
			old := l.getAgent()
			l.setAgent(a)
			if old.Name != a.Name || old.Worktree.Branch != a.Worktree.Branch || old.Worktree.Detached != a.Worktree.Detached {
				renamed = append(renamed, a)
			}
			continue
		}
		lctx, cancel := context.WithCancel(ctx)
		l := &agentLoop{e: c.e, c: c, root: a.ID, agent: a, cancel: cancel,
			pending: map[string]bool{}, notify: make(chan struct{}, 1), watched: map[string]bool{}}
		c.agents[a.ID] = l
		if first {
			c.initial[a.ID] = true
		}
		c.e.mu.Lock()
		c.e.roots[l.root] = l
		c.e.mu.Unlock()
		wg.Add(1)
		go func() { defer wg.Done(); l.run(lctx) }()
	}
	for id := range c.agents {
		if !seen[id] {
			c.remove(id)
		}
	}
	// A new branch means a new name; tell the reader, with the work it
	// already knows about.
	for _, a := range renamed {
		if s, ok := c.snaps[a.ID]; ok {
			r := c.result(ResultUpdated, a)
			r.Changes, r.Modified = s.Changes, s.Modified
			c.e.emit(r)
		}
	}
}

// settled records that an agent from the first discovery has had its first
// update.
func (c *coordinator) settled(id string) {
	if c.snapped || c.initial == nil {
		return
	}
	delete(c.initial, id)
	if len(c.initial) == 0 {
		c.snapped = true
		c.maybeReady()
	}
}

// maybeReady sends ResultReady once, when every agent from the first
// discovery has had its first update and no merge check is waiting or
// running, so the conflicts it reports are complete. A reader that starts
// work on Ready, such as `enodia up` returning, never sees conflicts
// missing because their check had not finished yet.
func (c *coordinator) maybeReady() {
	if c.ready || !c.snapped || c.inflight != nil || len(c.dirty) > 0 {
		return
	}
	c.ready = true
	c.e.emit(c.result(ResultReady, Agent{}))
}

func (c *coordinator) remove(id string) {
	l := c.agents[id]
	l.cancel()
	others := c.sharedWith(id)
	delete(c.agents, id)
	c.e.mu.Lock()
	delete(c.e.roots, l.root)
	c.e.mu.Unlock()
	c.ix.Remove(id)
	delete(c.snaps, id)
	for other := range others {
		c.forget(pairKey(id, other))
	}
	c.refreshShared(keys(others)...)
	c.e.emit(c.result(ResultRemoved, l.getAgent()))
	c.settled(id)
}

// forget drops everything known about a pair that no longer shares files.
func (c *coordinator) forget(k [2]string) {
	delete(c.conflicts, k)
	delete(c.checked, k)
	delete(c.dirty, k)
}

// checkBase re-reads the base branch after its ref changed. If it moved,
// every agent's merge base may have moved: every agent is re-snapshotted,
// and every pair that shares files is re-checked once its agents'
// snapshots are in.
func (c *coordinator) checkBase(ctx context.Context) {
	commit := c.e.resolveBase(ctx)
	if commit == c.baseCommit || ctx.Err() != nil {
		return
	}
	c.baseCommit = commit
	clear(c.checked)
	for _, l := range c.agents {
		l.push(".", false)
	}
}

// handle folds one snapshot into the shared state, queues merge checks for
// the pairs whose overlap changed, and emits a result.
func (c *coordinator) handle(u update) {
	id := u.loop.root
	if c.agents[id] != u.loop {
		return // from a loop that has since been removed
	}
	defer c.settled(id)
	if u.gone {
		c.signal(c.rediscover)
		return
	}
	if u.err != nil {
		r := c.result(ResultError, u.loop.getAgent())
		r.Err = u.err
		c.e.emit(r)
		return
	}
	s := u.snap
	prev, had := c.snaps[id]
	if had && prev.Tree == s.Tree && prev.Head == s.Head && prev.MergeBase == s.MergeBase {
		// Nothing changed (for example, an ignored file was touched), but
		// after a base move its pairs still need their check.
		for other := range c.sharedWith(id) {
			if k := pairKey(id, other); !c.checked[k] {
				c.needCheck(k)
			}
		}
		c.kick()
		return
	}
	headMoved := had && (prev.Head != s.Head || prev.MergeBase != s.MergeBase)
	if headMoved {
		c.signal(c.rediscover) // the branch, and so the display name, may have changed
	}

	before := c.sharedWith(id)
	c.ix.Update(id, s.Paths())
	c.snaps[id] = s
	after := c.sharedWith(id)
	for other := range before {
		if _, still := after[other]; !still {
			c.forget(pairKey(id, other))
		}
	}
	c.refreshShared(append(append(keys(before), keys(after)...), id)...)

	// A pair needs a new merge check only if its shared files changed on
	// this side, its set of shared files changed, the merge base moved, or
	// its last result is not current.
	for other, files := range after {
		k := pairKey(id, other)
		if had && !headMoved && c.checked[k] && sameStrings(files, before[other]) && u.delta != nil && !anyIn(files, u.delta) {
			continue
		}
		c.needCheck(k)
	}
	c.kick()

	r := c.result(ResultUpdated, s.Agent)
	r.Changes, r.Modified = s.Changes, s.Modified
	c.e.emit(r)
}

// needCheck queues a pair for checking, unless the round in flight is
// already checking it with its agents' current work.
func (c *coordinator) needCheck(k [2]string) {
	if j := c.inflight; j != nil && j.keys[k] && !c.sidesChanged(j, k) {
		return
	}
	c.checked[k] = false
	c.dirty[k] = true
}

// kick hands the waiting pairs to the worker as one round, unless a round
// is already in flight; applyChecks kicks again when it finishes.
func (c *coordinator) kick() {
	if c.inflight != nil || len(c.dirty) == 0 {
		return
	}
	job := &checkJob{keys: map[[2]string]bool{}, sides: map[string]merge.Side{}}
	for _, p := range c.ix.Pairs() {
		k := pairKey(p.A, p.B)
		if !c.dirty[k] {
			continue
		}
		job.pairs = append(job.pairs, p)
		job.keys[k] = true
		job.sides[p.A] = c.snaps[p.A].Side()
		job.sides[p.B] = c.snaps[p.B].Side()
	}
	clear(c.dirty) // pairs that no longer share files are dropped
	if len(job.pairs) == 0 {
		return
	}
	c.inflight = job
	c.jobs <- job // never blocks: the worker has taken any earlier round
}

// sidesChanged reports whether either agent's work changed since job read it.
func (c *coordinator) sidesChanged(job *checkJob, k [2]string) bool {
	for _, id := range k {
		cur, ok := c.snaps[id]
		used, ok2 := job.sides[id]
		if !ok || !ok2 || cur.Tree != used.Tree || cur.Head != used.Head {
			return true
		}
	}
	return false
}

// applyChecks folds a finished round into the shared state. A result is
// dropped if its pair no longer shares files, and the pair is checked
// again if either agent's work changed while the round ran.
func (c *coordinator) applyChecks(ctx context.Context, d checkDone) {
	c.inflight = nil
	if ctx.Err() != nil {
		return
	}
	overlapping := map[[2]string]bool{}
	for _, p := range c.ix.Pairs() {
		overlapping[pairKey(p.A, p.B)] = true
	}
	var errs []error
	for _, r := range d.results {
		k := pairKey(r.A.ID, r.B.ID)
		switch {
		case !overlapping[k]:
		case c.sidesChanged(d.job, k):
			c.needCheck(k)
		case r.Err != nil:
			errs = append(errs, r.Err) // retried when either agent's work next changes
		default:
			c.checked[k] = true
			if conflict, ok := r.Conflict(); ok {
				c.conflicts[k] = conflict
			} else {
				delete(c.conflicts, k)
			}
		}
	}
	c.e.emit(c.result(ResultChecked, Agent{}))
	if err := errors.Join(errs...); err != nil {
		c.engineError(err)
	}
	c.kick()
	c.maybeReady()
}

// refreshShared tells each agent's loop whether it shares files with
// another agent, so the loop knows whether to work out which files
// changed between its snapshots.
func (c *coordinator) refreshShared(ids ...string) {
	shared := map[string]bool{}
	for _, p := range c.ix.Pairs() {
		shared[p.A], shared[p.B] = true, true
	}
	for _, id := range ids {
		if l, ok := c.agents[id]; ok {
			l.shared.Store(shared[id])
		}
	}
}

// sharedWith maps each agent that shares files with id to those files.
func (c *coordinator) sharedWith(id string) map[string][]string {
	out := map[string][]string{}
	for _, p := range c.ix.Pairs() {
		switch id {
		case p.A:
			out[p.B] = p.Files
		case p.B:
			out[p.A] = p.Files
		}
	}
	return out
}

func (c *coordinator) engineError(err error) {
	r := c.result(ResultError, Agent{})
	r.Err = err
	c.e.emit(r)
}

// result builds a Result with the current overlaps and conflicts, using
// each agent's current display name.
func (c *coordinator) result(kind ResultKind, a Agent) Result {
	ref := func(id string) merge.AgentRef {
		if l, ok := c.agents[id]; ok {
			return merge.AgentRef{ID: id, Name: l.getAgent().Name}
		}
		return merge.AgentRef{ID: id, Name: id}
	}
	r := Result{Kind: kind, Agent: a}
	for _, o := range c.ix.Overlaps() {
		or := OverlapRef{File: o.File}
		for _, id := range o.Agents {
			or.Agents = append(or.Agents, ref(id))
		}
		r.Overlaps = append(r.Overlaps, or)
	}
	ks := make([][2]string, 0, len(c.conflicts))
	for k := range c.conflicts {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return ks[i][0]+"\x00"+ks[i][1] < ks[j][0]+"\x00"+ks[j][1] })
	for _, k := range ks {
		cf := c.conflicts[k]
		cf.A, cf.B = ref(k[0]), ref(k[1])
		r.Conflicts = append(r.Conflicts, cf)
	}
	return r
}

// agentLoop watches one worktree. Its goroutine owns the debouncer and the
// watch list and runs at most one snapshot at a time.
type agentLoop struct {
	e      *Engine
	c      *coordinator
	root   string // worktree folder; also the agent ID
	cancel context.CancelFunc

	mu      sync.Mutex
	agent   Agent
	pending map[string]bool // paths (relative, slash-separated) touched since the last snapshot
	created []string        // created paths that may be new folders to watch
	notify  chan struct{}

	shared atomic.Bool // the agent shares files with another; set by the coordinator

	// Owned by the loop goroutine.
	watched  map[string]bool
	head     string // this worktree's HEAD file, once registered
	lastTree string // tree of the last successful snapshot
}

func (l *agentLoop) getAgent() Agent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.agent
}

func (l *agentLoop) setAgent(a Agent) {
	l.mu.Lock()
	l.agent = a
	l.mu.Unlock()
}

// push records a touched path; it never blocks.
func (l *agentLoop) push(rel string, created bool) {
	l.mu.Lock()
	l.pending[rel] = true
	if created {
		l.created = append(l.created, rel)
	}
	l.mu.Unlock()
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

func (l *agentLoop) take() (pending map[string]bool, created []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pending, created = l.pending, l.created
	l.pending, l.created = map[string]bool{}, nil
	return pending, created
}

func (l *agentLoop) run(ctx context.Context) {
	defer l.unwatchAll()
	for _, watch := range []func(context.Context) error{
		func(ctx context.Context) error { return l.watchTree(ctx, l.root) },
		l.watchHead,
	} {
		if err := watch(ctx); err != nil {
			l.fail(ctx, err)
			if isFatal(err) {
				return
			}
		}
	}
	d := newDebouncer(l.e.quiet, l.e.maxWait)
	defer d.Stop()
	l.process(ctx, nil) // first snapshot, straight away

	var pending map[string]bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.notify:
			p, created := l.take()
			if pending == nil {
				pending = p
			} else {
				for k := range p {
					pending[k] = true
				}
			}
			for _, rel := range created {
				dir := filepath.Join(l.root, filepath.FromSlash(rel))
				if info, err := os.Lstat(dir); err == nil && info.IsDir() {
					if err := l.watchTree(ctx, dir); err != nil {
						l.fail(ctx, err)
						if isFatal(err) {
							return
						}
					}
				}
			}
			d.Event(time.Now())
		case <-d.C():
			d.Fired()
			p := pending
			pending = nil
			l.process(ctx, p)
		}
	}
}

// process takes a snapshot if any touched path matters. A nil set means
// "snapshot unconditionally".
func (l *agentLoop) process(ctx context.Context, touched map[string]bool) {
	if _, err := os.Stat(l.root); err != nil {
		l.send(ctx, update{loop: l, gone: true})
		return
	}
	if touched != nil && !touched["."] {
		rels := make([]string, 0, len(touched))
		for r := range touched {
			rels = append(rels, r)
		}
		ignored, err := ignoredPaths(ctx, l.e.git, l.root, rels)
		if err == nil && len(ignored) == len(rels) {
			return // only ignored files changed
		}
	}
	snap, err := l.e.snapshot(ctx, l.getAgent())
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		if _, serr := os.Stat(l.root); serr != nil {
			l.send(ctx, update{loop: l, gone: true})
			return
		}
		l.send(ctx, update{loop: l, err: err})
		return
	}
	// Which files changed since the last snapshot decides which merge
	// checks are needed, so work it out only if the agent shares files.
	var delta map[string]bool
	if l.shared.Load() && l.lastTree != "" && l.lastTree != snap.Tree {
		delta = treeDelta(ctx, l.e.git, l.root, l.lastTree, snap.Tree)
	}
	l.lastTree = snap.Tree
	l.send(ctx, update{loop: l, snap: snap, delta: delta})
}

// treeDelta returns the paths that differ between two trees, or nil if git
// cannot tell (then every pair is re-checked).
func treeDelta(ctx context.Context, g *gitx.Git, dir, a, b string) map[string]bool {
	out, err := g.RunWith(ctx, dir, gitx.Opts{Timeout: SnapshotTimeout},
		"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-relative", a, b)
	if err != nil {
		return nil
	}
	delta := map[string]bool{}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			delta[string(p)] = true
		}
	}
	return delta
}

// watchHead registers this worktree's HEAD file, so a branch switch
// triggers a snapshot even when no working file changes. A linked
// worktree's HEAD lives in its own folder under .git/worktrees, which is
// watched for that one file.
func (l *agentLoop) watchHead(ctx context.Context) error {
	head, err := revParse(ctx, l.e.git, l.root, "--path-format=absolute", "--git-path", "HEAD")
	if err != nil {
		return nil // the worktree may be going away; the snapshot will say
	}
	head = filepath.Clean(head)
	if !within(l.e.commonDir, head) {
		return nil
	}
	if dir := filepath.Dir(head); dir != l.e.commonDir {
		if err := l.add(dir); err != nil {
			return err
		}
	}
	l.e.mu.Lock()
	l.e.heads[head] = l
	l.e.mu.Unlock()
	l.head = head
	return nil
}

func (l *agentLoop) send(ctx context.Context, u update) {
	select {
	case l.c.updates <- u:
	case <-ctx.Done():
	}
}

// fail reports err: fatal errors stop the engine, others become results.
func (l *agentLoop) fail(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	if isFatal(err) {
		l.e.fatal(err)
		return
	}
	l.send(ctx, update{loop: l, err: err})
}

// watchTree watches dir and every folder below it, skipping .git, nested
// repositories and folders git ignores. Folders are checked level by level
// so each level needs one check-ignore call.
func (l *agentLoop) watchTree(ctx context.Context, dir string) error {
	if dir != l.root {
		rel := relSlash(l.root, dir)
		if hasGitComponent(rel) || isNestedRepo(dir) {
			return nil
		}
		ignored, err := ignoredPaths(ctx, l.e.git, l.root, []string{rel})
		if err != nil {
			return err
		}
		if ignored[rel] {
			return nil
		}
	}
	if err := l.add(dir); err != nil {
		return err
	}
	level := []string{dir}
	for len(level) > 0 {
		var children, rels []string
		for _, d := range level {
			entries, err := os.ReadDir(d)
			if err != nil {
				continue // removed meanwhile
			}
			for _, en := range entries {
				// DirEntry.IsDir is false for symlinks, so links are not followed.
				if !en.IsDir() || en.Name() == ".git" {
					continue
				}
				child := filepath.Join(d, en.Name())
				if isNestedRepo(child) {
					continue
				}
				children = append(children, child)
				rels = append(rels, relSlash(l.root, child))
			}
		}
		if len(children) == 0 {
			break
		}
		ignored, err := ignoredPaths(ctx, l.e.git, l.root, rels)
		if err != nil {
			return err
		}
		level = level[:0]
		for i, child := range children {
			if ignored[rels[i]] {
				continue
			}
			if err := l.add(child); err != nil {
				return err
			}
			level = append(level, child)
		}
	}
	return nil
}

func (l *agentLoop) add(dir string) error {
	if l.watched[dir] {
		return nil
	}
	if err := l.e.watch(dir); err != nil {
		return err
	}
	l.watched[dir] = true
	return nil
}

func (l *agentLoop) unwatchAll() {
	if l.head != "" {
		l.e.mu.Lock()
		if l.e.heads[l.head] == l {
			delete(l.e.heads, l.head)
		}
		l.e.mu.Unlock()
	}
	for dir := range l.watched {
		_ = l.e.fsw.Remove(dir) // fails harmlessly if the folder is gone or the watcher closed
	}
}

func isFatal(err error) bool { return errors.Is(err, ErrWatchLimit) }

// isNestedRepo reports whether dir holds its own repository or worktree.
func isNestedRepo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// within reports whether path is dir or inside it.
func within(dir, path string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

func relSlash(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

func hasGitComponent(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if part == ".git" {
			return true
		}
	}
	return false
}

func pairKey(a, b string) [2]string {
	if b < a {
		a, b = b, a
	}
	return [2]string{a, b}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func anyIn(files []string, set map[string]bool) bool {
	for _, f := range files {
		if set[f] {
			return true
		}
	}
	return false
}

func keys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
