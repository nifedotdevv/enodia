package daemon

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// Subagent mode: a Claude Code session's main thread and each of its
// subagents is an agent, keyed by (session_id, agent_id), known from hook
// events alone. Subagents sharing one folder look like one worktree to
// git, so their edits are attributed from the hooks: a PreToolUse on an
// edit tool waits for its PostToolUse (a blocked edit has none), which
// marks the file as changed, or created, by that agent. Marks outlive
// SubagentStop, because the changes stay in the folder, and go at
// SessionEnd or once the file is committed.

const (
	// createdWithin: when an agent creates a file, it hears of the files
	// other agents created in the same folder this recently.
	createdWithin = 10 * time.Minute
	// pendingFor: how long a PreToolUse edit waits for its PostToolUse.
	pendingFor = 10 * time.Minute
	// hookAgentIdle: an agent unheard of this long, with its marks, is
	// dropped, for sessions that ended without a SessionEnd.
	hookAgentIdle = listenerIdle
	// descriptionMax caps a launch description, shown only in status.
	descriptionMax = 160
	// worktreeBranchPrefix: Claude Code's branch for a subagent with
	// isolation: worktree is this followed by its agent_id.
	worktreeBranchPrefix = "refs/heads/worktree-agent-"
)

// hookAgent is a session's main thread (id "") or one of its subagents.
type hookAgent struct {
	session, id string
	typ         string // agent_type
	desc        string // launch description, from PostToolUse on Agent; status only
	folder      string // the worktree holding its cwd, symlinks resolved
	seen        time.Time
	stopped     bool
}

// hookID is a hook-known agent's ID in facts, counters and status.
func hookID(session, agent string) string {
	if agent == "" {
		agent = "main"
	}
	return "session:" + session + "/" + agent
}

func (h *hookAgent) key() string { return hookID(h.session, h.id) }

// name is "main thread", or the agent type and the end of its ID, such
// as "general-purpose #591e".
func (h *hookAgent) name() string {
	if h.id == "" {
		return "main thread"
	}
	typ := h.typ
	if typ == "" {
		typ = "subagent"
	}
	return typ + " #" + shortID(h.id)
}

func (h *hookAgent) ref() AgentRef {
	return AgentRef{ID: h.key(), Name: h.name(), Session: h.session, Subagent: h.id, Type: h.typ}
}

// shortID is the end of an agent_id: they all start alike ("a…").
func shortID(id string) string {
	if len(id) > 4 {
		return id[len(id)-4:]
	}
	return id
}

// mark is one agent's confirmed edit of a file in a folder.
type mark struct {
	agent  string // hookID
	folder string
	file   string // relative to folder, slash-separated
	kind   string // FactChanging or FactCreated
	at     time.Time
	head   string // the folder's HEAD when last checked, to notice a commit; "" if unknown
}

type markKey struct{ folder, file, agent string }

// pendingEdit is a PreToolUse edit not blocked, waiting for its
// PostToolUse.
type pendingEdit struct {
	folder, file, kind string
	at                 time.Time
}

// subagents is the store's hook-known agents, guarded by store.mu.
type subagents struct {
	agents  map[string]*hookAgent // by hookID
	marks   map[markKey]*mark
	pending map[string]pendingEdit // by session, NUL, tool_use_id
	mcp     map[string]mcpCall     // MCP tool calls the hook saw start, by tool_use_id
	// claimedBy: the subagent sharing a folder that made an explicit
	// claim, by file (a file has one claim across the repository), so
	// report_done releases only its own. In memory only.
	claimedBy map[string]string
	done      map[string]time.Time // report_done, by agent ID (worktree path or hookID)
	reads     map[markKey]readMark // the version of each file each agent last read or wrote (reads.go)
	swept     time.Time
}

func newSubagents() subagents {
	return subagents{agents: map[string]*hookAgent{}, marks: map[markKey]*mark{}, pending: map[string]pendingEdit{},
		mcp: map[string]mcpCall{}, claimedBy: map[string]string{}, done: map[string]time.Time{}, reads: map[markKey]readMark{}}
}

// folderOf returns the worktree holding path: the deepest of the main
// checkout and the agents' worktrees, and its git folder. The caller
// holds s.mu.
func (s *store) folderOf(path string) (root, gitDir string) {
	depth := -1
	if _, ok := within(s.repoRoot, path); ok {
		root, gitDir, depth = s.repoRoot, s.commonDir, len(s.repoRoot) // the main checkout's git folder is the shared one
	}
	for _, a := range s.agents {
		if _, ok := within(a.root, path); ok && len(a.root) > depth {
			root, gitDir, depth = a.root, a.gitDir, len(a.root)
		}
	}
	return root, gitDir
}

