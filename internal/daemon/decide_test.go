package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/merge"
)

// TestDecide: every row of the decision table, in each enforce mode.
func TestDecide(t *testing.T) {
	conflict := func(told bool) item {
		return item{fact: Fact{Kind: FactConflict, File: "f"}, key: factKey{FactConflict, "a\x00b", "f"}, told: told}
	}
	// The driver keeps both sides of it: told, never blocked.
	additive := func(told bool) item {
		it := conflict(told)
		it.fact.Conflict = "additive"
		return it
	}
	changing := func(told bool) item {
		return item{fact: Fact{Kind: FactChanging, File: "f"}, key: factKey{FactChanging, "b", "f"}, told: told}
	}
	claimed := func(told bool) item {
		return item{fact: Fact{Kind: FactClaimed, File: "f"}, key: factKey{FactClaimed, "b", "f"}, told: told}
	}
	// Gathered only for a Write, and never in off (so the off column is
	// what decide would do if one came anyway: warn).
	unread := func(told bool) item {
		return item{fact: Fact{Kind: FactUnread, File: "f"}, key: factKey{FactUnread, "b", "f\x00t"}, told: told}
	}
	// blocked marks a told blocking fact as having blocked an edit of the
	// listener's already: the retry.
	blocked := func(it item) item { it.blockedOn = true; return it }
	type want struct{ off, once, strict string } // decision and how many facts are said, e.g. "block/2"
	rows := []struct {
		name  string
		tools []string
		items []item
		want  want
	}{
		{"read, untold facts", []string{"Read"}, []item{conflict(false), changing(false)}, want{"warn/2", "warn/2", "warn/2"}},
		{"read, a told conflict and an untold claim", []string{"Read"}, []item{conflict(true), claimed(false)}, want{"warn/1", "warn/1", "warn/1"}},
		{"read, nothing new", []string{"Read"}, []item{conflict(true), changing(true)}, want{"/0", "/0", "/0"}},
		{"read, no facts", []string{"Read"}, nil, want{"/0", "/0", "/0"}},
		{"edit, untold conflict", []string{"Edit", "Write", "NotebookEdit"}, []item{conflict(false), changing(false)},
			want{"warn/2", "block/2", "block/2"}},
		{"edit, conflict told at a Read, never blocked", []string{"Edit", "Write", "NotebookEdit"}, []item{conflict(true), changing(true)},
			want{"/0", "block/1", "block/1"}},
		{"edit, told conflict that blocked an edit (the retry)", []string{"Edit", "Write", "NotebookEdit"}, []item{blocked(conflict(true)), changing(true)},
			want{"/0", "/0", "block/1"}},
		{"edit, conflict told at a Read and an untold change", []string{"Edit"}, []item{conflict(true), changing(false)},
			want{"warn/1", "block/2", "block/2"}},
		{"edit, the retry, with an untold change", []string{"Edit"}, []item{blocked(conflict(true)), changing(false)},
			want{"warn/1", "warn/1", "block/2"}},
		{"edit, untold additive conflict", []string{"Edit", "Write"}, []item{additive(false)}, want{"warn/1", "warn/1", "warn/1"}},
		{"edit, told additive conflict", []string{"Edit", "Write"}, []item{additive(true)}, want{"/0", "/0", "/0"}},
		{"edit, additive beside a real conflict", []string{"Edit"}, []item{additive(false), conflict(false)},
			want{"warn/2", "block/2", "block/2"}},
		{"edit, other untold facts", []string{"Edit", "Write", "NotebookEdit"}, []item{changing(false), claimed(false)},
			want{"warn/2", "warn/2", "warn/2"}},
		{"edit, only told facts", []string{"Edit"}, []item{changing(true), claimed(true)}, want{"/0", "/0", "/0"}},
		{"edit, no facts", []string{"Edit"}, nil, want{"/0", "/0", "/0"}},
		{"write over a sibling's unread change", []string{"Write"}, []item{unread(false), changing(false)},
			want{"warn/2", "block/2", "block/2"}},
		{"write, unread already told (the retry)", []string{"Write"}, []item{blocked(unread(true)), changing(true)},
			want{"/0", "/0", "block/1"}},
		{"other tools never decide", []string{"Bash", "Grep", ""}, []item{conflict(false)}, want{"/0", "/0", "/0"}},
	}
	for _, row := range rows {
		for _, tool := range row.tools {
			for mode, w := range map[string]string{"off": row.want.off, "once": row.want.once, "strict": row.want.strict} {
				d, say := decide(tool, mode, row.items)
				if got := fmt.Sprintf("%s/%d", d, len(say)); got != w {
					t.Errorf("%s, %s, enforce %s: %s, want %s", row.name, tool, mode, got, w)
				}
				if d == DecisionBlock && !blocks(say[0].fact.Kind) {
					t.Errorf("%s, %s, enforce %s: a block that does not lead with what blocks it: %+v", row.name, tool, mode, say)
				}
			}
		}
	}
}

