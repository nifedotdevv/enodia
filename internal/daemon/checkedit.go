package daemon

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
	"github.com/nifedotdevv/enodia/internal/merge"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

// checkEdit answers a hook: the agent whose worktree holds the caller's
// cwd, every change and conflict in the file, and what the hook should
// do. Worktrees can nest (Claude Code puts subagents' worktrees inside
// the main checkout), so the deepest one holding a path wins.
//
// It runs in three steps, so no lock is held while files are read: gather
// the facts from memory; re-check the ones that could be said (hashing
// files and reading HEADs, never running git); then decide, remember what
// was told and count. It returns a line for the daemon log, or nil when
// there was nothing to decide about.
func (s *store) checkEdit(req CheckEditRequest, now time.Time) (CheckEdit, *decisionLog) {
	lk := listenerKey{req.SessionID, req.AgentID}
	// A Write of a file that does not exist creates it: other agents'
	// recent new files in the folder are then worth knowing.
	creating := false
	if req.Event == EventPreToolUse && req.Tool == "Write" && req.Path != "" {
		_, err := os.Lstat(req.Path)
		creating = errors.Is(err, fs.ErrNotExist)
	}
	// The version a Read is about to see, or a Write is about to replace.
	var cur *fileVersion
	if req.Event == EventPreToolUse && req.SessionID != "" && req.Path != "" && (req.Tool == "Read" || req.Tool == "Write") {
		if v, ok := statVersion(req.Path); ok {
			cur = &v
		}
	}
	if req.SessionID != "" || (req.Event == EventSessionStart && (req.Source == SourceClear || req.Source == SourceCompact)) {
		s.mu.Lock()
		if req.Event == EventSessionStart && (req.Source == SourceClear || req.Source == SourceCompact) {
			s.mem.resetSession(req.SessionID)
		}
		s.noteHookAgent(req.SessionID, req.AgentID, req.AgentType, req.Cwd, now)
		s.noteMCPCall(req, now)
		if req.Tool == "Read" && cur != nil {
			s.noteRead(req.SessionID, req.AgentID, req.Path, *cur, now)
		}
		s.sweepSubagents(now)
		s.mu.Unlock()
	}

	s.mu.RLock()
	ans, g := s.gather(req, lk, creating, cur, now)
	s.mu.RUnlock()
	if !decidesOn(req.Event, req.Tool) {
		return ans, nil
	}

	all := g.cands
	for _, d := range g.roster {
		for _, file := range d.files {
			all = append(all, file...)
		}
	}
	stale := recheck(newRechecker(s.commonDir, s.base), all)

	s.mu.Lock()
	rec, due := s.settle(req, lk, &ans, g, stale, now)
	if req.SessionID != "" && req.ToolUseID != "" && isEditTool(req.Tool) && ans.Decision != DecisionBlock {
		// The edit goes ahead: its PostToolUse marks the file. A blocked
		// edit has no PostToolUse, and leaves no mark.
		if folder, _ := s.folderOf(req.Path); folder != "" {
			if file, ok := within(folder, req.Path); ok && file != "" {
				kind := FactChanging
				if creating {
					kind = FactCreated
				}
				s.sub.pending[pendKey(req.SessionID, req.ToolUseID)] = pendingEdit{folder: folder, file: file, kind: kind, at: now}
			}
		}
	}
	s.mu.Unlock()
	if len(due) > 0 && s.refresh != nil {
		s.refresh(due...)
	}
	return ans, rec
}

// gathered is what checkEdit found in memory.
type gathered struct {
	caller *agentState
	cands  []*candidate  // facts about the file, conflicts first
	roster []rosterDraft // for SessionStart and SubagentStart
}

// rosterDraft is one other agent's untold facts for a roster, grouped by
// file, newest first.
type rosterDraft struct {
	agent                 AgentRef
	worktree              string
	files                 [][]*candidate
	more                  int
	thisSession, inFolder bool // for an agent known from hooks
}