// noteHookAgent records that session's agent was heard from, creating it.
// The caller holds s.mu for writing.
func (s *store) noteHookAgent(session, agent, typ, cwd string, now time.Time) *hookAgent {
	if session == "" {
		return nil
	}
	id := hookID(session, agent)
	h := s.sub.agents[id]
	if h == nil {
		h = &hookAgent{session: session, id: agent}
		s.sub.agents[id] = h
	}
	if typ != "" {
		h.typ = typ
	}
	if cwd != "" {
		if f, _ := s.folderOf(cwd); f != "" {
			h.folder = f
		}
	}
	h.seen = now
	return h
}

// isAgentRoot reports whether folder is an agent's worktree, watched and
// snapshotted. The caller holds s.mu.
func (s *store) isAgentRoot(folder string) bool {
	for _, a := range s.agents {
		if a.root == folder {
			return true
		}
	}
	return false
}

// worktreeSubagent returns the subagent a's worktree was made for
// (isolation: worktree), if a is one and the subagent is known. The
// caller holds s.mu.
func (s *store) worktreeSubagent(a *agentState) *hookAgent {
	id, ok := strings.CutPrefix(a.agent.Worktree.Branch, worktreeBranchPrefix)
	if !ok || id == "" {
		return nil
	}
	for _, h := range s.sub.agents {
		if h.id == id {
			return h
		}
	}
	return nil
}

// ownWorktree reports whether h is a worktree subagent, shown through its
// worktree's agent rather than on its own. The caller holds s.mu.
func (s *store) ownWorktree(h *hookAgent) bool {
	if h.id == "" {
		return false
	}
	for _, a := range s.agents {
		if a.agent.Worktree.Branch == worktreeBranchPrefix+h.id {
			return true
		}
	}
	return false
}

// ref names the agent with ID id: by its current name, and a worktree
// subagent's worktree by its subagent's. The caller holds s.mu.
func (s *store) ref(id, name string, base bool) AgentRef {
	r := AgentRef{ID: id, Name: name, Base: base}
	if a, ok := s.agents[id]; ok {
		r.Name = a.agent.Name
		if h := s.worktreeSubagent(a); h != nil {
			r.Name, r.Session, r.Subagent, r.Type = h.name(), h.session, h.id, h.typ
		}
	}
	return r
}

// markCandidate is the fact that h changed (or created) m's file in its
// folder. It needs no re-check: the hook saw the edit run, and there is
// nothing to merge in one folder, so it is never a conflict.
func markCandidate(h *hookAgent, m *mark, session, callerFolder string) *candidate {
	at := m.at
	f := Fact{Kind: m.kind, File: m.file, Agent: h.ref(), Change: markChange(m.kind), At: &at,
		ThisSession: h.session == session, InFolder: m.folder == callerFolder}
	c := &candidate{fact: f, key: factKey{m.kind, m.agent, m.file}}
	if !f.InFolder {
		c.from, c.root = callerFolder, m.folder
	}
	return c
}

func markChange(kind string) string {
	if kind == FactCreated {
		return "A"
	}
	return "M"
}

// siblingCandidates are the facts about req.Path from other agents' marks
// in its folder (file is its path there); when the caller is creating
// it, also every file other agents created in that folder within
// createdWithin. Marks in another agent's worktree are left out: its
// snapshots already tell of those changes. The caller holds s.mu.
func (s *store) siblingCandidates(req CheckEditRequest, file string, creating bool, untold func(factKey) bool, now time.Time) ([]AgentChange, []*candidate) {
	caller := ""
	if req.SessionID != "" {
		caller = hookID(req.SessionID, req.AgentID)
	}
	folder, _ := s.folderOf(req.Path)
	callerFolder, _ := s.folderOf(req.Cwd)
	if folder != callerFolder && s.isAgentRoot(folder) {
		return nil, nil
	}
	var changes []AgentChange
	var cands []*candidate
	for _, m := range s.sub.marks {
		if m.folder != folder || m.agent == caller {
			continue
		}
		h := s.sub.agents[m.agent]
		if h == nil {
			continue
		}
		switch {
		case m.file == file:
			changes = append(changes, AgentChange{Agent: h.ref(), Kind: markChange(m.kind), Path: m.file})
		case creating && m.kind == FactCreated && now.Sub(m.at) <= createdWithin:
		default:
			continue
		}
		if untold(factKey{m.kind, m.agent, m.file}) {
			cands = append(cands, markCandidate(h, m, req.SessionID, callerFolder))
		}
	}
	return changes, cands
}

