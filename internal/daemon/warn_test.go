package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// conflictRepo has two agents whose uncommitted work conflicts in
// shared.go, and a daemon (with enodia.enforce set first, unless empty)
// that has reported the conflict.
func conflictRepo(t *testing.T, enforce string) (*gittest.Repo, string, string, *testDaemon) {
	t.Helper()
	r := daemonRepo(t)
	if enforce != "" {
		r.Run(r.Dir, "config", "enodia.enforce", enforce)
	}
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	r.Write(b, "shared.go", lines12(map[int]string{4: "B"}))
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "the conflict", func(st Status) bool { return len(st.Conflicts) == 1 })
	return r, a, b, d
}

// call sends one hook call from a session in dir about dir's shared.go.
func call(t *testing.T, d *testDaemon, session, tool, dir string) CheckEdit {
	t.Helper()
	c := d.client()
	defer c.Close()
	ans, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventPreToolUse, Tool: tool, SessionID: session,
		Cwd: dir, Path: filepath.Join(dir, "shared.go")})
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

// kinds lists the facts said, as kind:agent, with "(told)" for repeats.
func kinds(ans CheckEdit) string {
	var out []string
	for _, f := range ans.Facts {
		s := f.Kind + ":" + f.Agent.Name
		if f.Told {
			s += "(told)"
		}
		out = append(out, s)
	}
	return ans.Decision + " [" + strings.Join(out, " ") + "]"
}

func agentCounters(st Status, name string) Counters {
	for _, a := range st.Agents {
		if a.Name == name {
			return a.Counters
		}
	}
	return Counters{}
}

// TestWarnAndBlockOnce, with enodia.enforce at its default (once): B
// reading the shared file is warned, with the conflict confirmed by the
// re-check; reading it again says nothing new. B's first edit is still
// blocked once, repeating the conflict it was warned about (agents carry
// on past a Read's warning), and its retry goes ahead. A, never told, is
// blocked at its first edit, with the facts as the reason; its retry goes
// through. Status counts all of it, and the daemon
// log has a line per decision.
func TestWarnAndBlockOnce(t *testing.T) {
	_, a, b, d := conflictRepo(t, "")

	ans := call(t, d, "session-b", "Read", b)
	if ans.Decision != DecisionWarn || ans.Enforce != "once" || len(ans.Facts) == 0 || ans.Facts[0].Kind != FactConflict ||
		ans.Facts[0].Agent.Name != "feat/a" || ans.Facts[0].Conflict != "content" || ans.Facts[0].Worktree != "../agent-a" {
		t.Fatalf("B reads shared.go: %s %+v", kinds(ans), ans.Facts)
	}
	if !strings.Contains(kinds(ans), "changing:feat/a") {
		t.Errorf("B's warning lacks A's change: %s", kinds(ans))
	}
	if ans = call(t, d, "session-b", "Read", b); ans.Decision != "" || len(ans.Facts) != 0 {
		t.Errorf("B reads again: %s, want nothing new", kinds(ans))
	}
	ans = call(t, d, "session-b", "Edit", b)
	if ans.Decision != DecisionBlock || len(ans.Facts) != 1 || ans.Facts[0].Kind != FactConflict || !ans.Facts[0].Told {
		t.Errorf("B edits after the warning: %s %+v, want a block repeating the told conflict", kinds(ans), ans.Facts)
	}
	if ans = call(t, d, "session-b", "Edit", b); ans.Decision != "" {
		t.Errorf("B retries: %s, want it to go ahead", kinds(ans))
	}

	ans = call(t, d, "session-a", "Edit", a)
	if ans.Decision != DecisionBlock || ans.Facts[0].Kind != FactConflict || ans.Facts[0].Agent.Name != "feat/b" {
		t.Fatalf("A edits, never told: %s, want a block", kinds(ans))
	}
	if ans = call(t, d, "session-a", "Edit", a); ans.Decision != "" {
		t.Errorf("A retries: %s, want it to go through", kinds(ans))
	}
	if ans = call(t, d, "session-a", "Write", a); ans.Decision != "" {
		t.Errorf("A writes again: %s, want nothing", kinds(ans))
	}
	// Another subagent of A's session is another listener: it is blocked too.
	c := d.client()
	sub, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventPreToolUse, Tool: "Edit", SessionID: "session-a",
		AgentID: "sub1", Cwd: a, Path: filepath.Join(a, "shared.go")})
	c.Close()
	if err != nil || sub.Decision != DecisionBlock {
		t.Errorf("a subagent of A's session: %s, %v; want a block", kinds(sub), err)
	}

	st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
	if got, want := agentCounters(st, "feat/a"), (Counters{Blocks: 2, Retries: 1}); got != want {
		t.Errorf("feat/a counters = %+v, want %+v", got, want)
	}
	if got, want := agentCounters(st, "feat/b"), (Counters{Warnings: 1, Blocks: 1, Retries: 1, EditsAfterWarning: 1}); got != want {
		t.Errorf("feat/b counters = %+v, want %+v", got, want)
	}
	if want := (Counters{Warnings: 1, Blocks: 3, Retries: 2, EditsAfterWarning: 1}); st.Daemon.Counters != want || st.Daemon.Enforce != "once" {
		t.Errorf("daemon: enforce %q, counters %+v; want once, %+v", st.Daemon.Enforce, st.Daemon.Counters, want)
	}
	logs := d.logs.String()
	for _, want := range []string{
		`hook: session-b/main (agent "feat/b") PreToolUse Read "shared.go": conflict "feat/a" content "shared.go": current;`,
		`hook: session-a/main (agent "feat/a") PreToolUse Edit "shared.go": conflict "feat/b" content "shared.go": current`,
		"-> block (enforce once)", "-> warn (enforce once)",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("daemon log lacks %q:\n%s", want, logs)
		}
	}
}

