package claims

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"time"
)

// Kinds of claim.
const (
	// FirstChange: the agent was the first to change the file, or the
	// claim passed to it when the agent before let go.
	FirstChange = "first_change"
	// Explicit: the agent asked for the file.
	Explicit = "explicit"
)

// Event operations.
const (
	OpClaim   = "claim"
	OpRelease = "release"
)

// Agent names an agent in a claim. ID, the worktree's path, is the key;
// Name and Branch are as they were when the event happened.
type Agent struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Branch string `json:"branch,omitempty"`
}

// Claim says an agent owns a file.
type Claim struct {
	Path  string    `json:"path"` // slash-separated, relative to the worktree's root
	Agent Agent     `json:"agent"`
	Kind  string    `json:"kind"`  // FirstChange or Explicit
	Since time.Time `json:"since"` // when this claim was made
}

// Event is one change to the claims, as the log records it.
type Event struct {
	ID    string    `json:"id"` // unique, so two logs can be merged later
	Op    string    `json:"op"` // OpClaim or OpRelease
	Path  string    `json:"path"`
	Agent Agent     `json:"agent"`
	Kind  string    `json:"kind"`
	Time  time.Time `json:"time"`
}

// apply folds e into claims and reports whether it changed them. A claim
// on a file another agent holds, or a release of a claim the agent does
// not hold, changes nothing. A claim by the holder with another kind
// replaces the holder's claim.
func apply(claims map[string]Claim, e Event) bool {
	cur, held := claims[e.Path]
	switch e.Op {
	case OpClaim:
		if held && (cur.Agent.ID != e.Agent.ID || cur.Kind == e.Kind) {
			return false
		}
		claims[e.Path] = Claim{Path: e.Path, Agent: e.Agent, Kind: e.Kind, Since: e.Time}
		return true
	case OpRelease:
		if !held || cur.Agent.ID != e.Agent.ID {
			return false
		}
		delete(claims, e.Path)
		return true
	}
	return false
}

// Results of an explicit claim or release, one per path.
const (
	Claimed     = "claimed"      // the agent holds an explicit claim now
	Already     = "already"      // the agent already held an explicit claim
	Taken       = "taken"        // another agent holds the file
	Released    = "released"     // the agent's explicit claim is gone
	NotClaimed  = "not_claimed"  // the agent held no claim on the file
	WhileChange = "while_change" // a first-change claim lasts while the agent changes the file; it cannot be released
)

// Outcome is the result of claiming or releasing one path.
type Outcome struct {
	Path   string
	Result string // Claimed, Already, Taken, Released, NotClaimed or WhileChange
	Claim  *Claim // the claim on the path afterwards, if any
}

// Tracker keeps the live claims and applies the claim rules as agents'
// changes, removals and explicit requests come in. Every change is also
// kept as a pending Event until the log has it. A Tracker is not safe
// for concurrent use.
type Tracker struct {
	claims  map[string]Claim
	changes map[string]map[string]time.Time // agent ID → path → when the tracker first saw the agent change it
	agents  map[string]Agent                // latest name and branch of every agent with reported changes
	ready   bool                            // every agent present at start has reported
	pending []Event

	// NewID returns a unique event ID; random if nil. For tests.
	NewID func() string
}

// NewTracker returns a tracker with no claims.
func NewTracker() *Tracker {
	return &Tracker{claims: map[string]Claim{}, changes: map[string]map[string]time.Time{}, agents: map[string]Agent{}}
}

// Load replaces the claims with ones read from the log, as at start.
func (t *Tracker) Load(claims []Claim) {
	t.claims = make(map[string]Claim, len(claims))
	for _, c := range claims {
		t.claims[c.Path] = c
	}
}

// Changed records every file agent a is changing now (paths is the whole
// set, not a delta). Each first-change claim of a's on a file it no
// longer changes passes on, and each unclaimed file it changes goes to
// the agent that has been changing it longest.
func (t *Tracker) Changed(a Agent, paths []string, now time.Time) {
	t.agents[a.ID] = a
	prev := t.changes[a.ID]
	next := make(map[string]time.Time, len(paths))
	for _, p := range paths {
		if since, ok := prev[p]; ok {
			next[p] = since
		} else {
			next[p] = now
		}
	}
	t.changes[a.ID] = next
	for _, c := range t.sorted() {
		if c.Agent.ID == a.ID && c.Kind == FirstChange {
			if _, still := next[c.Path]; !still {
				t.letGo(c, now)
			}
		}
	}
	for _, p := range sortedKeys(next) {
		if _, held := t.claims[p]; !held {
			t.passOn(p, now)
		}
	}
}

// Removed lets go of every claim of an agent that has gone.
func (t *Tracker) Removed(id string, now time.Time) {
	delete(t.changes, id)
	delete(t.agents, id)
	for _, c := range t.sorted() {
		if c.Agent.ID == id {
			t.letGo(c, now)
		}
	}
}

// Ready says every agent present at start has reported: claims loaded
// from the log for an agent not in live have no agent any more and go.
func (t *Tracker) Ready(live map[string]bool, now time.Time) {
	t.ready = true
	t.reconcile(live, now)
}

