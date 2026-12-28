package daemon

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nifedotdevv/enodia/internal/merge"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

const (
	// forgetAfter is how long a fact that is gone stays remembered as
	// told: a conflict that flickers while snapshots catch up is told
	// once, and one that comes back later is told again.
	forgetAfter = 30 * time.Second
	// rosterFiles is the most files a roster lists per agent.
	rosterFiles = 10
	// rosterAgents is the most agents a roster lists.
	rosterAgents = 10
	// refreshEvery is how often a stale re-check may ask the engine to
	// snapshot one agent now.
	refreshEvery = 250 * time.Millisecond
	// listenerIdle is how long a listener with no hook calls is kept.
	listenerIdle = 24 * time.Hour
)

// listenerKey names the context a warning lands in: a session's main
// thread (no agent ID) or one of its subagents.
type listenerKey struct {
	session, agent string
}

func (k listenerKey) String() string {
	agent := k.agent
	if agent == "" {
		agent = "main"
	}
	session := k.session
	if session == "" {
		session = "-"
	}
	return session + "/" + agent
}

// factKey names a fact, the same for every listener: its kind, the agent
// (for a conflict, both sides' IDs), and the file.
type factKey struct {
	kind, agent, file string
}

// listener is what the daemon remembers about one listener.
type listener struct {
	told map[factKey]bool
	// blockedOn: the blocking facts (conflicts, unread, add_add) an edit
	// of this listener's was blocked for; in once, a fact blocks one edit,
	// told before or not.
	blockedOn map[factKey]bool
	blocked   map[string]bool // files whose last edit was blocked: the next edit of one is a retry
	warned    map[string]bool // files warned about since the listener's last edit of them went ahead
	seen      time.Time
}

// memory is who has been told what, which facts exist, and the counters.
// The store guards it with its own lock.
type memory struct {
	listeners map[listenerKey]*listener
	present   map[factKey]bool      // every fact the stored state holds now
	goneAt    map[factKey]time.Time // facts gone from the state, and since when
	counters  map[string]*Counters  // by agent ID
	total     Counters
	refreshed map[string]time.Time // when each agent was last asked to snapshot now
	swept     time.Time
}

func newMemory() memory {
	return memory{listeners: map[listenerKey]*listener{}, present: map[factKey]bool{}, goneAt: map[factKey]time.Time{},
		counters: map[string]*Counters{}, refreshed: map[string]time.Time{}}
}

// listener returns k's state, creating it.
func (m *memory) listener(k listenerKey, now time.Time) *listener {
	l, ok := m.listeners[k]
	if !ok {
		l = &listener{told: map[factKey]bool{}, blockedOn: map[factKey]bool{}, blocked: map[string]bool{}, warned: map[string]bool{}}
		m.listeners[k] = l
	}
	l.seen = now
	return l
}

// told reports whether l has been told the fact and it has not been gone
// long enough to be forgotten.
func (m *memory) told(l *listener, k factKey, now time.Time) bool {
	if l == nil || !l.told[k] {
		return false
	}
	t, gone := m.goneAt[k]
	return !gone || now.Sub(t) < forgetAfter
}

// note takes the facts the stored state now holds: a fact gone for
// forgetAfter is forgotten by every listener, including one that comes
// back after that long.
func (m *memory) note(cur map[factKey]bool, now time.Time) {
	for k := range m.present {
		if !cur[k] {
			if _, ok := m.goneAt[k]; !ok {
				m.goneAt[k] = now
			}
		}
	}
	for k := range cur {
		if t, ok := m.goneAt[k]; ok {
			if now.Sub(t) >= forgetAfter {
				m.forget(k)
			}
			delete(m.goneAt, k)
		}
	}
	for k, t := range m.goneAt {
		if now.Sub(t) >= forgetAfter {
			m.forget(k)
			delete(m.goneAt, k)
		}
	}
	m.present = cur
}

func (m *memory) forget(k factKey) {
	for _, l := range m.listeners {
		delete(l.told, k)
		delete(l.blockedOn, k)
	}
}

// wasBlockedOn reports whether an edit of l's was blocked for the fact,
// as long as l still remembers being told it.
func (m *memory) wasBlockedOn(l *listener, k factKey, now time.Time) bool {
	return m.told(l, k, now) && l.blockedOn[k]
}