// TestEnforceModes: off never blocks, warning instead; strict blocks every
// edit of the file while the conflict lasts, repeating the conflict.
func TestEnforceModes(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		_, a, _, d := conflictRepo(t, "off")
		if ans := call(t, d, "s", "Edit", a); ans.Decision != DecisionWarn || ans.Enforce != "off" || ans.Facts[0].Kind != FactConflict {
			t.Errorf("first edit: %s, want a warning that leads with the conflict", kinds(ans))
		}
		if ans := call(t, d, "s", "Edit", a); ans.Decision != "" {
			t.Errorf("second edit: %s, want nothing", kinds(ans))
		}
		if st := d.waitStatus(time.Second, "status", func(Status) bool { return true }); st.Daemon.Counters.Blocks != 0 {
			t.Errorf("off blocked: %+v", st.Daemon.Counters)
		}
	})
	t.Run("strict", func(t *testing.T) {
		_, a, b, d := conflictRepo(t, "strict")
		if ans := call(t, d, "s", "Edit", a); ans.Decision != DecisionBlock || ans.Facts[0].Told {
			t.Errorf("first edit: %s, want a block", kinds(ans))
		}
		ans := call(t, d, "s", "Edit", a)
		if ans.Decision != DecisionBlock || len(ans.Facts) != 1 || !ans.Facts[0].Told || ans.Enforce != "strict" {
			t.Errorf("second edit: %s, want a block repeating the told conflict", kinds(ans))
		}
		// Warned at the Read, B is still blocked at its edit.
		if ans := call(t, d, "t", "Read", b); ans.Decision != DecisionWarn {
			t.Errorf("B reads: %s, want a warning", kinds(ans))
		}
		if ans := call(t, d, "t", "Edit", b); ans.Decision != DecisionBlock {
			t.Errorf("B edits after the warning: %s, want a block", kinds(ans))
		}
		st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
		if want := (Counters{Warnings: 1, Blocks: 3, Retries: 1}); st.Daemon.Counters != want {
			t.Errorf("counters = %+v, want %+v", st.Daemon.Counters, want)
		}
	})
}