// siblingRoster drafts, per other hook-known agent with marks in the
// caller's folder, the files it changed or created there that l hasn't
// been told about. The caller holds s.mu.
func (s *store) siblingRoster(session, agent, cwd string, l *listener, now time.Time) []rosterDraft {
	caller := ""
	if session != "" {
		caller = hookID(session, agent)
	}
	folder, _ := s.folderOf(cwd)
	byAgent := map[string][]*mark{}
	for _, m := range s.sub.marks {
		if m.folder == folder && m.agent != caller && !s.mem.told(l, factKey{m.kind, m.agent, m.file}, now) {
			byAgent[m.agent] = append(byAgent[m.agent], m)
		}
	}
	var out []rosterDraft
	for id, ms := range byAgent {
		h := s.sub.agents[id]
		if h == nil {
			continue
		}
		sort.Slice(ms, func(i, j int) bool {
			if !ms[i].at.Equal(ms[j].at) {
				return ms[i].at.After(ms[j].at)
			}
			return ms[i].file < ms[j].file
		})
		d := rosterDraft{agent: h.ref(), thisSession: h.session == session, inFolder: true}
		if len(ms) > rosterFiles {
			d.more = len(ms) - rosterFiles
			ms = ms[:rosterFiles]
		}
		for _, m := range ms {
			c := markCandidate(h, m, session, folder)
			c.check = true
			d.files = append(d.files, []*candidate{c})
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].agent.Name < out[j].agent.Name })
	return out
}

// pendKey keys a PreToolUse edit waiting for its PostToolUse.
func pendKey(session, toolUseID string) string { return session + "\x00" + toolUseID }