// resetSession forgets everything told to a session and its subagents: a
// clear or compact has dropped those warnings from its context.
func (m *memory) resetSession(session string) {
	for k := range m.listeners {
		if k.session == session {
			delete(m.listeners, k)
		}
	}
}

// sweep drops listeners idle for listenerIdle, at most once a minute.
func (m *memory) sweep(now time.Time) {
	if now.Sub(m.swept) < time.Minute {
		return
	}
	m.swept = now
	for k, l := range m.listeners {
		if now.Sub(l.seen) >= listenerIdle {
			delete(m.listeners, k)
		}
	}
	for id, t := range m.refreshed {
		if now.Sub(t) >= time.Minute {
			delete(m.refreshed, id)
		}
	}
}

// count adds to an agent's counters and the total; agent "" counts in the
// total only.
func (m *memory) count(agent string, add func(*Counters)) {
	add(&m.total)
	if agent == "" {
		return
	}
	c, ok := m.counters[agent]
	if !ok {
		c = &Counters{}
		m.counters[agent] = c
	}
	add(c)
}

// countAlso counts for a session's agent as well, the total left alone:
// the call was counted for its worktree's agent already.
func (m *memory) countAlso(agent string, add func(*Counters)) {
	c, ok := m.counters[agent]
	if !ok {
		c = &Counters{}
		m.counters[agent] = c
	}
	add(c)
}

// dueRefresh returns the IDs not asked to snapshot within refreshEvery,
// and records them as asked now.
func (m *memory) dueRefresh(ids []string, now time.Time) []string {
	var due []string
	for _, id := range ids {
		if t, ok := m.refreshed[id]; ok && now.Sub(t) < refreshEvery {
			continue
		}
		m.refreshed[id] = now
		due = append(due, id)
	}
	return due
}

// isEditTool reports whether a tool writes a file: an edit can be blocked.
func isEditTool(tool string) bool {
	switch tool {
	case "Edit", "Write", "NotebookEdit":
		return true
	}
	return false
}

// decidesOn reports whether the daemon decides anything for a hook call.
func decidesOn(event, tool string) bool {
	switch event {
	case EventSessionStart, EventSubagentStart:
		return true
	case EventPreToolUse:
		return tool == "Read" || isEditTool(tool)
	}
	return false
}

// item is a fact that survived the re-check, and whether the listener has
// been told it.
type item struct {
	fact       Fact
	key        factKey
	told       bool
	blockedOn  bool   // an edit of the listener's was blocked for it already
	from, root string // to show the other agent's worktree, if it has one (see candidate)
}

// blocks reports whether a fact of this kind can block an edit: a
// confirmed conflict, a Write over a sibling's unread change, or a Write
// creating a file another worktree created or claimed.
func blocks(kind string) bool {
	return kind == FactConflict || kind == FactUnread || kind == FactAddAdd
}

// blocksFact reports whether f can block an edit: a fact of a blocking kind,
// other than an additive conflict, which a merge with the driver resolves.
func blocksFact(f Fact) bool {
	return blocks(f.Kind) && f.Conflict != string(merge.ConflictAdditive)
}

// decide applies the decision table to one PreToolUse call on a file,
// given the facts about the file that survived the re-check (only
// confirmed conflicts among them). It returns what to do and the facts to
// say:
//
//   - a Read with untold facts warns;
//   - an edit with a conflict, or a Write with an unread or add_add
//     fact, that has not yet blocked one of the listener's edits blocks,
//     told before (at a Read) or not, unless enforce is off (then untold
//     facts warn, and the warning lands after the edit; unread and add_add
//     facts are not gathered in off): in once, the retry goes through;
//   - in strict, an edit with a conflict, unread or add_add fact already
//     told blocks again (gather leaves out an add_add fact once the
//     writer has read the other agent's copy);
//   - any other untold facts warn;
//   - otherwise nothing.
//
// Hooks never answer allow or ask.
func decide(tool, enforce string, items []item) (string, []item) {
	edit := isEditTool(tool)
	if tool != "Read" && !edit {
		return "", nil
	}
	var untold, toldConflicts, toldUnblocked []item
	conflict := false
	for _, it := range items {
		switch {
		case !it.told:
			untold = append(untold, it)
			conflict = conflict || blocksFact(it.fact)
		case blocksFact(it.fact):
			toldConflicts = append(toldConflicts, it)
			if !it.blockedOn {
				toldUnblocked = append(toldUnblocked, it)
			}
		}
	}
	switch {
	case edit && (conflict || len(toldUnblocked) > 0) && enforce != watcher.EnforceOff:
		return DecisionBlock, append(toldUnblocked, untold...)
	case edit && enforce == watcher.EnforceStrict && len(toldConflicts) > 0:
		return DecisionBlock, append(toldConflicts, untold...)
	case len(untold) > 0:
		return DecisionWarn, untold
	}
	return "", nil
}