// conflictAgents names a conflict's pair in fact keys.
func conflictAgents(c merge.Conflict) string { return c.A.ID + "\x00" + c.B.ID }

// gather answers from memory and lists the candidate facts with what
// their re-check needs. The caller holds s.mu for reading.
func (s *store) gather(req CheckEditRequest, lk listenerKey, creating bool, cur *fileVersion, now time.Time) (CheckEdit, gathered) {
	ans := CheckEdit{Ready: s.ready, Changes: []AgentChange{}, Conflicts: []ConflictStatus{}, Enforce: s.enforceMode()}
	var g gathered
	g.caller = s.callerOf(req.Cwd)
	callerID, from := "", s.repoRoot
	if g.caller != nil {
		r := s.ref(g.caller.agent.ID, g.caller.agent.Name, false)
		ans.Agent = &r
		callerID, from = g.caller.agent.ID, g.caller.root
	}
	if g.caller == nil && req.SessionID != "" {
		if h := s.sub.agents[hookID(req.SessionID, req.AgentID)]; h != nil {
			r := h.ref()
			ans.Agent = &r // in no agent's worktree (the main checkout on the base branch): the session's agent
		}
	}
	l := s.mem.listeners[lk] // nil for a new listener; nothing is created here
	if req.Event == EventSessionStart || req.Event == EventSubagentStart {
		g.roster = append(s.siblingRoster(req.SessionID, req.AgentID, req.Cwd, l, now), s.rosterDrafts(callerID, from, l, now)...)
		if len(g.roster) > rosterAgents {
			g.roster = g.roster[:rosterAgents]
		}
		for i := range g.roster {
			if r := g.roster[i].agent; r.Session != "" {
				g.roster[i].thisSession = r.Session == req.SessionID
			}
		}
		return ans, g
	}

	if req.Path == "" {
		return ans, g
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
		return ans, g
	}
	ans.File = file
	decides := decidesOn(req.Event, req.Tool)
	// A fact the listener has been told never changes a decision, except a
	// blocking fact (confirmed conflict, unread) at an edit: in strict
	// always, in once until it has blocked one of the listener's edits.
	// Only candidates are re-checked.
	mode := s.enforceMode()
	strictEdit := mode == watcher.EnforceStrict && isEditTool(req.Tool)
	onceEdit := mode == watcher.EnforceOnce && isEditTool(req.Tool)
	blocking := func(k factKey) bool {
		told := s.mem.told(l, k, now)
		return !told || strictEdit || (onceEdit && !s.mem.wasBlockedOn(l, k, now))
	}
	untold := func(k factKey) bool { return decides && !s.mem.told(l, k, now) }
	if c, ok := s.claims.On(file); ok {
		cs := s.claimStatus(c)
		ans.Claim = &cs
		if c.Agent.ID != callerID && untold(factKey{FactClaimed, c.Agent.ID, c.Path}) {
			g.cands = append(g.cands, s.claimCandidate(c, from))
		}
	}

	for _, a := range s.agents {
		for _, c := range a.changes {
			if c.Path == file || c.OldPath == file {
				ans.Changes = append(ans.Changes, AgentChange{
					Agent: s.ref(a.agent.ID, a.agent.Name, false),
					Kind:  c.Kind.String(), Path: c.Path, OldPath: c.OldPath,
				})
				if a.agent.ID != callerID && untold(factKey{changeKind(c, file), a.agent.ID, file}) {
					cand := changeCandidate(a, c, file, from)
					cand.fact.Agent = s.ref(a.agent.ID, a.agent.Name, false)
					g.cands = append(g.cands, cand)
				}
			}
		}
	}
	// Agents sharing a folder: what the hooks saw them edit there.
	sib, cands := s.siblingCandidates(req, file, creating, untold, now)
	ans.Changes = append(ans.Changes, sib...)
	g.cands = append(g.cands, cands...)
	// A Write over a sibling's change the writer hasn't read.
	if decides && req.Tool == "Write" && !creating && cur != nil && s.enforceMode() != watcher.EnforceOff {
		if c := s.unreadCandidate(req, file, *cur); c != nil {
			if blocking(c.key) {
				c.told = s.mem.told(l, c.key, now)
				g.cands = append(g.cands, c)
			}
		}
	}
	// A Write creating a file another worktree has created or claimed.
	if decides && req.Tool == "Write" && creating && g.caller != nil && mode != watcher.EnforceOff {
		if root, _ := s.folderOf(req.Path); root == g.caller.root {
			moreOnce := func(k factKey) bool { return !s.mem.told(l, k, now) || !s.mem.wasBlockedOn(l, k, now) }
			for _, c := range s.addAddCandidates(req, g.caller, file, from, mode == watcher.EnforceStrict, moreOnce) {
				c.told = s.mem.told(l, c.key, now)
				g.cands = append(g.cands, c)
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
			if f.Path != file {
				continue
			}
			ans.Conflicts = append(ans.Conflicts, ConflictStatus{
				Type: string(f.Type), File: f.Path,
				A: s.ref(c.A.ID, c.A.Name, c.A.Base), B: s.ref(c.B.ID, c.B.Name, c.B.Base),
			})
			if decides && g.caller != nil && (c.A.ID == callerID || c.B.ID == callerID) {
				k := factKey{FactConflict, conflictAgents(c), f.Path}
				if blocking(k) {
					cand := s.conflictCandidate(g.caller, c, f, from)
					cand.told = s.mem.told(l, k, now)
					g.cands = append(g.cands, cand)
				}
			}
		}
	}

	for _, c := range g.cands {
		c.check = true
		if c.fact.Agent.Session != "" {
			c.fact.ThisSession = c.fact.Agent.Session == req.SessionID
		}
	}
	sortCandidates(g.cands)
	return ans, g
}

// changeCandidate is the fact that a is changing (or created) file, and
// how to tell it still is: its copy is not back to its merge base's
// version.
func changeCandidate(a *agentState, c watcher.FileChange, file, from string) *candidate {
	kind := changeKind(c, file)
	at := c.ModTime
	if at.IsZero() {
		at = a.seen
	}
	base := c.OldBlob // the merge base's version: a modified or deleted file, or a rename's old path
	if file == c.Path && (c.Kind == watcher.Added || c.Kind == watcher.Renamed) {
		base = "" // a new path had no file in the merge base
	}
	return &candidate{
		fact: Fact{Kind: kind, File: file, Agent: AgentRef{ID: a.agent.ID, Name: a.agent.Name},
			Change: c.Kind.String(), At: &at},
		from: from, root: a.root,
		key:     factKey{kind, a.agent.ID, file},
		change:  &changeCheck{root: a.root, file: file, baseBlob: base, known: c.OldBlob != "" || c.NewBlob != ""},
		refresh: []string{a.agent.ID},
	}
}

// changeKind is the kind of fact a change makes about file: created for
// an added file, changing otherwise (a rename's old path included).
func changeKind(c watcher.FileChange, file string) string {
	if c.Kind == watcher.Added && c.Path == file {
		return FactCreated
	}
	return FactChanging
}

// claimCandidate is the fact that another agent holds a file's claim; it
// needs no re-check. The caller holds s.mu.
func (s *store) claimCandidate(c claims.Claim, from string) *candidate {
	cs := s.claimStatus(c)
	since := c.Since
	f := Fact{Kind: FactClaimed, File: c.Path, Agent: cs.Agent, Claim: c.Kind, At: &since}
	cand := &candidate{fact: f, key: factKey{FactClaimed, c.Agent.ID, c.Path}}
	if a, ok := s.agents[c.Agent.ID]; ok {
		cand.from, cand.root = from, a.root
	}
	return cand
}

// conflictCandidate is the fact that merging the caller's agent's work
// with the other side's would conflict in f, and what must still hold for
// that to be current. merge-tree's stage 2 is the conflict's A, stage 3
// its B. The caller holds s.mu.
func (s *store) conflictCandidate(caller *agentState, c merge.Conflict, f merge.FileConflict, from string) *candidate {
	mine, theirs := f.A, f.B
	myHead, theirHead := c.HeadA, c.HeadB
	other := c.B
	if c.B.ID == caller.agent.ID {
		mine, theirs, myHead, theirHead, other = f.B, f.A, c.HeadB, c.HeadA, c.A
	}
	check := &conflictCheck{sides: []sideCheck{{name: caller.agent.Name, root: caller.root, gitDir: caller.gitDir,
		head: myHead, file: f.Path, entry: mine}}}
	refresh := []string{caller.agent.ID}
	otherRoot := ""
	fact := Fact{Kind: FactConflict, File: f.Path, Agent: s.ref(other.ID, other.Name, other.Base),
		Conflict: string(f.Type)}
	switch oa, ok := s.agents[other.ID]; {
	case other.Base:
		check.baseName, check.baseTip = other.Name, theirHead
	case ok:
		check.sides = append(check.sides, sideCheck{name: oa.agent.Name, root: oa.root, gitDir: oa.gitDir,
			head: theirHead, file: f.Path, entry: theirs})
		refresh = append(refresh, other.ID)
		otherRoot = oa.root
	default:
		check.sides = append(check.sides, sideCheck{name: other.Name}) // gone: never current
	}
	if f.Base.Blob == "" && f.A.Blob == "" && f.B.Blob == "" {
		check.sides = nil // the versions merged are unknown: it cannot be confirmed
	}
	return &candidate{fact: fact, key: factKey{FactConflict, conflictAgents(c), f.Path}, conflict: check, refresh: refresh,
		from: from, root: otherRoot}
}

// rosterDrafts lists, per other agent, the files it is changing, has
// created or has claimed that l hasn't been told about, newest first. The
// caller holds s.mu for reading.
func (s *store) rosterDrafts(callerID, from string, l *listener, now time.Time) []rosterDraft {
	claimsBy := map[string][]claims.Claim{}
	for _, c := range s.claims.Claims() {
		claimsBy[c.Agent.ID] = append(claimsBy[c.Agent.ID], c)
	}
	var out []rosterDraft
	for id, a := range s.agents {
		if id == callerID {
			continue
		}
		byFile := map[string][]*candidate{}
		newest := map[string]time.Time{}
		add := func(c *candidate) {
			if s.mem.told(l, c.key, now) {
				return
			}
			c.check = true
			byFile[c.fact.File] = append(byFile[c.fact.File], c)
			if c.fact.At != nil && c.fact.At.After(newest[c.fact.File]) {
				newest[c.fact.File] = *c.fact.At
			}
		}
		for _, ch := range a.changes {
			add(changeCandidate(a, ch, ch.Path, from))
		}
		for _, c := range claimsBy[id] {
			add(s.claimCandidate(c, from))
		}
		if len(byFile) == 0 {
			continue
		}
		files := make([]string, 0, len(byFile))
		for f := range byFile {
			files = append(files, f)
		}
		sort.Slice(files, func(i, j int) bool {
			if ti, tj := newest[files[i]], newest[files[j]]; !ti.Equal(tj) {
				return ti.After(tj)
			}
			return files[i] < files[j]
		})
		d := rosterDraft{agent: s.ref(id, a.agent.Name, false), worktree: relWorktree(from, a.root)}
		if len(files) > rosterFiles {
			d.more = len(files) - rosterFiles
			files = files[:rosterFiles]
		}
		for _, f := range files {
			sortCandidates(byFile[f])
			d.files = append(d.files, byFile[f])
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].agent.Name != out[j].agent.Name {
			return out[i].agent.Name < out[j].agent.Name
		}
		return out[i].agent.ID < out[j].agent.ID
	})
	if len(out) > rosterAgents {
		out = out[:rosterAgents]
	}
	return out
}

