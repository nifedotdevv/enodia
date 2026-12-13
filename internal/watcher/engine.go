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

// rediscoverDelay debounces worktree list changes: `git worktree add`
// writes several files before the new worktree is usable.
const rediscoverDelay = 300 * time.Millisecond

// ResultKind says what a Result reports.
type ResultKind string

const (
	// ResultUpdated: an agent's work was seen for the first time or changed.
	ResultUpdated ResultKind = "updated"
	// ResultRemoved: an agent's worktree went away.
	ResultRemoved ResultKind = "removed"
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
	Agent     Agent            // the agent this result is about; zero for engine-wide errors
	Changes   []FileChange     // the agent's changes since its base (ResultUpdated)
	Overlaps  []OverlapRef     // every current overlap, sorted by file
	Conflicts []merge.Conflict // every known conflict, sorted by agent IDs
	Err       error            // ResultError only
}

// Side returns what a merge check needs from this snapshot.
func (s Snapshot) Side() merge.Side {
	return merge.Side{ID: s.Agent.ID, Name: s.Agent.Name, Dir: s.Agent.Worktree.Path, Head: s.Head, Tree: s.Tree}
}

// Engine watches every agent's worktree and turns file events into
// results: file event → per-worktree debounce → snapshot → overlap index →
// merge check for the pairs whose overlap changed → Result.
//
// It is event-driven: with no file events it runs no git command and does
// no work. It never reacts to anything under .git (snapshots write objects
// there, so reacting would loop forever), except that it watches the
// repository's worktrees folder to notice `git worktree add` and `remove`.
type Engine struct {
	git     *gitx.Git
	dir     string
	cfg     Config
	results chan Result

	quiet, maxWait, rediscover time.Duration

	// Hooks, replaced in tests.
	snapshot   func(ctx context.Context, a Agent) (Snapshot, error)
	checkPairs func(ctx context.Context, pairs []overlap.Pair, sides map[string]merge.Side) []merge.PairResult
	addWatch   func(w *fsnotify.Watcher, path string) error

	ran       atomic.Bool
	fsw       *fsnotify.Watcher
	commonDir string // the repository's shared .git folder
	wtDir     string // commonDir/worktrees

	mu    sync.Mutex
	roots map[string]*agentLoop // worktree folder → its loop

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
		results:    make(chan Result, 64),
		quiet:      DefaultQuiet,
		maxWait:    DefaultMaxWait,
		rediscover: rediscoverDelay,
		roots:      map[string]*agentLoop{},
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

// Results delivers the engine's results. The caller must keep reading it
// while the engine runs; it is closed when Run returns.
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

	fsw, err := fsnotify.NewBufferedWatcher(1024)
	if err != nil {
		if isWatchLimit(err) {
			return watchLimitError("", err)
		}
		return err
	}
	e.fsw = fsw
	// The shared .git folder is watched only to see the worktrees folder
	// appear or vanish; every other event in it is dropped.
	for _, dir := range []string{e.commonDir, e.wtDir} {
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
		updates:    make(chan update),
		errs:       make(chan error),
		rediscover: make(chan struct{}, 1),
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); e.pump(ctx, c) }()
	go func() { defer wg.Done(); c.run(ctx, &wg) }()

	<-ctx.Done()
	fsw.Close() // ends the pump; later Adds fail with ErrClosed
	wg.Wait()
	return e.fatalErr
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

func (e *Engine) emit(ctx context.Context, r Result) {
	r.Time = time.Now()
	select {
	case e.results <- r:
	case <-ctx.Done():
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
				// Events were lost: re-check every agent.
				e.mu.Lock()
				for _, l := range e.roots {
					l.push(".", false)
				}
				e.mu.Unlock()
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
	parent := filepath.Dir(path)
	switch {
	case parent == e.commonDir:
		if filepath.Base(path) == "worktrees" {
			c.signalRediscover()
		}
		return
	case parent == e.wtDir:
		c.signalRediscover()
		return
	case within(e.commonDir, path):
		return // never react to anything else under .git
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

// update is an agent loop's report to the coordinator.
type update struct {
	loop *agentLoop
	snap Snapshot
	err  error
	gone bool // the worktree folder no longer exists
}

// coordinator owns all shared state. It runs in one goroutine, so merge
// checks run one at a time across the whole engine.
type coordinator struct {
	e          *Engine
	agents     map[string]*agentLoop // by agent ID
	ix         *overlap.Index
	snaps      map[string]Snapshot
	conflicts  map[[2]string]merge.Conflict
	checked    map[[2]string]bool // pairs checked since their overlap last changed
	updates    chan update
	errs       chan error // from the pump
	rediscover chan struct{}
}

func (c *coordinator) signalRediscover() {
	select {
	case c.rediscover <- struct{}{}:
	default:
	}
}

func (c *coordinator) run(ctx context.Context, wg *sync.WaitGroup) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	c.discover(ctx, wg)
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.rediscover:
			timer.Reset(c.e.rediscover)
		case <-timer.C:
			c.discover(ctx, wg)
		case u := <-c.updates:
			c.handle(ctx, u)
		case err := <-c.errs:
			c.engineError(ctx, err)
		}
	}
}