// agentEvent folds in what an agent did: a confirmed edit, a subagent's
// launch description, its stop, the session's end. HEAD is read from
// files before locking; no git runs here.
func (s *store) agentEvent(req AgentEventRequest, now time.Time) AgentEvent {
	if req.SessionID == "" {
		return AgentEvent{}
	}
	head := ""
	edit := req.Event == EventPostToolUse && isEditTool(req.Tool) && req.Path != ""
	var written fileVersion
	wrote := false
	if edit {
		written, wrote = statVersion(req.Path) // what the agent now knows the file holds
		s.mu.RLock()
		_, gitDir := s.folderOf(req.Path)
		s.mu.RUnlock()
		if gitDir != "" {
			head, _ = headCommit(gitDir, s.commonDir)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepSubagents(now)
	noted := false
	switch req.Event {
	case EventSessionEnd:
		noted = s.endSession(req.SessionID)
	case EventSubagentStop:
		if h := s.noteHookAgent(req.SessionID, req.AgentID, req.AgentType, req.Cwd, now); h != nil && req.AgentID != "" {
			h.stopped, noted = true, true
		}
	case EventPostToolUse:
		s.noteHookAgent(req.SessionID, req.AgentID, req.AgentType, req.Cwd, now)
		switch {
		case req.Tool == "Agent" && req.Subagent != "":
			h := s.noteHookAgent(req.SessionID, req.Subagent, req.SubagentType, "", now)
			if d := oneLine(req.Description, descriptionMax); d != "" {
				h.desc = d
			}
			noted = true
		case edit:
			noted = s.confirmEdit(req, head, now)
			if wrote {
				s.noteRead(req.SessionID, req.AgentID, req.Path, written, now)
			}
		}
	}
	if noted {
		s.mem.note(s.currentFacts(), now)
		s.kickSweep()
	}
	return AgentEvent{Noted: noted}
}

// confirmEdit turns the edit's PostToolUse into a mark: created if its
// PreToolUse saw a Write of a file that did not exist, or if the agent
// created the file before; changed otherwise. The caller holds s.mu.
func (s *store) confirmEdit(req AgentEventRequest, head string, now time.Time) bool {
	key := pendKey(req.SessionID, req.ToolUseID)
	p, waited := s.sub.pending[key]
	delete(s.sub.pending, key)
	folder, _ := s.folderOf(req.Path)
	file, ok := within(folder, req.Path)
	if !ok || file == "" || file == ".git" || strings.HasPrefix(file, ".git/") {
		return false
	}
	agent := hookID(req.SessionID, req.AgentID)
	kind := FactChanging
	if waited && p.folder == folder && p.file == file {
		kind = p.kind
	}
	k := markKey{folder, file, agent}
	if old := s.sub.marks[k]; old != nil && old.kind == FactCreated {
		kind = FactCreated
	}
	s.sub.marks[k] = &mark{agent: agent, folder: folder, file: file, kind: kind, at: now, head: head}
	delete(s.sub.done, agent) // working again
	if h := s.sub.agents[agent]; h != nil && !s.sharesFolder(h) {
		if a := s.callerOf(folder); a != nil && a.root == folder {
			delete(s.sub.done, a.agent.ID)
		}
	}
	return true
}

// endSession drops the session's agents, marks and waiting edits, and
// what it was told. The caller holds s.mu.
func (s *store) endSession(session string) bool {
	prefix := hookID(session, "")
	prefix = prefix[:len(prefix)-len("main")]
	found := false
	for id, h := range s.sub.agents {
		if h.session == session {
			delete(s.sub.agents, id)
			found = true
		}
	}
	for k := range s.sub.marks {
		if strings.HasPrefix(k.agent, prefix) {
			delete(s.sub.marks, k)
		}
	}
	for k := range s.sub.pending {
		if strings.HasPrefix(k, session+"\x00") {
			delete(s.sub.pending, k)
		}
	}
	for id := range s.mem.counters {
		if strings.HasPrefix(id, prefix) {
			delete(s.mem.counters, id)
		}
	}
	for k, c := range s.sub.mcp {
		if c.session == session {
			delete(s.sub.mcp, k)
		}
	}
	for k, by := range s.sub.claimedBy {
		if strings.HasPrefix(by, prefix) {
			delete(s.sub.claimedBy, k)
		}
	}
	for id := range s.sub.done {
		if strings.HasPrefix(id, prefix) {
			delete(s.sub.done, id)
		}
	}
	s.dropReads(func(agent string) bool { return strings.HasPrefix(agent, prefix) })
	s.mem.resetSession(session)
	return found
}

// sweepSubagents drops waiting edits past pendingFor and agents unheard
// of for hookAgentIdle with their marks, at most once a minute. The
// caller holds s.mu.
func (s *store) sweepSubagents(now time.Time) {
	if now.Sub(s.sub.swept) < time.Minute {
		return
	}
	s.sub.swept = now
	for k, p := range s.sub.pending {
		if now.Sub(p.at) > pendingFor {
			delete(s.sub.pending, k)
		}
	}
	for k, c := range s.sub.mcp {
		if now.Sub(c.at) > mcpCallFor {
			delete(s.sub.mcp, k)
		}
	}
	for id, h := range s.sub.agents {
		if now.Sub(h.seen) > hookAgentIdle {
			delete(s.sub.agents, id)
			for k := range s.sub.marks {
				if k.agent == id {
					delete(s.sub.marks, k)
				}
			}
			s.dropReads(func(agent string) bool { return agent == id })
		}
	}
}

// kickSweep asks the mark sweeper to look for committed files. The caller
// holds s.mu.
func (s *store) kickSweep() {
	if s.sweep == nil || len(s.sub.marks) == 0 {
		return
	}
	select {
	case s.sweep <- struct{}{}:
	default:
	}
}

// runMarkSweeper drops marks of files that were committed, on its own
// goroutine: when a folder's HEAD has moved since a mark was checked, it
// asks git for the file's blob at the new HEAD and compares it with the
// file, hashed in-process. It runs until ctx ends, woken by kickSweep.
func (s *store) runMarkSweeper(ctx context.Context, g *gitx.Git) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.sweep:
		}
		s.sweepMarks(ctx, g, time.Now())
	}
}