// settle decides, remembers what the listener was told, counts, and
// returns the log line and the agents to snapshot now. The log line lists
// the facts that were re-checked; a call about facts already told, which
// decides nothing, has none. The caller holds s.mu.
func (s *store) settle(req CheckEditRequest, lk listenerKey, ans *CheckEdit, g gathered, stale []string, now time.Time) (*decisionLog, []string) {
	s.mem.sweep(now)
	l := s.mem.listener(lk, now)
	mode := s.enforceMode()
	agentID := ""
	rec := &decisionLog{listener: lk, event: req.Event, source: req.Source, tool: req.Tool, file: ans.File, enforce: mode}
	if g.caller != nil {
		agentID, rec.agent = g.caller.agent.ID, g.caller.agent.Name
	}

	decision := ""
	if req.Event == EventSessionStart || req.Event == EventSubagentStart {
		files := 0
		for _, d := range g.roster {
			e := RosterEntry{Agent: d.agent, Worktree: d.worktree, Files: []Fact{}, More: d.more, ThisSession: d.thisSession, InFolder: d.inFolder}
			for _, file := range d.files {
				for _, c := range file {
					if !c.checked || s.mem.told(l, c.key, now) {
						continue
					}
					l.told[c.key] = true
					l.warned[c.fact.File] = true
					e.Files = append(e.Files, c.fact)
				}
			}
			if len(e.Files) > 0 {
				ans.Roster = append(ans.Roster, e)
				files += len(e.Files)
			}
		}
		if len(ans.Roster) > 0 {
			decision = DecisionWarn
			rec.facts = []string{fmt.Sprintf("roster of %d %s, %d %s", len(ans.Roster), pluralWord(len(ans.Roster), "agent", "agents"),
				files, pluralWord(files, "fact", "facts"))}
		}
	} else {
		var items []item
		for _, c := range g.cands {
			if c.check {
				rec.facts = append(rec.facts, logFact(c))
			}
			if !c.checked {
				continue // stale, or no longer true
			}
			told := s.mem.told(l, c.key, now)
			if !told && !c.check {
				continue // forgotten since it was gathered, so it was not re-checked
			}
			items = append(items, item{fact: c.fact, key: c.key, told: told, blockedOn: s.mem.wasBlockedOn(l, c.key, now), from: c.from, root: c.root})
		}
		var say []item
		decision, say = decide(req.Tool, mode, items)
		if isEditTool(req.Tool) && ans.File != "" {
			if l.blocked[ans.File] {
				s.mem.count(agentID, func(c *Counters) { c.Retries++ })
				delete(l.blocked, ans.File)
			}
			if decision != DecisionBlock && l.warned[ans.File] {
				s.mem.count(agentID, func(c *Counters) { c.EditsAfterWarning++ })
				delete(l.warned, ans.File)
			}
		}
		switch decision {
		case DecisionBlock:
			l.blocked[ans.File] = true
		case DecisionWarn:
			l.warned[ans.File] = true
		}
		for _, it := range say {
			l.told[it.key] = true
			if decision == DecisionBlock && blocks(it.fact.Kind) {
				l.blockedOn[it.key] = true
			}
			f := it.fact
			f.Told = it.told
			if it.root != "" {
				f.Worktree = relWorktree(it.from, it.root)
			}
			ans.Facts = append(ans.Facts, f)
		}
	}
	switch decision {
	case DecisionWarn:
		s.mem.count(agentID, func(c *Counters) { c.Warnings++ })
	case DecisionBlock:
		s.mem.count(agentID, func(c *Counters) { c.Blocks++ })
	}
	if req.SessionID != "" {
		s.mem.countAlso(hookID(req.SessionID, req.AgentID), func(c *Counters) {
			switch decision {
			case DecisionWarn:
				c.Warnings++
			case DecisionBlock:
				c.Blocks++
			}
		})
	}
	ans.Decision, rec.decision = decision, decision
	due := s.mem.dueRefresh(stale, now)
	if len(rec.facts) == 0 && decision == "" {
		rec = nil
	}
	return rec, due
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