// kindRank orders facts in what a hook says: conflicts first.
func kindRank(kind string) int {
	switch kind {
	case FactConflict, FactUnread, FactAddAdd:
		return 0
	case FactCreated:
		return 1
	case FactChanging:
		return 2
	}
	return 3
}

// sortCandidates orders candidates by kind, then agent.
func sortCandidates(cs []*candidate) {
	slices.SortStableFunc(cs, func(x, y *candidate) int {
		a, b := x.fact, y.fact
		if c := cmp.Compare(kindRank(a.Kind), kindRank(b.Kind)); c != 0 {
			return c
		}
		if c := strings.Compare(a.Agent.Name, b.Agent.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Agent.ID, b.Agent.ID)
	})
}

// candidate is a fact the stored state holds, before the re-check.
type candidate struct {
	fact     Fact
	key      factKey
	told     bool           // as seen before the re-check
	check    bool           // re-check before saying it
	change   *changeCheck   // for changing and created
	conflict *conflictCheck // for a conflict
	refresh  []string       // agents to snapshot now if it turns out stale
	// The caller's worktree (or the main checkout) and the other agent's:
	// Fact.Worktree is worked out from them only for facts that are said.
	from, root string

	checked bool   // re-checked (or needing none) and still current
	result  string // the re-check's result, for the log
}

// recheck runs the checks the candidates need. It reads files only, and
// returns the agents whose stored work turned out stale.
func recheck(rc *rechecker, cs []*candidate) (stale []string) {
	for _, c := range cs {
		switch {
		case !c.check:
			c.checked, c.result = c.told, "told"
		case c.conflict != nil:
			ok, why := rc.conflict(*c.conflict)
			c.checked, c.result = ok, why
			if !ok {
				stale = append(stale, c.refresh...)
			}
		case c.change != nil:
			if rc.changing(*c.change) {
				c.checked, c.result = true, "current"
			} else {
				c.result = "back to its base version"
				stale = append(stale, c.refresh...)
			}
		default:
			c.checked, c.result = true, "current"
		}
	}
	return stale
}

// relWorktree shows the worktree at to from the worktree at from.
func relWorktree(from, to string) string {
	if from == "" || to == "" {
		return to
	}
	if rel, err := filepath.Rel(from, to); err == nil {
		return filepath.ToSlash(rel)
	}
	return to
}

// decisionLog is one line of the daemon log per decision: the listener,
// file, facts, re-check results and decision.
type decisionLog struct {
	listener listenerKey
	agent    string // the caller's agent's name; "" for none
	event    string
	source   string
	tool     string
	file     string
	facts    []string
	decision string
	enforce  string
}

func (d decisionLog) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "hook: %s", d.listener)
	if d.agent != "" {
		fmt.Fprintf(&b, " (agent %s)", strconv.Quote(d.agent))
	}
	b.WriteString(" " + d.event)
	if d.source != "" {
		b.WriteString(" " + d.source)
	}
	if d.tool != "" {
		b.WriteString(" " + d.tool)
	}
	if d.file != "" {
		b.WriteString(" " + strconv.Quote(d.file))
	}
	if len(d.facts) > 0 {
		b.WriteString(": " + strings.Join(d.facts, "; "))
	}
	decision := d.decision
	if decision == "" {
		decision = "nothing"
	}
	fmt.Fprintf(&b, " -> %s (enforce %s)", decision, d.enforce)
	return b.String()
}

// logFact describes a candidate for the log.
func logFact(c *candidate) string {
	f := c.fact
	s := f.Kind + " " + strconv.Quote(f.Agent.Name)
	switch {
	case f.Conflict != "":
		s += " " + f.Conflict
	case f.Change != "":
		s += " " + f.Change
	case f.Claim != "":
		s += " " + f.Claim
	}
	if f.File != "" {
		s += " " + strconv.Quote(f.File)
	}
	return s + ": " + c.result
}
