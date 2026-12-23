package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestReadsRemembered: a session agent's Read records the version of the
// file it is about to see, and its own confirmed Write the version it
// wrote; a call from no session, or of a missing file, records nothing.
// SessionEnd forgets them.
func TestReadsRemembered(t *testing.T) {
	dir := t.TempDir()
	repo := resolve(dir)
	path := filepath.Join(repo, "notes.txt")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	s := newStore(repo, "main", "v", 1, t0)
	key := markKey{repo, "notes.txt", hookID("s1", "a1")}
	read := func(session, agent, file string) {
		s.checkEdit(CheckEditRequest{Event: EventPreToolUse, Tool: "Read", SessionID: session, AgentID: agent, Cwd: repo, Path: filepath.Join(repo, file)}, t0)
	}

	read("", "", "notes.txt")
	read("s1", "a1", "missing.txt")
	if len(s.sub.reads) != 0 {
		t.Fatalf("reads with no session, or of a missing file: %+v", s.sub.reads)
	}
	read("s1", "a1", "notes.txt")
	v1, _ := statVersion(path)
	if r, ok := s.sub.reads[key]; !ok || r.ver != v1 {
		t.Fatalf("after a Read: %+v, want %+v", s.sub.reads, v1)
	}

	time.Sleep(10 * time.Millisecond) // a different modification time
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v2, _ := statVersion(path)
	if v2 == v1 {
		t.Fatal("the file's version did not change")
	}
	s.agentEvent(AgentEventRequest{Event: EventPostToolUse, Tool: "Write", ToolUseID: "t1", SessionID: "s1", AgentID: "a1", Cwd: repo, Path: path}, t0)
	if r := s.sub.reads[key]; r.ver != v2 {
		t.Errorf("after its own Write: %+v, want %+v", r.ver, v2)
	}

	s.agentEvent(AgentEventRequest{Event: EventSessionEnd, SessionID: "s1", Cwd: repo}, t0)
	if len(s.sub.reads) != 0 {
		t.Errorf("after SessionEnd: %+v", s.sub.reads)
	}
}

// unreadFact returns ans's unread fact, if any.
func unreadFact(ans CheckEdit) *Fact {
	for i := range ans.Facts {
		if ans.Facts[i].Kind == FactUnread {
			return &ans.Facts[i]
		}
	}
	return nil
}

// TestUnreadWriteBlocked: subagents sharing a folder. With enodia.enforce
// at once, a Write that replaces a file a sibling created, by a subagent
// that never read it, is blocked once, naming the sibling; the retry
// goes through. The sibling's next Write is blocked in turn (the file
// changed since it wrote it), until it reads the file. Edits, new files,
// and the writer's own files are never blocked this way.
func TestUnreadWriteBlocked(t *testing.T) {
	r := daemonRepo(t)
	dir := realPath(t, r.AddWorktree("shared", "feat/shared"))
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })
	const s, hero, pricing, faq = "sess", "a00000000000b0b1", "a00000000000c0c2", "a00000000000d0d3"
	const file = "src/components/Button.js"

	if ans := edit(t, d, s, hero, "Write", "t1", dir, file, "export function Button() {}\n"); ans.Decision != "" {
		t.Fatalf("hero creates the Button: %+v", ans)
	}
	if ans := edit(t, d, s, hero, "Write", "t2", dir, file, "export function Button(label) {}\n"); ans.Decision != "" {
		t.Errorf("hero rewrites its own file: %+v", ans)
	}
	ans := hookCall(t, d, s, pricing, "Write", "t3", dir, file)
	u := unreadFact(ans)
	if ans.Decision != DecisionBlock || u == nil || u.Agent.Subagent != hero || !u.NeverRead || u.Change != "A" || !u.InFolder || !u.ThisSession {
		t.Fatalf("pricing writes the Button it never read: %+v", ans)
	}
	if ans := edit(t, d, s, pricing, "Write", "t4", dir, file, "export function Button({label}) {}\n"); ans.Decision == DecisionBlock {
		t.Fatalf("pricing's retry: %+v, want it to go through", ans)
	}
	time.Sleep(5 * time.Millisecond)
	ans = hookCall(t, d, s, hero, "Write", "t5", dir, file)
	if u := unreadFact(ans); ans.Decision != DecisionBlock || u == nil || u.Agent.Subagent != pricing || u.NeverRead {
		t.Fatalf("hero writes again after pricing changed it: %+v", ans)
	}
	hookCall(t, d, s, hero, "Read", "", dir, file)
	if ans := edit(t, d, s, hero, "Write", "t6", dir, file, "export function Button({label, href}) {}\n"); ans.Decision == DecisionBlock {
		t.Errorf("hero writes after reading it: %+v", ans)
	}
	// An Edit is Claude Code's to check: never blocked this way.
	if ans := hookCall(t, d, s, faq, "Edit", "t7", dir, file); ans.Decision == DecisionBlock {
		t.Errorf("faq edits it unread: %+v, want no block", ans)
	}
	// A new file is never blocked.
	if ans := hookCall(t, d, s, faq, "Write", "t8", dir, "src/sections/faq.js"); ans.Decision == DecisionBlock {
		t.Errorf("faq creates its section: %+v", ans)
	}
	st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
	if c := st.Daemon.Counters; c.Blocks != 2 || c.Retries < 1 {
		t.Errorf("counters %+v, want 2 blocks and pricing's retry", c)
	}
	if !strings.Contains(d.logs.String(), `PreToolUse Write "src/components/Button.js": unread "general-purpose #b0b1" A "src/components/Button.js": current`) {
		t.Errorf("the daemon log has no unread line:\n%s", d.logs.String())
	}
}