// reconcile makes the claims agree with what the tracker knows: once
// ready, no claim belongs to an agent missing from live; no first-change
// claim belongs to an agent that has reported and no longer changes the
// file; and every file an agent changes is claimed if any agent can have
// it.
func (t *Tracker) reconcile(live map[string]bool, now time.Time) {
	for _, c := range t.sorted() {
		gone := t.ready && !live[c.Agent.ID]
		paths, reported := t.changes[c.Agent.ID]
		_, changing := paths[c.Path]
		if gone || c.Kind == FirstChange && reported && !changing {
			t.letGo(c, now)
		}
	}
	for _, id := range sortedKeys(t.changes) {
		for _, p := range sortedKeys(t.changes[id]) {
			if _, held := t.claims[p]; !held {
				t.passOn(p, now)
			}
		}
	}
}

// Claim makes explicit claims for a. A file another agent holds stays
// theirs.
func (t *Tracker) Claim(a Agent, paths []string, now time.Time) []Outcome {
	out := make([]Outcome, 0, len(paths))
	for _, p := range paths {
		o := Outcome{Path: p}
		cur, held := t.claims[p]
		switch {
		case held && cur.Agent.ID != a.ID:
			o.Result = Taken
		case held && cur.Kind == Explicit:
			o.Result = Already
		default:
			t.emit(Event{Op: OpClaim, Path: p, Agent: a, Kind: Explicit, Time: now})
			o.Result = Claimed
		}
		o.Claim = t.on(p)
		out = append(out, o)
	}
	return out
}

// Release lets go of a's explicit claims. Each released file passes to
// the agent that has been changing it longest, which may be a itself.
func (t *Tracker) Release(a Agent, paths []string, now time.Time) []Outcome {
	out := make([]Outcome, 0, len(paths))
	for _, p := range paths {
		o := Outcome{Path: p}
		cur, held := t.claims[p]
		switch {
		case !held || cur.Agent.ID != a.ID:
			o.Result = NotClaimed
		case cur.Kind == FirstChange:
			o.Result = WhileChange
		default:
			t.letGo(cur, now)
			o.Result = Released
		}
		o.Claim = t.on(p)
		out = append(out, o)
	}
	return out
}

// letGo releases c and passes its file on.
func (t *Tracker) letGo(c Claim, now time.Time) {
	t.emit(Event{Op: OpRelease, Path: c.Path, Agent: c.Agent, Kind: c.Kind, Time: now})
	t.passOn(c.Path, now)
}

// passOn gives an unclaimed file to the agent that has been changing it
// longest (ties: by name, then ID), if any agent is.
func (t *Tracker) passOn(path string, now time.Time) {
	var next Agent
	var since time.Time
	found := false
	for id, paths := range t.changes {
		at, ok := paths[path]
		if !ok {
			continue
		}
		a := t.agents[id]
		if !found || at.Before(since) || at.Equal(since) && (a.Name < next.Name || a.Name == next.Name && a.ID < next.ID) {
			next, since, found = a, at, true
		}
	}
	if found {
		t.emit(Event{Op: OpClaim, Path: path, Agent: next, Kind: FirstChange, Time: now})
	}
}

// emit applies e and keeps it for the log if it changed anything.
func (t *Tracker) emit(e Event) {
	if !apply(t.claims, e) {
		return
	}
	if t.NewID != nil {
		e.ID = t.NewID()
	} else {
		e.ID = randomID()
	}
	t.pending = append(t.pending, e)
}

// Rebase is for when another writer moved the log: the claims become
// theirs, the events not yet in the log (batch, the ones a failed write
// carried, then any newer) are applied again on top, and the claims are
// made to agree with what the tracker knows. Events that no longer
// change anything are dropped.
func (t *Tracker) Rebase(theirs []Claim, batch []Event, live map[string]bool, now time.Time) {
	t.Load(theirs)
	events := append(append([]Event{}, batch...), t.pending...)
	t.pending = nil
	for _, e := range events {
		if apply(t.claims, e) {
			t.pending = append(t.pending, e)
		}
	}
	t.reconcile(live, now)
}

// Take returns the pending events and forgets them; Requeue puts them
// back if the log could not take them.
func (t *Tracker) Take() []Event {
	p := t.pending
	t.pending = nil
	return p
}

// Requeue puts events back in front of the pending ones.
func (t *Tracker) Requeue(events []Event) {
	t.pending = append(append([]Event{}, events...), t.pending...)
}

// Pending reports how many events the log does not have yet.
func (t *Tracker) Pending() int { return len(t.pending) }

// Claims returns every live claim, sorted by path.
func (t *Tracker) Claims() []Claim { return t.sorted() }

// On returns the claim on path, if any.
func (t *Tracker) On(path string) (Claim, bool) {
	c, ok := t.claims[path]
	return c, ok
}

func (t *Tracker) on(path string) *Claim {
	if c, ok := t.claims[path]; ok {
		return &c
	}
	return nil
}

func (t *Tracker) sorted() []Claim {
	out := make([]Claim, 0, len(t.claims))
	for _, c := range t.claims {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func randomID() string {
	b := make([]byte, 16)
	rand.Read(b) // never fails (crypto/rand panics instead)
	return hex.EncodeToString(b)
}
