package daemon

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
)

// The MCP server (enodia mcp) runs once per Claude Code session, in the
// project's folder, and its requests carry no session or agent: only the
// call's tool use ID (_meta["claudecode/toolUseId"]). The PreToolUse hook
// on mcp__enodia__* sends the same ID with the session, agent and folder
// first, so the daemon joins the two. Without the hook's record (hooks not
// installed, or it failed open) the call is the agent whose worktree
// holds the server's folder.

const (
	// MCPToolPrefix names Enodia's MCP tools in Claude Code, for the server
	// registered as "enodia".
	MCPToolPrefix = "mcp__enodia__"
	// mcpCallFor: how long a recorded call waits for its MCP request.
	mcpCallFor = 10 * time.Minute
	// Caps on a peers answer.
	peersMax     = 20
	peerFilesMax = 50
)

// mcpCall is an MCP tool call the hook saw start.
type mcpCall struct {
	session, agent, cwd string
	at                  time.Time
}

// noteMCPCall records a PreToolUse on one of Enodia's MCP tools. The
// caller holds s.mu for writing.
func (s *store) noteMCPCall(req CheckEditRequest, now time.Time) {
	if !strings.HasPrefix(req.Tool, MCPToolPrefix) || req.ToolUseID == "" || req.SessionID == "" {
		return
	}
	s.sub.mcp[req.ToolUseID] = mcpCall{session: req.SessionID, agent: req.AgentID, cwd: req.Cwd, at: now}
}

// mcpCaller is who makes an MCP call: the worktree agent of its folder
// (nil in no agent's worktree), the session's agent if the hook recorded
// the call (nil otherwise), and its folder. The caller holds s.mu.
func (s *store) mcpCaller(toolUseID, cwd string) (*agentState, *hookAgent, string) {
	var h *hookAgent
	if c, ok := s.sub.mcp[toolUseID]; ok && toolUseID != "" {
		cwd = c.cwd
		h = s.sub.agents[hookID(c.session, c.agent)]
	}
	return s.callerOf(cwd), h, cwd
}

// sharesFolder reports whether h is a subagent working in a folder it
// shares (so its claims belong to the folder's agent), rather than the
// main thread or a worktree subagent. The caller holds s.mu.
func (s *store) sharesFolder(h *hookAgent) bool {
	return h != nil && h.id != "" && !s.ownWorktree(h)
}

// callerRef names an MCP call's caller. The caller holds s.mu.
func (s *store) callerRef(a *agentState, h *hookAgent) *AgentRef {
	switch {
	case s.sharesFolder(h) || (a == nil && h != nil):
		r := h.ref()
		return &r
	case a != nil:
		r := s.ref(a.agent.ID, a.agent.Name, false)
		return &r
	}
	return nil
}

// doneKey is where report_done is recorded for a caller. The caller
// holds s.mu.
func (s *store) doneKey(a *agentState, h *hookAgent) string {
	if s.sharesFolder(h) || (a == nil && h != nil) {
		return h.key()
	}
	if a != nil {
		return a.agent.ID
	}
	return ""
}