// TestCleanOverlapNeverBlocked: two agents changing different lines of
// one file is a warning in every mode, never a block.
func TestCleanOverlapNeverBlocked(t *testing.T) {
	for _, mode := range []string{"off", "once", "strict"} {
		t.Run(mode, func(t *testing.T) {
			r := daemonRepo(t)
			r.Run(r.Dir, "config", "enodia.enforce", mode)
			a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
			r.Write(a, "shared.go", lines12(map[int]string{2: "A"}))
			r.Write(b, "shared.go", lines12(map[int]string{10: "B"}))
			d := startDaemon(t, r, testPaths(t), nil)
			d.waitStatus(5*time.Second, "the overlap, checked clean", func(st Status) bool {
				return len(st.Overlaps) == 1 && st.Daemon.LastCheck != nil && len(st.Conflicts) == 0
			})
			for i, tool := range []string{"Edit", "Edit", "Write", "NotebookEdit"} {
				ans := call(t, d, "s", tool, a)
				if ans.Decision == DecisionBlock {
					t.Fatalf("%s %d: blocked a clean overlap: %s", tool, i, kinds(ans))
				}
				if i == 0 && (ans.Decision != DecisionWarn || !strings.Contains(kinds(ans), "changing:feat/b")) {
					t.Errorf("first edit: %s, want a warning that feat/b is changing the file", kinds(ans))
				}
			}
		})
	}
}

