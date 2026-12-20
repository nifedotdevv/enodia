package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// hookCall sends one PreToolUse from session's agent (sub, "" for the
// main thread) in dir about dir's file.
func hookCall(t *testing.T, d *testDaemon, session, sub, tool, toolUse, dir, file string) CheckEdit {
	t.Helper()
	c := d.client()
	defer c.Close()
	typ := ""
	if sub != "" {
		typ = "general-purpose"
	}
	ans, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventPreToolUse, Tool: tool, ToolUseID: toolUse,
		SessionID: session, AgentID: sub, AgentType: typ, Cwd: dir, Path: filepath.Join(dir, file)})
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

// agentEvent sends one agent_event.
func agentEvent(t *testing.T, d *testDaemon, req AgentEventRequest) AgentEvent {
	t.Helper()
	c := d.client()
	defer c.Close()
	req.Harness = "claude-code"
	ans, err := c.AgentEvent(req)
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

// edit is a subagent's whole edit: PreToolUse, the change on disk, then
// PostToolUse. It returns the PreToolUse answer.
func edit(t *testing.T, d *testDaemon, session, sub, tool, toolUse, dir, file, content string) CheckEdit {
	t.Helper()
	ans := hookCall(t, d, session, sub, tool, toolUse, dir, file)
	if ans.Decision == DecisionBlock {
		return ans
	}
	path := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if !agentEvent(t, d, AgentEventRequest{Event: EventPostToolUse, Tool: tool, ToolUseID: toolUse, SessionID: session,
		AgentID: sub, AgentType: "general-purpose", Cwd: dir, Path: path}).Noted {
		t.Fatalf("PostToolUse %s %s from %s was not noted", tool, file, sub)
	}
	return ans
}

func findAgent(st Status, name string) *AgentStatus {
	for i := range st.Agents {
		if st.Agents[i].Name == name {
			return &st.Agents[i]
		}
	}
	return nil
}

func changeList(a *AgentStatus) string {
	if a == nil {
		return "(no row)"
	}
	var out []string
	for _, c := range a.Changes {
		out = append(out, c.Kind+" "+c.Path)
	}
	return strings.Join(out, ", ")
}

// TestSharedFolderSubagents: two subagents of one session in one folder
// (a worktree that is an agent) are separate agents. The second reading a
// file the first changed is warned, naming the first, this session's, in
// this folder; creating a file, it hears of the file the first created.
// Its edit of the first's file is never blocked, even in strict mode,
// and makes an overlap. The marks outlive SubagentStop and go at
// SessionEnd.
func TestSharedFolderSubagents(t *testing.T) {
	r := daemonRepo(t)
	r.Run(r.Dir, "config", "enodia.enforce", "strict")
	r.Write(r.Dir, "notes.txt", "one\ntwo\n")
	r.Commit(r.Dir, "notes")
	dir := realPath(t, r.AddWorktree("shared", "feat/shared"))
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })

	const s, a1, a2 = "sess-1", "a00f06ba2da9374a6", "af9cd429d4e31b938"
	first, second := "general-purpose #74a6", "general-purpose #b938"
	hookCall(t, d, s, a2, "Read", "", dir, "shared.go") // the second is known before it edits anything
	if ans := edit(t, d, s, a1, "Write", "t1", dir, "src/button.js", "export const Button = 1;\n"); ans.Decision != "" {
		t.Errorf("first creates button.js: %s", kinds(ans))
	}
	edit(t, d, s, a1, "Edit", "t2", dir, "notes.txt", "one\ntwo-A\n")

	st := d.waitStatus(time.Second, "both subagents", func(st Status) bool {
		return findAgent(st, first) != nil && findAgent(st, second) != nil
	})
	if got := changeList(findAgent(st, first)); got != "M notes.txt, A src/button.js" {
		t.Errorf("first's changes = %s", got)
	}
	if f := findAgent(st, first); f.Session != s || f.Subagent != a1 || f.Type != "general-purpose" || f.Folder != dir {
		t.Errorf("first's row = %+v", *f)
	}
	if got := changeList(findAgent(st, second)); got != "" {
		t.Errorf("second's changes = %q, want none", got)
	}
	if findAgent(st, "main thread") != nil {
		t.Errorf("the main thread, which edited nothing, has a row: %+v", st.Agents)
	}

	ans := hookCall(t, d, s, a2, "Read", "", dir, "notes.txt")
	if ans.Decision != DecisionWarn || len(ans.Facts) != 1 || ans.Facts[0].Kind != FactChanging || ans.Facts[0].Agent.Name != first ||
		!ans.Facts[0].ThisSession || !ans.Facts[0].InFolder || ans.Facts[0].Worktree != "" {
		t.Fatalf("second reads notes.txt: %s %+v", kinds(ans), ans.Facts)
	}
	ans = hookCall(t, d, s, a2, "Write", "t3", dir, "src/card.js")
	if ans.Decision != DecisionWarn || len(ans.Facts) != 1 || ans.Facts[0].Kind != FactCreated || ans.Facts[0].File != "src/button.js" ||
		ans.Facts[0].Agent.Name != first {
		t.Fatalf("second creates card.js: %s %+v, want the first's new button.js", kinds(ans), ans.Facts)
	}
	// Strict blocks a confirmed conflict again; agents in one folder have none.
	if ans = edit(t, d, s, a2, "Edit", "t4", dir, "notes.txt", "one\ntwo-A\nthree-B\n"); ans.Decision != "" {
		t.Errorf("second edits notes.txt after the warning: %s, want it to go ahead", kinds(ans))
	}
	if ans = hookCall(t, d, s, a1, "Edit", "t5", dir, "notes.txt"); ans.Decision != DecisionWarn || ans.Facts[0].Agent.Name != second {
		t.Errorf("first edits notes.txt again: %s, want a warning (never a block) naming the second", kinds(ans))
	}
	st = d.waitStatus(time.Second, "the overlap", func(st Status) bool {
		for _, o := range st.Overlaps {
			if o.File == "notes.txt" && len(o.Agents) == 2 && o.Agents[0].Session == s {
				return true
			}
		}
		return false
	})
	if c := findAgent(st, second).Counters; c.Warnings != 2 {
		t.Errorf("second's counters = %+v, want 2 warnings", c)
	}
	if wt := findAgent(st, "feat/shared"); wt == nil || !slices.Equal(wt.Sessions, []string{s}) || wt.Unattributed != 0 {
		t.Errorf("the folder's row = %+v, want this session and nothing unattributed", wt)
	}

	// A Bash edit no hook saw: the folder's row counts it.
	r.Write(dir, "bash-made.txt", "x\n")
	d.waitStatus(5*time.Second, "an unattributed change", func(st Status) bool {
		wt := findAgent(st, "feat/shared")
		return wt != nil && wt.Unattributed == 1
	})

	agentEvent(t, d, AgentEventRequest{Event: EventSubagentStop, SessionID: s, AgentID: a1, AgentType: "general-purpose", Cwd: dir})
	st = d.waitStatus(time.Second, "status", func(Status) bool { return true })
	if f := findAgent(st, first); f == nil || !f.Stopped || len(f.Changes) != 2 {
		t.Errorf("after SubagentStop, first = %+v, want stopped with its changes", f)
	}
	// A new subagent (another listener) still hears of the stopped one's work.
	if ans = hookCall(t, d, s, "a3", "Read", "", dir, "src/button.js"); ans.Decision != DecisionWarn || ans.Facts[0].Agent.Name != first {
		t.Errorf("a third subagent reads button.js after the first stopped: %s", kinds(ans))
	}

	agentEvent(t, d, AgentEventRequest{Event: EventSessionEnd, SessionID: s, Cwd: dir})
	st = d.waitStatus(time.Second, "status", func(Status) bool { return true })
	for _, a := range st.Agents {
		if a.Session != "" {
			t.Errorf("after SessionEnd, a row of the session remains: %+v", a)
		}
	}
	if len(st.Overlaps) != 0 {
		t.Errorf("after SessionEnd, overlaps = %+v", st.Overlaps)
	}
	if ans = hookCall(t, d, "sess-2", "", "Read", "", dir, "notes.txt"); len(ans.Facts) != 0 {
		t.Errorf("another session reads notes.txt after the first ended: %s", kinds(ans))
	}
}