// sweepMarks is one pass of the mark sweeper.
func (s *store) sweepMarks(ctx context.Context, g *gitx.Git, now time.Time) {
	type check struct {
		key    markKey
		at     time.Time
		head   string
		gitDir string
	}
	s.mu.RLock()
	var checks []check
	for k, m := range s.sub.marks {
		_, gitDir := s.folderOf(m.folder)
		if gitDir != "" {
			checks = append(checks, check{k, m.at, m.head, gitDir})
		}
	}
	s.mu.RUnlock()

	heads := map[string]string{}
	newHead := map[markKey]string{}
	var committed []markKey
	for _, c := range checks {
		head, ok := heads[c.key.folder]
		if !ok {
			head, _ = headCommit(c.gitDir, s.commonDir)
			heads[c.key.folder] = head
		}
		if head == "" || head == c.head {
			continue
		}
		newHead[c.key] = head
		if c.head == "" {
			continue // first look: nothing to compare with
		}
		out, err := g.Run(ctx, c.key.folder, "rev-parse", "--verify", "--quiet", head+":"+c.key.file)
		blob := strings.TrimSpace(string(out))
		now := hashWorktreeFile(c.key.folder, c.key.file, len(head))
		switch {
		case err != nil && now.ok && !now.exists: // deleted, and the deletion committed
			committed = append(committed, c.key)
		case err == nil && now.ok && now.exists && now.blob == blob:
			committed = append(committed, c.key)
		}
	}
	if len(newHead) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	same := func(k markKey) *mark {
		for _, c := range checks {
			if c.key == k {
				if m := s.sub.marks[k]; m != nil && m.at.Equal(c.at) {
					return m
				}
			}
		}
		return nil
	}
	for _, k := range committed {
		if same(k) != nil {
			delete(s.sub.marks, k)
		}
	}
	for k, h := range newHead {
		if m := same(k); m != nil {
			m.head = h
		}
	}
	s.mem.note(s.currentFacts(), now)
}

// oneLine keeps free text to one line of at most max characters, with
// control characters dropped.
func oneLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max-3]) + "..."
	}
	return s
}

// hookStatus adds to st the agents known from hooks and what they edited
// in shared folders: a row per subagent (and per main thread that edited
// something), an overlap per file two of them edited in one folder, and
// on each worktree agent's row the sessions working in it and how many of
// its changes no hook saw made. A worktree subagent has no row of its
// own: its worktree's row carries its name. The caller holds s.mu.
func (s *store) hookStatus(st *Status) {
	byAgent := map[string][]*mark{}
	byFile := map[[2]string][]string{} // folder and file: the agents that marked it
	for _, m := range s.sub.marks {
		byAgent[m.agent] = append(byAgent[m.agent], m)
		k := [2]string{m.folder, m.file}
		byFile[k] = append(byFile[k], m.agent)
	}
	for id, h := range s.sub.agents {
		ms := byAgent[id]
		if s.ownWorktree(h) || (h.id == "" && len(ms) == 0) {
			continue
		}
		sort.Slice(ms, func(i, j int) bool { return ms[i].file < ms[j].file })
		as := AgentStatus{ID: id, Name: h.name(), ChangedFiles: len(ms), Changes: make([]FileChange, len(ms)),
			Session: h.session, Subagent: h.id, Type: h.typ, Description: h.desc, Folder: h.folder, Stopped: h.stopped}
		var last time.Time
		for i, m := range ms {
			as.Changes[i] = FileChange{Kind: markChange(m.kind), Path: m.file}
			if m.at.After(last) {
				last = m.at
			}
		}
		if !last.IsZero() {
			as.LastChange = &last
		}
		if c, ok := s.mem.counters[id]; ok {
			as.Counters = *c
		}
		if t, ok := s.sub.done[id]; ok {
			as.Done = &t
		}
		st.Agents = append(st.Agents, as)
	}
	for k, ids := range byFile {
		if len(ids) < 2 {
			continue
		}
		sort.Strings(ids)
		o := OverlapStatus{File: k[1], Agents: make([]AgentRef, len(ids))}
		for i, id := range ids {
			if h := s.sub.agents[id]; h != nil {
				o.Agents[i] = h.ref()
			} else {
				o.Agents[i] = AgentRef{ID: id, Name: id}
			}
		}
		st.Overlaps = append(st.Overlaps, o)
	}
	// Worktree agents that sessions work in: their changes no hook saw.
	for i := range st.Agents {
		as := &st.Agents[i]
		a, ok := s.agents[as.ID]
		if !ok {
			continue
		}
		seen := map[string]bool{}
		for _, h := range s.sub.agents {
			if h.folder == a.root && !seen[h.session] && !s.ownWorktree(h) {
				seen[h.session] = true
				as.Sessions = append(as.Sessions, h.session)
			}
		}
		if len(as.Sessions) == 0 {
			continue
		}
		sort.Strings(as.Sessions)
		for _, c := range a.changes {
			if len(byFile[[2]string{a.root, c.Path}]) == 0 {
				as.Unattributed++
			}
		}
	}
}
