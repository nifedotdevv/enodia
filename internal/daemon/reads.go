package daemon

import (
	"os"
	"path/filepath"
	"time"
)

// What each session agent has read. A Write that replaces a file a
// sibling sharing the folder changed since the writer last read it would
// lose the sibling's work; Claude Code's own check does not catch a Write
// of a file the agent never read (it did not exist when the agent looked).
// To tell, the daemon keeps, per agent and file, the version (size and
// modification time) it saw when the agent last read the file, or wrote
// it: an agent knows what it wrote. Read from the file system on the
// request path; never git.

// fileVersion tells two versions of a file apart without reading it.
type fileVersion struct {
	size int64
	mod  time.Time
}

// readMark is the version an agent last read (or wrote) of a file, and when.
type readMark struct {
	ver fileVersion
	at  time.Time
}

// statVersion returns the version of the regular file at path, or false.
func statVersion(path string) (fileVersion, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return fileVersion{}, false
	}
	return fileVersion{size: fi.Size(), mod: fi.ModTime()}, true
}

// noteRead records that session's agent read (or wrote) the file at path,
// at version ver. The caller holds s.mu for writing.
func (s *store) noteRead(session, agent, path string, ver fileVersion, now time.Time) {
	if session == "" {
		return
	}
	folder, _ := s.folderOf(path)
	file, ok := within(folder, path)
	if folder == "" || !ok || file == "" {
		return
	}
	s.sub.reads[markKey{folder, file, hookID(session, agent)}] = readMark{ver: ver, at: now}
}

// dropReads forgets the reads of every agent whose ID drop accepts. The
// caller holds s.mu for writing.
func (s *store) dropReads(drop func(agent string) bool) {
	for k := range s.sub.reads {
		if drop(k.agent) {
			delete(s.sub.reads, k)
		}
	}
}

// unreadCandidate is the fact that a Write by req's agent would replace
// file (in its folder, at version cur) after another agent sharing that
// folder changed or created it, when the writer has not read it since
// (or at all); nil otherwise. The latest such change names the sibling,
// and keys the fact: a newer change is a new fact, told (and blocked)
// once more. Marks in another agent's worktree are left out: there the
// merge check speaks. The caller holds s.mu.
func (s *store) unreadCandidate(req CheckEditRequest, file string, cur fileVersion) *candidate {
	if req.SessionID == "" {
		return nil
	}
	caller := hookID(req.SessionID, req.AgentID)
	folder, _ := s.folderOf(req.Path)
	if callerFolder, _ := s.folderOf(req.Cwd); folder == "" || folder != callerFolder {
		return nil
	}
	var latest *mark
	for _, m := range s.sub.marks {
		if m.folder == folder && m.file == file && m.agent != caller && s.sub.agents[m.agent] != nil &&
			(latest == nil || m.at.After(latest.at)) {
			latest = m
		}
	}
	if latest == nil {
		return nil
	}
	r, read := s.sub.reads[markKey{folder, file, caller}]
	if read && (!latest.at.After(r.at) || r.ver == cur) {
		return nil // it has read the sibling's change, or the file is as it read it
	}
	h := s.sub.agents[latest.agent]
	at := latest.at
	f := Fact{Kind: FactUnread, File: file, Agent: h.ref(), Change: markChange(latest.kind), At: &at,
		ThisSession: h.session == req.SessionID, InFolder: true, NeverRead: !read}
	return &candidate{fact: f, key: factKey{FactUnread, latest.agent, file + "\x00" + at.Format(time.RFC3339Nano)}}
}

// maxReads is the most files of one Bash command the daemon looks at.
const maxReads = 8

// checkEditOrReads answers a check_edit: a PreToolUse on Bash whose
// command reads files as a Read of each (regular files only, at most
// maxReads), their facts together, never a block; anything else as
// checkEdit does. It returns the daemon log's lines.
func (s *store) checkEditOrReads(req CheckEditRequest, now time.Time) (CheckEdit, []*decisionLog) {
	var files []string
	if req.Event == EventPreToolUse && req.Tool == "Bash" {
		for _, p := range req.Reads {
			if len(files) == maxReads {
				break
			}
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && filepath.IsAbs(p) {
				files = append(files, p)
			}
		}
	}
	if len(files) == 0 {
		req.Reads = nil
		ans, rec := s.checkEdit(req, now)
		if rec == nil {
			return ans, nil
		}
		return ans, []*decisionLog{rec}
	}
	var ans CheckEdit
	var recs []*decisionLog
	for i, p := range files {
		r := req
		r.Tool, r.Path, r.Reads, r.ToolUseID = "Read", p, nil, ""
		a, rec := s.checkEdit(r, now)
		if rec != nil {
			rec.tool = "Bash read"
			recs = append(recs, rec)
		}
		if i == 0 {
			ans = a
			ans.Facts, ans.Decision = nil, ""
		}
		ans.Facts = append(ans.Facts, a.Facts...)
		if a.Decision == DecisionWarn {
			ans.Decision = DecisionWarn
		}
	}
	return ans, recs
}