// whoOwns answers who_owns from memory.
func (s *store) whoOwns(req WhoOwnsRequest) WhoOwns {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, h, cwd := s.mcpCaller(req.ToolUseID, req.Cwd)
	ans := WhoOwns{Caller: s.callerRef(a, h), Changes: []AgentChange{}, Conflicts: []ConflictStatus{}}
	path := req.Path
	if path == "" {
		return ans
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path = ResolvePath(path)
	folder, _ := s.folderOf(path)
	file, ok := within(folder, path)
	if folder == "" || !ok || file == "" {
		return ans
	}
	ans.File = file
	if c, ok := s.claims.On(file); ok {
		cs := s.claimStatus(c)
		ans.Claim = &cs
		if by := s.sub.claimedBy[file]; by != "" && c.Kind == claims.Explicit {
			if bh := s.sub.agents[by]; bh != nil {
				r := bh.ref()
				ans.ClaimedBy = &r
			}
		}
	}
	for _, ag := range s.agents {
		for _, c := range ag.changes {
			if c.Path == file || c.OldPath == file {
				ans.Changes = append(ans.Changes, AgentChange{Agent: s.ref(ag.agent.ID, ag.agent.Name, false),
					Kind: c.Kind.String(), Path: c.Path, OldPath: c.OldPath})
			}
		}
	}
	for _, m := range s.sub.marks {
		if m.folder == folder && m.file == file {
			if mh := s.sub.agents[m.agent]; mh != nil {
				ans.Changes = append(ans.Changes, AgentChange{Agent: mh.ref(), Kind: markChange(m.kind), Path: m.file})
			}
		}
	}
	sort.Slice(ans.Changes, func(i, j int) bool {
		if ans.Changes[i].Agent.Name != ans.Changes[j].Agent.Name {
			return ans.Changes[i].Agent.Name < ans.Changes[j].Agent.Name
		}
		return ans.Changes[i].Agent.ID < ans.Changes[j].Agent.ID
	})
	for _, c := range s.conflicts {
		for _, f := range c.Files {
			if f.Path == file {
				ans.Conflicts = append(ans.Conflicts, ConflictStatus{Type: string(f.Type), File: f.Path,
					A: s.ref(c.A.ID, c.A.Name, c.A.Base), B: s.ref(c.B.ID, c.B.Name, c.B.Base)})
			}
		}
	}
	return ans
}

// peers answers peers from status: every agent but the caller, without
// launch descriptions. A subagent sharing a folder sees the folder's
// worktree agent too: it holds the folder's claims, and its snapshots
// show edits no hook saw. The main thread or a worktree subagent is its
// worktree's agent, left out.
func (s *store) peers(req PeersRequest, now time.Time) Peers {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, h, cwd := s.mcpCaller(req.ToolUseID, req.Cwd)
	ans := Peers{Caller: s.callerRef(a, h), Peers: []Peer{}}
	from := cwd
	if a != nil {
		from = a.root
	} else if f, _ := s.folderOf(cwd); f != "" {
		from = f
	}
	skip := map[string]bool{}
	if ans.Caller != nil {
		skip[ans.Caller.ID] = true
	}
	if a != nil && !s.sharesFolder(h) {
		skip[a.agent.ID] = true
	}
	held := map[string][]string{}
	for _, c := range s.claims.Claims() {
		held[c.Agent.ID] = append(held[c.Agent.ID], c.Path)
	}
	st := s.statusLocked(now)
	for _, as := range st.Agents {
		if skip[as.ID] {
			continue
		}
		p := Peer{Agent: AgentRef{ID: as.ID, Name: as.Name, Session: as.Session, Subagent: as.Subagent, Type: as.Type},
			Branch: as.Branch, Changed: []string{}, Created: []string{}, Claims: held[as.ID], LastChange: as.LastChange,
			Stopped: as.Stopped, Done: as.Done}
		if p.Claims == nil {
			p.Claims = []string{}
		}
		root := as.Folder
		if ag, ok := s.agents[as.ID]; ok {
			root = ag.root
		}
		if root != "" && root != from {
			p.Worktree = relWorktree(from, root)
		}
		for i, c := range as.Changes {
			if i >= peerFilesMax {
				p.MoreFiles = len(as.Changes) - peerFilesMax
				break
			}
			if c.Kind == "A" {
				p.Created = append(p.Created, c.Path)
			} else {
				p.Changed = append(p.Changed, c.Path)
			}
		}
		ans.Peers = append(ans.Peers, p)
	}
	if len(ans.Peers) > peersMax {
		ans.More = len(ans.Peers) - peersMax
		ans.Peers = ans.Peers[:peersMax]
	}
	return ans
}

// reportDone releases the caller's explicit claims and marks it done. A
// subagent sharing a folder releases only the claims it made itself (the
// daemon remembers which, until it restarts); any other caller releases
// all its worktree agent's explicit claims.
func (s *store) reportDone(req ReportDoneRequest, now time.Time) (ReportDone, *Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, h, cwd := s.mcpCaller(req.ToolUseID, req.Cwd)
	ref := s.callerRef(a, h)
	if ref == nil {
		return ReportDone{}, &Error{Code: CodeNotAgent, Message: fmt.Sprintf("%s is not in an agent's worktree", cwd)}
	}
	ans := ReportDone{Agent: *ref, Released: []string{}, Done: now}
	if a != nil {
		var files []string
		for _, c := range s.claims.Claims() {
			if c.Agent.ID != a.agent.ID || c.Kind != claims.Explicit {
				continue
			}
			by := s.sub.claimedBy[c.Path]
			if s.sharesFolder(h) && by != h.key() {
				continue
			}
			files = append(files, c.Path)
		}
		for _, o := range s.claims.Release(claimAgent(a.agent), files, now) {
			if o.Result == claims.Released {
				ans.Released = append(ans.Released, o.Path)
				delete(s.sub.claimedBy, o.Path)
			}
		}
		if len(ans.Released) > 0 {
			s.claimsChanged()
		}
	}
	s.sub.done[s.doneKey(a, h)] = now
	s.mem.note(s.currentFacts(), now)
	return ans, nil
}
