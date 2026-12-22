package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// addAddFact returns ans's add_add fact, if any.
func addAddFact(ans CheckEdit) *Fact {
	for i := range ans.Facts {
		if ans.Facts[i].Kind == FactAddAdd {
			return &ans.Facts[i]
		}
	}
	return nil
}

// addAddRepo has two worktree agents, agent-a and agent-b, with agent-a
// having created src/Button.js in its worktree and the daemon (with
// enodia.enforce set first, unless empty) having seen it.
func addAddRepo(t *testing.T, enforce string) (a, b string, d *testDaemon) {
	t.Helper()
	gittest.Slow(t) // waits for the file event of agent-a's new file
	r := daemonRepo(t)
	if enforce != "" {
		r.Run(r.Dir, "config", "enodia.enforce", enforce)
	}
	a, b = realPath(t, r.AddWorktree("agent-a", "feat/a")), realPath(t, r.AddWorktree("agent-b", "feat/b"))
	d = startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })
	r.Write(a, "src/Button.js", "export function Button() {}\n")
	d.waitStatus(5*time.Second, "agent-a's new file", func(st Status) bool {
		for _, ag := range st.Agents {
			for _, c := range ag.Changes {
				if ag.Name == "feat/a" && c.Kind == "A" && c.Path == "src/Button.js" {
					return true
				}
			}
		}
		return false
	})
	return a, b, d
}