// TestMemory: no fact is told twice; a fact gone for 30 s is forgotten,
// so it is told again when it comes back; a shorter gap is not; clear
// and compact reset a session and its subagents, and no one else.
func TestMemory(t *testing.T) {
	m := newMemory()
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	k := factKey{FactConflict, "a\x00b", "f"}
	main, sub, other := listenerKey{"s1", ""}, listenerKey{"s1", "agent1"}, listenerKey{"s2", ""}
	m.note(map[factKey]bool{k: true}, t0)
	for _, lk := range []listenerKey{main, sub, other} {
		m.listener(lk, t0).told[k] = true
	}
	if !m.told(m.listener(main, t0), k, t0) {
		t.Fatal("not told after telling")
	}

	// Gone for 10 s, then back: still told.
	m.note(map[factKey]bool{}, t0.Add(time.Second))
	if !m.told(m.listener(main, t0), k, t0.Add(10*time.Second)) {
		t.Error("forgotten after 9 s gone")
	}
	m.note(map[factKey]bool{k: true}, t0.Add(11*time.Second))
	if !m.told(m.listener(main, t0), k, t0.Add(12*time.Second)) {
		t.Error("a fact back after 10 s was forgotten")
	}

	// Gone for 30 s with no result in between: forgotten when asked.
	m.note(map[factKey]bool{}, t0.Add(20*time.Second))
	if m.told(m.listener(main, t0), k, t0.Add(50*time.Second)) {
		t.Error("still told after 30 s gone")
	}
	// Back after that long: told again, to everyone.
	m.note(map[factKey]bool{k: true}, t0.Add(51*time.Second))
	for _, lk := range []listenerKey{main, sub, other} {
		if m.told(m.listener(lk, t0), k, t0.Add(52*time.Second)) {
			t.Errorf("%s still told a fact that came back after 31 s", lk)
		}
		m.listener(lk, t0).told[k] = true
	}

	m.resetSession("s1")
	for lk, want := range map[listenerKey]bool{main: false, sub: false, other: true} {
		if got := m.told(m.listener(lk, t0), k, t0.Add(53*time.Second)); got != want {
			t.Errorf("after resetting s1, %s told = %v, want %v", lk, got, want)
		}
	}

	// Counters: per agent and in total; a caller in no agent's worktree
	// counts in the total only.
	m.count("/wt/a", func(c *Counters) { c.Blocks++ })
	m.count("", func(c *Counters) { c.Warnings++ })
	if m.total != (Counters{Warnings: 1, Blocks: 1}) || *m.counters["/wt/a"] != (Counters{Blocks: 1}) || len(m.counters) != 1 {
		t.Errorf("counters: total %+v, per agent %v", m.total, m.counters)
	}

	// Snapshot requests are limited per agent.
	if due := m.dueRefresh([]string{"/wt/a", "/wt/b"}, t0); len(due) != 2 {
		t.Errorf("first refresh: %v", due)
	}
	if due := m.dueRefresh([]string{"/wt/a"}, t0.Add(100*time.Millisecond)); len(due) != 0 {
		t.Errorf("refresh again within %s: %v", refreshEvery, due)
	}
	if due := m.dueRefresh([]string{"/wt/a"}, t0.Add(refreshEvery)); len(due) != 1 {
		t.Errorf("refresh after %s: %v", refreshEvery, due)
	}
}