// discover lists the worktrees, starts a loop for each new agent, renames
// agents whose display name changed, and removes agents that are gone.
func (c *coordinator) discover(ctx context.Context, wg *sync.WaitGroup) {
	wts, err := DiscoverWorktrees(ctx, c.e.git, c.e.dir)
	if err != nil {
		if ctx.Err() == nil {
			c.engineError(ctx, err)
		}
		return
	}
	// The worktrees folder may have just been created.
	if err := c.e.watch(c.e.wtDir); err != nil {
		c.e.fatal(err)
		return
	}
	seen := map[string]bool{}
	for _, a := range Agents(wts, c.e.cfg) {
		seen[a.ID] = true
		if l, ok := c.agents[a.ID]; ok {
			l.setAgent(a)
			continue
		}
		lctx, cancel := context.WithCancel(ctx)
		l := &agentLoop{e: c.e, c: c, root: a.ID, agent: a, cancel: cancel,
			pending: map[string]bool{}, notify: make(chan struct{}, 1), watched: map[string]bool{}}
		c.agents[a.ID] = l
		c.e.mu.Lock()
		c.e.roots[l.root] = l
		c.e.mu.Unlock()
		wg.Add(1)
		go func() { defer wg.Done(); l.run(lctx) }()
	}
	for id := range c.agents {
		if !seen[id] {
			c.remove(ctx, id)
		}
	}
}

func (c *coordinator) remove(ctx context.Context, id string) {
	l := c.agents[id]
	l.cancel()
	delete(c.agents, id)
	c.e.mu.Lock()
	delete(c.e.roots, l.root)
	c.e.mu.Unlock()
	c.ix.Remove(id)
	delete(c.snaps, id)
	for k := range c.conflicts {
		if k[0] == id || k[1] == id {
			delete(c.conflicts, k)
		}
	}
	for k := range c.checked {
		if k[0] == id || k[1] == id {
			delete(c.checked, k)
		}
	}
	c.e.emit(ctx, c.result(ResultRemoved, l.getAgent()))
}

// handle folds one snapshot into the shared state, merge-checks the pairs
// whose overlap changed, and emits a result.
func (c *coordinator) handle(ctx context.Context, u update) {
	id := u.loop.root
	if c.agents[id] != u.loop {
		return // from a loop that has since been removed
	}
	if u.gone {
		c.signalRediscover()
		return
	}
	if u.err != nil {
		r := c.result(ResultError, u.loop.getAgent())
		r.Err = u.err
		c.e.emit(ctx, r)
		return
	}
	s := u.snap
	prev, had := c.snaps[id]
	if had && prev.Tree == s.Tree && prev.Head == s.Head && prev.MergeBase == s.MergeBase {
		return // nothing changed (for example, an ignored file was touched)
	}
	headMoved := had && (prev.Head != s.Head || prev.MergeBase != s.MergeBase)
	if headMoved {
		c.signalRediscover() // the branch, and so the display name, may have changed
	}

	before := c.sharedWith(id)
	c.ix.Update(id, s.Paths())
	c.snaps[id] = s
	after := c.sharedWith(id)
	for other := range before {
		if _, still := after[other]; !still {
			k := pairKey(id, other)
			delete(c.conflicts, k)
			delete(c.checked, k)
		}
	}

	// Files whose content changed since the last snapshot. A pair needs a
	// new merge check only if its shared files changed on this side, its
	// set of shared files changed, the merge base moved, or it was never
	// checked.
	var delta map[string]bool
	if had && !headMoved && len(after) > 0 {
		delta = c.treeDelta(ctx, prev, s)
	}
	var pairs []overlap.Pair
	for other, files := range after {
		k := pairKey(id, other)
		if had && !headMoved && c.checked[k] && sameStrings(files, before[other]) && delta != nil && !anyIn(files, delta) {
			continue
		}
		pairs = append(pairs, overlap.Pair{A: k[0], B: k[1], Files: files})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].A+"\x00"+pairs[i].B < pairs[j].A+"\x00"+pairs[j].B })

	var errs []error
	if len(pairs) > 0 {
		sides := map[string]merge.Side{}
		for sid, snap := range c.snaps {
			sides[sid] = snap.Side()
		}
		for _, r := range c.e.checkPairs(ctx, pairs, sides) {
			k := pairKey(r.A.ID, r.B.ID)
			if r.Err != nil {
				errs = append(errs, r.Err)
				continue
			}
			c.checked[k] = true
			if conflict, ok := r.Conflict(); ok {
				c.conflicts[k] = conflict
			} else {
				delete(c.conflicts, k)
			}
		}
	}

	r := c.result(ResultUpdated, s.Agent)
	r.Changes = s.Changes
	c.e.emit(ctx, r)
	if err := errors.Join(errs...); err != nil && ctx.Err() == nil {
		er := c.result(ResultError, s.Agent)
		er.Err = err
		c.e.emit(ctx, er)
	}
}

// treeDelta returns the paths that differ between two snapshots, or nil
// if git cannot tell (then every pair is re-checked).
func (c *coordinator) treeDelta(ctx context.Context, prev, cur Snapshot) map[string]bool {
	out, err := c.e.git.RunWith(ctx, cur.Agent.Worktree.Path, gitx.Opts{Timeout: SnapshotTimeout},
		"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-relative", prev.Tree, cur.Tree)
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

func (c *coordinator) engineError(ctx context.Context, err error) {
	r := c.result(ResultError, Agent{})
	r.Err = err
	c.e.emit(ctx, r)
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
	keys := make([][2]string, 0, len(c.conflicts))
	for k := range c.conflicts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+"\x00"+keys[i][1] < keys[j][0]+"\x00"+keys[j][1] })
	for _, k := range keys {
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

	watched map[string]bool // owned by the loop goroutine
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
	if err := l.watchTree(ctx, l.root); err != nil {
		l.fail(ctx, err)
		if isFatal(err) {
			return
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
	}
	l.send(ctx, update{loop: l, snap: snap, err: err})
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