// readIn sends a Read by session's subagent working in cwd of a file
// elsewhere (another worktree's copy).
func readIn(t *testing.T, d *testDaemon, session, sub, cwd, path string) CheckEdit {
	t.Helper()
	c := d.client()
	defer c.Close()
	ans, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventPreToolUse, Tool: "Read",
		SessionID: session, AgentID: sub, AgentType: "general-purpose", Cwd: cwd, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

// TestAddAddBlockedOnce, with enodia.enforce at its default (once): a
// subagent in agent-b's worktree Writing src/Button.js, which agent-a's
// worktree has created, is blocked once before the Write, naming agent-a
// and its worktree; the retry goes through. Writing a file no other
// worktree has, or replacing its own file, is never blocked this way, and
// an Edit never is.
func TestAddAddBlockedOnce(t *testing.T) {
	_, b, d := addAddRepo(t, "")
	const s, sub = "sess", "a00000000000c0c2"
	if ans := hookCall(t, d, s, sub, "Write", "t1", b, "src/sections/hero.js"); ans.Decision != "" {
		t.Errorf("a file no other worktree has: %+v", ans)
	}
	ans := hookCall(t, d, s, sub, "Write", "t2", b, "src/Button.js")
	f := addAddFact(ans)
	if ans.Decision != DecisionBlock || f == nil || f.Agent.Name != "feat/a" || f.Change != "A" || !f.NeverRead ||
		f.ReadCurrent || f.Worktree != "../agent-a" || f.At == nil {
		t.Fatalf("agent-b's subagent creates agent-a's new file: %+v", ans)
	}
	if ans := edit(t, d, s, sub, "Write", "t3", b, "src/Button.js", "export const Button = 2;\n"); ans.Decision == DecisionBlock {
		t.Fatalf("the retry: %+v, want it to go through", ans)
	}
	// Now the file exists in agent-b's worktree: replacing it is not
	// creating it, and the merge check speaks for the conflict.
	if ans := hookCall(t, d, s, sub, "Write", "t4", b, "src/Button.js"); addAddFact(ans) != nil {
		t.Errorf("replacing its own copy: %+v", ans)
	}
	// Another subagent in the folder creating another file: told of the
	// sibling's new file (the shared-folder rule), never blocked.
	if ans := hookCall(t, d, s, "a00000000000d0d3", "Write", "t5", b, "src/Other.js"); ans.Decision == DecisionBlock || addAddFact(ans) != nil {
		t.Errorf("another new file: %+v", ans)
	}
	st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
	if c := st.Daemon.Counters; c.Blocks != 1 || c.Retries != 1 {
		t.Errorf("counters %+v, want one block and its retry", c)
	}
	if !strings.Contains(d.logs.String(), `PreToolUse Write "src/Button.js": add_add "feat/a" A "src/Button.js": current`) ||
		!strings.Contains(d.logs.String(), "-> block (enforce once)") {
		t.Errorf("the daemon log has no add_add block line:\n%s", d.logs.String())
	}
}

// TestAddAddReadFirstStillOnce: in once, a writer that has read agent-a's
// copy is still blocked once (the fact says it read it), as a warned edit
// into a conflict is.
func TestAddAddReadFirstStillOnce(t *testing.T) {
	a, b, d := addAddRepo(t, "")
	const s, sub = "sess", "a00000000000c0c2"
	readIn(t, d, s, sub, b, filepath.Join(a, "src/Button.js"))
	ans := hookCall(t, d, s, sub, "Write", "t1", b, "src/Button.js")
	if f := addAddFact(ans); ans.Decision != DecisionBlock || f == nil || f.NeverRead || !f.ReadCurrent {
		t.Fatalf("after reading agent-a's copy: %+v", ans)
	}
	if ans := hookCall(t, d, s, sub, "Write", "t2", b, "src/Button.js"); ans.Decision == DecisionBlock {
		t.Errorf("the retry: %+v", ans)
	}
}

// TestAddAddEnforce: strict blocks every Write creating the file until
// the writer has read agent-a's copy, and again once agent-a changes it;
// off never blocks, and says agent-a's new file as before.
func TestAddAddEnforce(t *testing.T) {
	for _, mode := range []string{"strict", "off"} {
		t.Run(mode, func(t *testing.T) {
			a, b, d := addAddRepo(t, mode)
			const s, sub = "sess", "a00000000000c0c2"
			first := hookCall(t, d, s, sub, "Write", "t1", b, "src/Button.js")
			second := hookCall(t, d, s, sub, "Write", "t2", b, "src/Button.js")
			switch mode {
			case "strict":
				if first.Decision != DecisionBlock || second.Decision != DecisionBlock || addAddFact(second) == nil || !addAddFact(second).Told {
					t.Fatalf("strict: %+v then %+v, want two blocks", first, second)
				}
				readIn(t, d, s, sub, b, filepath.Join(a, "src/Button.js"))
				if ans := hookCall(t, d, s, sub, "Write", "t3", b, "src/Button.js"); ans.Decision == DecisionBlock {
					t.Fatalf("strict, after reading agent-a's copy: %+v", ans)
				}
				// agent-a changes its copy: unread again.
				time.Sleep(20 * time.Millisecond)
				path := filepath.Join(a, "src/Button.js")
				if err := os.WriteFile(path, []byte("export function Button(label) {}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				later := time.Now().Add(time.Second)
				if err := os.Chtimes(path, later, later); err != nil {
					t.Fatal(err)
				}
				d.waitStatus(5*time.Second, "agent-a's change", func(Status) bool {
					return addAddFact(hookCall(t, d, s, sub, "Write", "t4", b, "src/Button.js")) != nil
				})
			case "off":
				if first.Decision != DecisionWarn || addAddFact(first) != nil || !strings.Contains(kinds(first), "created:feat/a") {
					t.Errorf("off: %+v, want agent-a's new file as a warning", first)
				}
				if second.Decision != "" {
					t.Errorf("off, again: %+v", second)
				}
			}
		})
	}
}

// TestAddAddClaimed: a Write creating a file another worktree's agent has
// claimed, and not created yet, is blocked once, in once and in strict
// alike (there is no copy to read); the retry goes through. A claim the
// writer's own agent holds never blocks it.
func TestAddAddClaimed(t *testing.T) {
	for _, mode := range []string{"once", "strict"} {
		t.Run(mode, func(t *testing.T) {
			a, b, d := addAddRepo(t, mode)
			c := d.client()
			mustClaim(t, c, ClaimRequest{Cwd: a, Paths: []string{filepath.Join(a, "src/Card.js")}})
			mustClaim(t, c, ClaimRequest{Cwd: b, Paths: []string{filepath.Join(b, "src/Mine.js")}})
			c.Close()
			const s, sub = "sess", "a00000000000c0c2"
			ans := hookCall(t, d, s, sub, "Write", "t1", b, "src/Card.js")
			if f := addAddFact(ans); ans.Decision != DecisionBlock || f == nil || f.Agent.Name != "feat/a" || f.Claim != ClaimExplicit || f.Change != "" {
				t.Fatalf("creating agent-a's claimed file: %+v", ans)
			}
			if ans := hookCall(t, d, s, sub, "Write", "t2", b, "src/Card.js"); ans.Decision == DecisionBlock {
				t.Errorf("the retry: %+v, want it to go through", ans)
			}
			if ans := hookCall(t, d, s, sub, "Write", "t3", b, "src/Mine.js"); ans.Decision != "" {
				t.Errorf("its own agent's claim: %+v", ans)
			}
		})
	}
}