// TestHashWorktreeFile: the in-process hash is git's blob ID, for regular
// files and symlinks, in SHA-1; missing files and folders have no blob;
// special files, files reached through a symlinked folder and paths out
// of the worktree cannot be checked; a FIFO is never waited on.
func TestHashWorktreeFile(t *testing.T) {
	r := gittest.NewRepo(t)
	root := resolve(r.Dir)
	r.Write(root, "dir/a.go", "package a\n")
	r.Write(root, "empty", "")
	if err := os.Symlink("dir/a.go", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dir", filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	r.Run(root, "add", "-A")
	for _, f := range []string{"dir/a.go", "empty", "link"} {
		got := hashWorktreeFile(root, f, 40)
		want := r.Run(root, "rev-parse", ":"+f)
		if !got.ok || !got.exists || got.blob != want || got.link != (f == "link") {
			t.Errorf("%s: %+v, want blob %s", f, got, want)
		}
	}
	for _, f := range []string{"missing.go", "dir/missing/x.go", "dir/a.go/x", "dir"} {
		if got := hashWorktreeFile(root, f, 40); !got.ok || got.exists {
			t.Errorf("%s: %+v, want no file", f, got)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Write(root, "big", strings.Repeat("x", maxHashBytes+1))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, f := range []string{"fifo", "dirlink/a.go", "../outside", "dir/../empty", "", "big"} {
			if got := hashWorktreeFile(root, f, 40); got.ok {
				t.Errorf("%q: %+v, want cannot tell", f, got)
			}
		}
		if got := hashWorktreeFile(root, "empty", 64); !got.ok || len(got.blob) != 64 {
			t.Errorf("SHA-256: %+v", got)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hashing a FIFO blocked")
	}
}

// TestHeadCommit: HEAD and the base's tip read from files match git, for
// the main checkout and a linked worktree, loose refs, packed refs and a
// detached HEAD.
func TestHeadCommit(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "f", "1\n")
	r.Commit(r.Dir, "one")
	a := r.AddWorktree("agent-a", "feat/a")
	r.Write(a, "f", "2\n")
	r.Commit(a, "two")
	common := resolve(r.Run(r.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	check := func(what string) {
		t.Helper()
		for _, dir := range []string{r.Dir, a} {
			gitDir, err := gitDirOf(resolve(dir))
			if err != nil {
				t.Fatal(err)
			}
			got, err := headCommit(gitDir, common)
			if want := r.Run(dir, "rev-parse", "HEAD"); err != nil || got != want {
				t.Errorf("%s, %s: HEAD = %s, %v; want %s", what, dir, got, err, want)
			}
		}
		for _, name := range []string{"main", "refs/heads/main", "feat/a", r.Run(r.Dir, "rev-parse", "main")} {
			got, err := revCommit(common, name)
			if want := r.Run(r.Dir, "rev-parse", name+"^{commit}"); err != nil || got != want {
				t.Errorf("%s: %s = %s, %v; want %s", what, name, got, err, want)
			}
		}
	}
	check("loose refs")
	r.Run(r.Dir, "pack-refs", "--all")
	check("packed refs")
	r.Run(a, "checkout", "-q", "--detach", "HEAD~1")
	check("detached")
	if _, err := revCommit(common, "no-such-branch"); err == nil {
		t.Error("an unknown base resolved")
	}
	for _, ref := range []string{"refs/../../etc/passwd", "HEAD", "refs/heads//x", "refs/heads/a\\b"} {
		if validRefName(ref) {
			t.Errorf("validRefName(%q) = true", ref)
		}
	}
}

// TestRecheckConflict: a conflict is current only while both files and
// both HEADs (or the base's tip) are what was merged.
func TestRecheckConflict(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "f", "base\n")
	r.Commit(r.Dir, "base")
	a := resolve(r.AddWorktree("agent-a", "feat/a"))
	b := resolve(r.AddWorktree("agent-b", "feat/b"))
	r.Write(a, "f", "A\n")
	common := resolve(r.Run(r.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	gitA, _ := gitDirOf(a)
	gitB, _ := gitDirOf(b)
	headA, headB := r.Run(a, "rev-parse", "HEAD"), r.Run(b, "rev-parse", "HEAD")
	blob := func(dir string) merge.Entry { return merge.Entry{Mode: "100644", Blob: r.Run(dir, "hash-object", "f")} }
	r.Write(b, "f", "B\n")
	check := conflictCheck{sides: []sideCheck{
		{name: "feat/a", root: a, gitDir: gitA, head: headA, file: "f", entry: blob(a)},
		{name: "feat/b", root: b, gitDir: gitB, head: headB, file: "f", entry: blob(b)},
	}}
	current := func(c conflictCheck) (bool, string) { return newRechecker(common, "main").conflict(c) }
	if ok, why := current(check); !ok {
		t.Fatalf("unchanged: stale (%s)", why)
	}
	r.Write(b, "f", "B2\n")
	if ok, why := current(check); ok || why != "feat/b's copy changed" {
		t.Errorf("B's file changed: %v, %q", ok, why)
	}
	r.Write(b, "f", "B\n")
	r.Commit(b, "b commits the same content") // the file matches, but HEAD moved
	if ok, why := current(check); ok || why != "feat/b's HEAD moved" {
		t.Errorf("B committed: %v, %q", ok, why)
	}

	// Against the base: its tip must be the one merged.
	tip := r.Run(r.Dir, "rev-parse", "main")
	base := conflictCheck{sides: check.sides[:1], baseName: "main", baseTip: tip}
	if ok, why := current(base); !ok {
		t.Fatalf("base unchanged: stale (%s)", why)
	}
	r.Write(r.Dir, "g", "x\n")
	r.Commit(r.Dir, "main moves")
	if ok, why := current(base); ok || why != "main moved" {
		t.Errorf("main moved: %v, %q", ok, why)
	}

	// A side with no file in the merge: current while there is none.
	r.Remove(a, "f")
	gone := conflictCheck{sides: []sideCheck{{name: "feat/a", root: a, gitDir: gitA, head: headA, file: "f"}}}
	if ok, why := current(gone); !ok {
		t.Errorf("deleted on A, still deleted: stale (%s)", why)
	}
	if ok, _ := current(conflictCheck{}); ok {
		t.Error("a conflict with nothing to check is current")
	}

	// The changing fact: false only when back to the base's version.
	rc := newRechecker(common, "main")
	baseBlob := r.Run(r.Dir, "rev-parse", headA+":f")
	if rc.changing(changeCheck{root: a, file: "f", baseBlob: baseBlob, known: true}) != true {
		t.Error("deleted file counted as not changing")
	}
	r.Write(a, "f", "base\n")
	rc = newRechecker(common, "main")
	if rc.changing(changeCheck{root: a, file: "f", baseBlob: baseBlob, known: true}) {
		t.Error("a copy back to the base version still counts as changing")
	}
	if !rc.changing(changeCheck{root: a, file: "f", baseBlob: baseBlob}) {
		t.Error("a change without blob IDs must count as changing")
	}
	if rc.changing(changeCheck{root: a, file: "new.go", known: true}) {
		t.Error("an added file that is gone still counts as changing")
	}
}

// TestBlockedOnForgotten: a fact forgotten after it has been gone 30 s
// blocks one edit again when it comes back, as when first told.
func TestBlockedOnForgotten(t *testing.T) {
	m := newMemory()
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	k := factKey{FactConflict, "a\x00b", "f"}
	l := m.listener(listenerKey{"s", ""}, t0)
	m.note(map[factKey]bool{k: true}, t0)
	l.told[k], l.blockedOn[k] = true, true
	if !m.wasBlockedOn(l, k, t0) {
		t.Fatal("not blocked on after a block")
	}
	m.note(map[factKey]bool{}, t0.Add(time.Second))
	m.note(map[factKey]bool{}, t0.Add(time.Second+forgetAfter))
	if m.wasBlockedOn(l, k, t0.Add(time.Second+forgetAfter)) || l.blockedOn[k] {
		t.Error("still blocked on after the fact was forgotten")
	}
}