// TestRecheckBeforeActing: a stored conflict whose inputs changed since
// the merge check (the agent edited the file again, within the debounce)
// is neither blocked nor mentioned; the daemon asks for a snapshot now,
// and once the conflict is checked again it is blocked. A conflict
// resolved since the check (the agent's copy is back to the base) is
// neither blocked nor mentioned either.
func TestRecheckBeforeActing(t *testing.T) {
	gittest.Slow(t) // acts within the debounce window after a file event
	r, a, b, d := conflictRepo(t, "")

	r.Write(a, "shared.go", lines12(map[int]string{4: "A2"})) // still conflicts, but not what was merged
	start := time.Now()
	ans := call(t, d, "s", "Edit", a)
	if ans.Decision == DecisionBlock || strings.Contains(kinds(ans), "conflict") {
		t.Fatalf("edit right after A's change: %s, want no block and no conflict", kinds(ans))
	}
	if !strings.Contains(kinds(ans), "changing:feat/b") {
		t.Errorf("the warning should still say feat/b is changing the file: %s", kinds(ans))
	}
	if !strings.Contains(d.logs.String(), `conflict "feat/b" content "shared.go": feat/a's copy changed`) {
		t.Errorf("daemon log lacks the stale re-check:\n%s", d.logs)
	}
	// The conflict comes back with A2's blob; it was never told, so the
	// next edit is blocked.
	var blocked time.Duration
	for deadline := time.Now().Add(5 * time.Second); ; {
		if ans = call(t, d, "s", "Edit", a); ans.Decision == DecisionBlock {
			blocked = time.Since(start)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no block within 5 s of the re-check; last answer %s\nlog:\n%s", kinds(ans), d.logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("confirmed again and blocked %s after the change", blocked.Round(time.Millisecond))

	// Resolved: B goes back to the base version; B is never blocked or
	// told about the conflict, though the stored result still has it.
	r.Write(b, "shared.go", lines12(nil))
	if ans := call(t, d, "u", "Edit", b); ans.Decision == DecisionBlock || strings.Contains(kinds(ans), "conflict") {
		t.Errorf("B edits after resolving: %s, want no block and no conflict", kinds(ans))
	}
}

// TestBaseConflictBlocked: a conflict with the base branch (feat/a vs
// main) is a confirmed conflict like any other, re-checked against the
// base's tip.
func TestBaseConflictBlocked(t *testing.T) {
	gittest.Slow(t) // waits for the base branch's file event
	r := daemonRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.Write(a, "shared.go", lines12(map[int]string{4: "A"}))
	d := startDaemon(t, r, testPaths(t), nil)
	r.Write(r.Dir, "shared.go", lines12(map[int]string{4: "main"}))
	r.Commit(r.Dir, "main moves on")
	d.waitStatus(5*time.Second, "feat/a vs main", func(st Status) bool { return len(st.Conflicts) == 1 && st.Conflicts[0].B.Base })
	ans := call(t, d, "s", "Edit", a)
	if ans.Decision != DecisionBlock || len(ans.Facts) != 1 || !ans.Facts[0].Agent.Base || ans.Facts[0].Agent.Name != "main" || ans.Facts[0].Worktree != "" {
		t.Errorf("A edits: %s %+v, want a block naming main", kinds(ans), ans.Facts)
	}
}

// TestRoster: a session that starts gets a roster of what other agents
// are changing; one that resumes is told nothing again; compact and clear
// start it over; a subagent gets its own. A Read of a file the roster
// listed says nothing new.
func TestRoster(t *testing.T) {
	r := daemonRepo(t)
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	r.Write(a, "api/one.go", "package api\n")
	r.Write(a, "shared.go", lines12(map[int]string{2: "A"}))
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "A's changes", func(st Status) bool {
		return len(st.Agents) == 2 && st.Agents[0].Name == "feat/a" && st.Agents[0].ChangedFiles == 2
	})
	start := func(event, source, agent string) CheckEdit {
		t.Helper()
		c := d.client()
		defer c.Close()
		ans, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: event, Source: source, SessionID: "s", AgentID: agent, Cwd: b})
		if err != nil {
			t.Fatal(err)
		}
		return ans
	}
	files := func(ans CheckEdit) string {
		var out []string
		for _, e := range ans.Roster {
			for _, f := range e.Files {
				out = append(out, e.Agent.Name+":"+f.Kind+":"+f.File)
			}
		}
		return ans.Decision + " " + strings.Join(out, " ")
	}

	ans := start(EventSessionStart, "startup", "")
	if len(ans.Roster) != 1 || ans.Roster[0].Agent.Name != "feat/a" || ans.Roster[0].Worktree != "../agent-a" ||
		!strings.Contains(files(ans), "feat/a:changing:shared.go") || !strings.Contains(files(ans), "feat/a:created:api/one.go") {
		t.Fatalf("startup roster: %s", files(ans))
	}
	if ans := start(EventSessionStart, "resume", ""); ans.Decision != "" || len(ans.Roster) != 0 {
		t.Errorf("resume: %s, want nothing again", files(ans))
	}
	if ans := call(t, d, "s", "Read", b); ans.Decision != "" {
		t.Errorf("Read of a file the roster listed: %s, want nothing new", kinds(ans))
	}
	if ans := start(EventSubagentStart, "", "sub1"); ans.Decision != DecisionWarn || len(ans.Roster) != 1 {
		t.Errorf("subagent start: %s, want its own roster", files(ans))
	}
	for _, source := range []string{SourceCompact, SourceClear} {
		if ans := start(EventSessionStart, source, ""); ans.Decision != DecisionWarn || len(ans.Roster) != 1 {
			t.Errorf("%s: %s, want the roster again", source, files(ans))
		}
	}
	// Agent A's own session is not told about its own files.
	c := d.client()
	own, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventSessionStart, Source: "startup", SessionID: "sa", Cwd: a})
	c.Close()
	if err != nil || len(own.Roster) != 0 {
		t.Errorf("A's own roster: %+v, %v", own.Roster, err)
	}
	if st := d.waitStatus(time.Second, "status", func(Status) bool { return true }); agentCounters(st, "feat/b").Warnings != 4 {
		t.Errorf("feat/b warnings = %+v, want 4 rosters", agentCounters(st, "feat/b"))
	}
}

// TestBadEnforceStopsDaemon: any enodia.enforce but off, once or strict
// stops the daemon before it serves.
func TestBadEnforceStopsDaemon(t *testing.T) {
	r := daemonRepo(t)
	r.Run(r.Dir, "config", "enodia.enforce", "always")
	paths := testPaths(t)
	err := Run(context.Background(), Options{Dir: r.Dir, Git: r.Git(), Paths: &paths})
	if err == nil || !strings.Contains(err.Error(), `enodia.enforce is "always"`) {
		t.Fatalf("Run = %v, want an error about enodia.enforce", err)
	}
}