// TestUnreadWriteEnforce: strict blocks every Write over the unread
// change until the writer reads the file; off never blocks, and says the
// sibling's change as before.
func TestUnreadWriteEnforce(t *testing.T) {
	for _, mode := range []string{"strict", "off"} {
		t.Run(mode, func(t *testing.T) {
			r := daemonRepo(t)
			r.Run(r.Dir, "config", "enodia.enforce", mode)
			dir := realPath(t, r.AddWorktree("shared", "feat/shared"))
			d := startDaemon(t, r, testPaths(t), nil)
			d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })
			const s, hero, pricing = "sess", "a00000000000b0b1", "a00000000000c0c2"
			edit(t, d, s, hero, "Write", "t1", dir, "tokens.css", ":root {}\n")
			first := hookCall(t, d, s, pricing, "Write", "t2", dir, "tokens.css")
			second := hookCall(t, d, s, pricing, "Write", "t3", dir, "tokens.css")
			switch mode {
			case "strict":
				if first.Decision != DecisionBlock || second.Decision != DecisionBlock || unreadFact(second) == nil || !unreadFact(second).Told {
					t.Errorf("strict: %+v then %+v, want two blocks", first, second)
				}
				hookCall(t, d, s, pricing, "Read", "", dir, "tokens.css")
				if ans := hookCall(t, d, s, pricing, "Write", "t4", dir, "tokens.css"); ans.Decision == DecisionBlock {
					t.Errorf("strict, after reading: %+v", ans)
				}
			case "off":
				if first.Decision != DecisionWarn || unreadFact(first) != nil || len(first.Facts) != 1 || first.Facts[0].Kind != FactCreated {
					t.Errorf("off: %+v, want the sibling's new file as a warning", first)
				}
				if second.Decision != "" {
					t.Errorf("off, again: %+v", second)
				}
			}
		})
	}
}

// TestBashReads: a Bash command's reads are answered as Reads. A file a
// sibling changed is warned about (once), folders and missing files are
// left out, the command is never blocked, and a file read through Bash
// counts as read, so writing it is not blocked as unread.
func TestBashReads(t *testing.T) {
	r := daemonRepo(t)
	dir := realPath(t, r.AddWorktree("shared", "feat/shared"))
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })
	const s, hero, pricing = "sess", "a00000000000b0b1", "a00000000000c0c2"
	edit(t, d, s, hero, "Write", "t1", dir, "src/Button.js", "export function Button() {}\n")
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("quiet\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bash := func(reads ...string) CheckEdit {
		t.Helper()
		c := d.client()
		defer c.Close()
		var abs []string
		for _, f := range reads {
			abs = append(abs, filepath.Join(dir, f))
		}
		ans, err := c.CheckEdit(CheckEditRequest{Harness: "claude-code", Event: EventPreToolUse, Tool: "Bash", ToolUseID: "b1",
			SessionID: s, AgentID: pricing, AgentType: "general-purpose", Cwd: dir, Reads: abs})
		if err != nil {
			t.Fatal(err)
		}
		return ans
	}
	if ans := bash("src", "missing.js"); ans.Decision != "" || len(ans.Facts) != 0 {
		t.Errorf("a folder and a missing file: %+v", ans)
	}
	ans := bash("notes.md", "src/Button.js")
	if ans.Decision != DecisionWarn || len(ans.Facts) != 1 || ans.Facts[0].Kind != FactCreated || ans.Facts[0].File != "src/Button.js" ||
		ans.Facts[0].Agent.Subagent != hero {
		t.Fatalf("pricing cats the Button: %+v", ans)
	}
	if ans := bash("src/Button.js"); ans.Decision != "" {
		t.Errorf("again: %+v, want nothing (told)", ans)
	}
	if ans := hookCall(t, d, s, pricing, "Write", "t2", dir, "src/Button.js"); ans.Decision == DecisionBlock {
		t.Errorf("pricing writes the Button it read through Bash: %+v", ans)
	}
	if !strings.Contains(d.logs.String(), `PreToolUse Bash read "src/Button.js": created "general-purpose #b0b1" A "src/Button.js": current -> warn`) {
		t.Errorf("the daemon log has no Bash read line:\n%s", d.logs.String())
	}
}