// TestBlockedEditLeavesNoMark: a blocked edit has no PostToolUse, and the
// daemon marks nothing for it; a PostToolUse that does come is marked as
// a change. The retry, allowed, marks the file.
func TestBlockedEditLeavesNoMark(t *testing.T) {
	_, a, _, d := conflictRepo(t, "")
	a = realPath(t, a)
	if ans := hookCall(t, d, "sess-a", "", "Edit", "t1", a, "shared.go"); ans.Decision != DecisionBlock {
		t.Fatalf("A's first edit: %s, want a block", kinds(ans))
	}
	d.mustNotMark(t)
	if ans := edit(t, d, "sess-a", "", "Edit", "t2", a, "shared.go", lines12(map[int]string{4: "A", 5: "A"})); ans.Decision != "" {
		t.Fatalf("A's retry: %s", kinds(ans))
	}
	st := d.waitStatus(time.Second, "the main thread's mark", func(st Status) bool { return findAgent(st, "main thread") != nil })
	if got := changeList(findAgent(st, "main thread")); got != "M shared.go" {
		t.Errorf("main thread's changes = %s", got)
	}
}

// mustNotMark checks status shows no agent known from hooks with changes.
func (d *testDaemon) mustNotMark(t *testing.T) {
	t.Helper()
	st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
	for _, a := range st.Agents {
		if a.Session != "" && len(a.Changes) > 0 {
			t.Errorf("a blocked edit left a mark: %+v", a)
		}
	}
}

