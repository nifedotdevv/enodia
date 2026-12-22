package daemon

import (
	"github.com/nifedotdevv/enodia/internal/watcher"
)

// A new file at a path another worktree has already created meets that
// worktree's file at merge time as an add/add conflict. The merge check
// only confirms it once the Write has made the second file, too late to
// block anything: in step 2.8's calibration every conflict between
// worktree subagents was one of these, and none was blocked. So a Write
// that creates a file is checked against the other agents' worktrees
// before it runs: the file created there, or claimed there (the claim
// names the path its holder means to create).

// addAddCandidates lists, for a Write by req's agent that creates file in
// its own worktree (caller's), a fact per other agent whose worktree has
// created file, or which holds file's claim without having created it.
// Gathered only when enforce is once or strict (never in off, where the
// created and claimed facts warn as before):
//
//   - once: each fact blocks one Write; the retry goes through
//     (moreOnce reports whether a fact has yet to block one);
//   - strict: a created file blocks every Write that would create it
//     again until the writer has read that agent's copy (a Read, or a
//     Bash read, of the path in its worktree since its last change); a
//     claim alone, with nothing to read, blocks once, as in once.
//
// The caller holds s.mu.
func (s *store) addAddCandidates(req CheckEditRequest, caller *agentState, file, from string, strict bool, moreOnce func(factKey) bool) []*candidate {
	writer := hookID(req.SessionID, req.AgentID)
	var out []*candidate
	created := map[string]bool{}
	for id, a := range s.agents {
		if id == caller.agent.ID || a.root == caller.root {
			continue
		}
		for _, c := range a.changes {
			if c.Kind != watcher.Added || c.Path != file {
				continue
			}
			created[id] = true
			k := factKey{FactAddAdd, id, file}
			cand := changeCandidate(a, c, file, from)
			r, read := s.sub.reads[markKey{a.root, file, writer}]
			if req.SessionID == "" {
				read = false
			}
			readLatest := read && !r.at.Before(*cand.fact.At)
			if (strict && readLatest) || (!strict && !moreOnce(k)) {
				break
			}
			cand.fact.Kind, cand.key = FactAddAdd, k
			cand.fact.Agent = s.ref(id, a.agent.Name, false)
			cand.fact.NeverRead, cand.fact.ReadCurrent = !read, readLatest
			out = append(out, cand)
			break
		}
	}
	if c, ok := s.claims.On(file); ok && c.Agent.ID != caller.agent.ID && !created[c.Agent.ID] {
		if a, ok := s.agents[c.Agent.ID]; ok && a.root != caller.root {
			if k := (factKey{FactAddAdd, c.Agent.ID, file}); moreOnce(k) {
				cand := s.claimCandidate(c, from)
				cand.fact.Kind, cand.key = FactAddAdd, k
				out = append(out, cand)
			}
		}
	}
	return out
}