// TestCommittedMarkGoes: a mark goes once its file is committed as it is,
// and stays while the file differs from the new HEAD's.
func TestCommittedMarkGoes(t *testing.T) {
	gittest.Slow(t)
	r := daemonRepo(t)
	dir := realPath(t, r.AddWorktree("shared", "feat/shared"))
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })
	edit(t, d, "s", "a1111", "Write", "t1", dir, "done.go", "package done\n")
	edit(t, d, "s", "a1111", "Write", "t2", dir, "later.go", "package later\n")
	r.Run(dir, "add", "done.go", "later.go")
	r.Write(dir, "later.go", "package later // more\n")
	r.Run(dir, "commit", "-q", "-m", "done")
	d.waitStatus(10*time.Second, "done.go's mark gone", func(st Status) bool {
		return changeList(findAgent(st, "general-purpose #1111")) == "A later.go"
	})
}

// TestWorktreeSubagentName: a subagent with isolation: worktree gets a
// worktree under .claude/worktrees/ on branch worktree-agent-<agent_id>.
// Once the daemon has heard from it, status shows the worktree under the
// subagent's name, with no second row.
func TestWorktreeSubagentName(t *testing.T) {
	r := daemonRepo(t)
	const id = "a5c9e0f1d2b3a4f71"
	wt := filepath.Join(r.Dir, ".claude", "worktrees", "agent-"+id)
	r.Run(r.Dir, "worktree", "add", "-q", "-b", "worktree-agent-"+id, wt, "main")
	r.Write(wt, "shared.go", lines12(map[int]string{2: "W"}))
	wt = realPath(t, wt)
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "the worktree's change", func(st Status) bool {
		a := findAgent(st, "worktree-agent-"+id)
		return a != nil && a.ChangedFiles == 1
	})
	c := d.client()
	_, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventSubagentStart, SessionID: "s", AgentID: id,
		AgentType: "reviewer", Cwd: wt})
	c.Close()
	if err != nil {
		t.Fatal(err)
	}
	st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
	a := findAgent(st, "reviewer #4f71")
	if a == nil || a.Branch != "worktree-agent-"+id || a.Session != "s" || a.Subagent != id || a.ChangedFiles != 1 {
		t.Fatalf("agents = %+v, want the worktree named reviewer #4f71", st.Agents)
	}
	n := 0
	for _, x := range st.Agents {
		if x.Subagent == id {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d rows for the worktree subagent, want 1: %+v", n, st.Agents)
	}
}

// TestClaudeCodeFilesNeverOverlap: in a main checkout that is itself an
// agent, with a Claude Code subagent worktree nested in it and the
// sandbox's placeholders in both it and another worktree, status shows
// only the real changes: no placeholder or nested worktree in any agent's
// changes or in an overlap.
func TestClaudeCodeFilesNeverOverlap(t *testing.T) {
	r := daemonRepo(t)
	r.Run(r.Dir, "checkout", "-q", "-b", "work")
	b := r.AddWorktree("agent-b", "feat/b")
	nested := filepath.Join(r.Dir, ".claude", "worktrees", "agent-a77")
	r.Run(r.Dir, "worktree", "add", "-q", "-b", "worktree-agent-a77", nested, "main")
	placeholders := []string{".bashrc", ".mcp.json", ".claude/settings.local.json", ".claude/agents"}
	for _, dir := range []string{r.Dir, b} {
		for _, p := range placeholders {
			r.Write(dir, p, "")
			if err := os.Chmod(filepath.Join(dir, p), 0o444); err != nil {
				t.Fatal(err)
			}
		}
	}
	r.Write(r.Dir, "main.go", "package main\n")
	r.Write(b, "b.go", "package b\n")
	r.Write(nested, "n.go", "package n\n")
	d := startDaemon(t, r, testPaths(t), nil)
	st := d.waitStatus(5*time.Second, "every agent's real change", func(st Status) bool {
		w, fb := findAgent(st, "work"), findAgent(st, "feat/b")
		return st.Ready && w != nil && fb != nil && w.ChangedFiles == 1 && fb.ChangedFiles == 1
	})
	for _, a := range st.Agents {
		for _, c := range a.Changes {
			if strings.HasPrefix(c.Path, ".claude") || slices.Contains(placeholders, c.Path) {
				t.Errorf("%s's changes hold %s", a.Name, c.Path)
			}
		}
	}
	if len(st.Overlaps) != 0 {
		t.Errorf("overlaps = %+v, want none", st.Overlaps)
	}
}
