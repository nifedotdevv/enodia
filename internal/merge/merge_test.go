package merge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/overlap"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

func TestParseMergeTree(t *testing.T) {
	tree := strings.Repeat("a", 40)
	tests := []struct {
		name    string
		in      string
		want    []string
		wantErr bool
	}{
		{"clean", tree + "\x00", nil, false},
		{"conflicts with messages", tree + "\x00z.go\x00a.go\x00\x001\x00a.go\x00CONFLICT (contents)\x00Merge conflict in a.go\n\x00", []string{"a.go", "z.go"}, false},
		{"conflicts without messages", tree + "\x00b.go\x00", []string{"b.go"}, false},
		{"duplicates removed", tree + "\x00a.go\x00a.go\x00\x00", []string{"a.go"}, false},
		{"odd file names", tree + "\x00dir/a b.go\x00new\nline\x00\x00", []string{"dir/a b.go", "new\nline"}, false},
		{"sha256 tree", strings.Repeat("b", 64) + "\x00x\x00\x00", []string{"x"}, false},
		{"empty output", "", nil, true},
		{"not an ID", "merge-tree: nonexistent - not something we can merge\n", nil, true},
		{"short ID", "abc123\x00", nil, true},
		{"uppercase ID", strings.Repeat("A", 40) + "\x00", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMergeTree([]byte(tt.in))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// lines builds a file of n numbered lines; edits replace whole lines.
func lines(n int, edits map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if e, ok := edits[i]; ok {
			b.WriteString(e + "\n")
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	return b.String()
}

// setup creates a repo whose main branch has two 12-line files and a file
// only agent C uses, plus three agent worktrees on feat/a, feat/b, feat/c.
func setup(t *testing.T) (r *gittest.Repo, a, b, c string) {
	t.Helper()
	r = gittest.NewRepo(t)
	r.Write(r.Dir, "shared.go", lines(12, nil))
	r.Write(r.Dir, "pkg/two.go", lines(12, nil))
	r.Write(r.Dir, "c-only.txt", "c\n")
	r.Commit(r.Dir, "base")
	return r, r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b"), r.AddWorktree("agent-c", "feat/c")
}

// state snapshots every agent and fills an overlap index, as the daemon
// will.
func state(t *testing.T, r *gittest.Repo) (*overlap.Index, map[string]watcher.Snapshot) {
	t.Helper()
	ctx := context.Background()
	wts, err := watcher.DiscoverWorktrees(ctx, r.Git(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	ix := overlap.New()
	snaps := map[string]watcher.Snapshot{}
	for _, a := range watcher.Agents(wts, watcher.Config{}) {
		s, err := watcher.TakeSnapshot(ctx, r.Git(), a, "")
		if err != nil {
			t.Fatal(err)
		}
		snaps[a.ID] = s
		ix.Update(a.ID, s.Paths())
	}
	return ix, snaps
}

// names reduces conflicts to "A|B|files" strings for easy comparison.
func names(cs []Conflict) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.A.Name+"|"+c.B.Name+"|"+strings.Join(c.Files, ","))
	}
	return out
}

func TestCommittedConflict(t *testing.T) {
	r, a, b, c := setup(t)
	r.Write(a, "shared.go", lines(12, map[int]string{1: "A was here"}))
	r.Write(a, "pkg/two.go", lines(12, map[int]string{5: "A five"}))
	r.Commit(a, "a")
	r.Write(b, "shared.go", lines(12, map[int]string{1: "B was here"}))
	r.Write(b, "pkg/two.go", lines(12, map[int]string{5: "B five"}))
	r.Commit(b, "b")
	r.Write(c, "c-only.txt", "c changed\n")
	r.Commit(c, "c")

	ix, snaps := state(t, r)
	conflicts, err := Check(context.Background(), r.Git(), ix, snaps)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"feat/a|feat/b|pkg/two.go,shared.go"}
	if got := names(conflicts); !reflect.DeepEqual(got, want) {
		t.Fatalf("conflicts = %q, want %q", got, want)
	}
	if conflicts[0].A.ID != snaps[conflicts[0].A.ID].Agent.ID || conflicts[0].A.ID >= conflicts[0].B.ID {
		t.Errorf("agent IDs not set or not ordered: %+v", conflicts[0])
	}
}

func TestOverlapWithoutConflict(t *testing.T) {
	r, a, b, _ := setup(t)
	r.Write(a, "shared.go", lines(12, map[int]string{1: "A at the top"}))
	r.Commit(a, "a")
	r.Write(b, "shared.go", lines(12, map[int]string{12: "B at the bottom"}))
	r.Commit(b, "b")

	ix, snaps := state(t, r)
	if ov := ix.Overlaps(); len(ov) != 1 || ov[0].File != "shared.go" {
		t.Fatalf("test setup: overlaps = %v, want shared.go", ov)
	}
	conflicts, err := Check(context.Background(), r.Git(), ix, snaps)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("conflicts = %q, want none for edits to different parts of a file", names(conflicts))
	}
}

func TestUncommittedConflict(t *testing.T) {
	r, a, b, _ := setup(t)
	r.Write(a, "shared.go", lines(12, map[int]string{3: "A, not committed"}))
	r.Write(b, "shared.go", lines(12, map[int]string{3: "B, not committed"}))
	r.Write(b, "new-in-b.go", "untracked\n")

	ix, snaps := state(t, r)
	conflicts, err := Check(context.Background(), r.Git(), ix, snaps)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"feat/a|feat/b|shared.go"}; !reflect.DeepEqual(names(conflicts), want) {
		t.Fatalf("conflicts = %q, want %q", names(conflicts), want)
	}
}

// loggingGit returns a gitx runner whose git binary is a wrapper that logs
// each call's arguments, and a function that reads the log.
func loggingGit(t *testing.T, r *gittest.Repo) (*gitx.Git, func() []string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	wrapper := filepath.Join(dir, "git")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nexec %q \"$@\"\n", log, real)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	read := func() []string {
		b, err := os.ReadFile(log)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	return &gitx.Git{Bin: wrapper, Env: r.Vars()}, read
}

func countCalls(calls []string, sub string) (n int, matching []string) {
	for _, c := range calls {
		if strings.Contains(c, " "+sub+" ") {
			n++
			matching = append(matching, c)
		}
	}
	return n, matching
}

func TestNonOverlappingPairsAreNeverMerged(t *testing.T) {
	t.Run("only the overlapping pair is merged", func(t *testing.T) {
		r, a, b, c := setup(t)
		r.Write(a, "shared.go", lines(12, map[int]string{1: "A"}))
		r.Write(b, "shared.go", lines(12, map[int]string{1: "B"}))
		r.Write(c, "c-only.txt", "c changed\n")
		ix, snaps := state(t, r)

		g, calls := loggingGit(t, r)
		conflicts, err := Check(context.Background(), g, ix, snaps)
		if err != nil {
			t.Fatal(err)
		}
		if len(conflicts) != 1 {
			t.Fatalf("conflicts = %q, want the A/B conflict", names(conflicts))
		}
		if n, _ := countCalls(calls(), "merge-tree"); n != 1 {
			t.Errorf("merge-tree ran %d times, want 1:\n%s", n, strings.Join(calls(), "\n"))
		}
		cSnap := snaps[filepath.Clean(c)]
		if _, commitTrees := countCalls(calls(), "commit-tree"); len(commitTrees) != 2 {
			t.Errorf("commit-tree calls = %q, want 2 (A and B)", commitTrees)
		} else {
			for _, call := range commitTrees {
				if strings.Contains(call, cSnap.Tree) {
					t.Errorf("C's snapshot was committed for a merge: %s", call)
				}
			}
		}
	})

	t.Run("no overlaps means no git calls at all", func(t *testing.T) {
		r, a, b, c := setup(t)
		r.Write(a, "shared.go", lines(12, map[int]string{1: "A"}))
		r.Write(b, "pkg/two.go", lines(12, map[int]string{1: "B"}))
		r.Write(c, "c-only.txt", "c changed\n")
		ix, snaps := state(t, r)

		g, calls := loggingGit(t, r)
		conflicts, err := Check(context.Background(), g, ix, snaps)
		if err != nil || len(conflicts) != 0 {
			t.Fatalf("conflicts = %q, err = %v; want none", names(conflicts), err)
		}
		if got := calls(); len(got) != 0 {
			t.Errorf("git ran with no overlaps: %q", got)
		}
	})
}

// TestCheckLeavesRepoUntouched proves a check creates no refs and touches
// no index, file or HEAD in any worktree.
func TestCheckLeavesRepoUntouched(t *testing.T) {
	r, a, b, _ := setup(t)
	r.Write(a, "shared.go", lines(12, map[int]string{1: "A"}))
	r.Commit(a, "a")
	r.Write(a, "pkg/two.go", lines(12, map[int]string{2: "A, uncommitted"}))
	r.Write(b, "shared.go", lines(12, map[int]string{1: "B"}))
	r.Write(b, "pkg/two.go", lines(12, map[int]string{2: "B, staged"}))
	r.Run(b, "add", "pkg/two.go")
	ix, snaps := state(t, r)

	type wtState struct{ status, head, index string }
	record := func() (string, map[string]wtState) {
		refs := r.Run(r.Dir, "for-each-ref", "--format=%(refname) %(objectname)")
		wts := map[string]wtState{}
		for _, dir := range []string{r.Dir, a, b} {
			// status first: it may refresh the index itself.
			status := r.Run(dir, "status", "--porcelain=v1", "-z", "--untracked-files=all")
			indexPath := r.Run(dir, "rev-parse", "--path-format=absolute", "--git-path", "index")
			index, err := os.ReadFile(indexPath)
			if err != nil {
				t.Fatal(err)
			}
			head := r.Run(dir, "rev-parse", "--symbolic-full-name", "HEAD") + " " + r.Run(dir, "rev-parse", "HEAD")
			wts[dir] = wtState{status: status, head: head, index: string(index)}
		}
		return refs, wts
	}
	refsBefore, before := record()

	for i := 0; i < 2; i++ {
		conflicts, err := Check(context.Background(), r.Git(), ix, snaps)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"feat/a|feat/b|pkg/two.go,shared.go"}; !reflect.DeepEqual(names(conflicts), want) {
			t.Fatalf("conflicts = %q, want %q", names(conflicts), want)
		}
	}

	refsAfter, after := record()
	if refsAfter != refsBefore {
		t.Errorf("refs changed:\nbefore:\n%s\nafter:\n%s", refsBefore, refsAfter)
	}
	for dir, w := range before {
		got := after[dir]
		if got.status != w.status {
			t.Errorf("%s: git status changed:\nbefore %q\nafter  %q", dir, w.status, got.status)
		}
		if got.index != w.index {
			t.Errorf("%s: the real index changed", dir)
		}
		if got.head != w.head {
			t.Errorf("%s: HEAD changed from %s to %s", dir, w.head, got.head)
		}
	}
}

// TestSnapshotCommitIgnoresUserConfig shows snapshot commits never use the
// user's identity or signing setup: with no identity allowed from config
// and signing forced on with an unusable key, they still succeed, and
// identical input gives the identical commit.
func TestSnapshotCommitIgnoresUserConfig(t *testing.T) {
	r, a, _, _ := setup(t)
	r.Write(a, "shared.go", lines(12, map[int]string{1: "A"}))
	_, snaps := state(t, r)
	for _, kv := range [][2]string{
		{"user.useConfigOnly", "true"},
		{"commit.gpgsign", "true"},
		{"gpg.format", "ssh"},
		{"user.signingkey", "/nonexistent/key"},
	} {
		r.Run(r.Dir, "config", "--local", kv[0], kv[1])
	}
	r.Run(r.Dir, "config", "--local", "--unset", "user.name")
	r.Run(r.Dir, "config", "--local", "--unset", "user.email")

	s := snaps[filepath.Clean(a)]
	ctx := context.Background()
	c1, err := SnapshotCommit(ctx, r.Git(), s)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := SnapshotCommit(ctx, r.Git(), s)
	if err != nil {
		t.Fatal(err)
	}
	if c1 != c2 {
		t.Errorf("same snapshot gave commits %s and %s, want identical", c1, c2)
	}
	body := r.Run(a, "cat-file", "-p", c1)
	for _, want := range []string{
		"tree " + s.Tree,
		"parent " + s.Head,
		"author enodia <enodia> 946684800 +0000",
		"committer enodia <enodia> 946684800 +0000",
		"enodia-snapshot",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("commit is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "gpgsig") {
		t.Errorf("commit is signed:\n%s", body)
	}
}

func TestMergeCommitsBadRevision(t *testing.T) {
	r, a, _, _ := setup(t)
	head := r.Run(a, "rev-parse", "HEAD")
	files, err := MergeCommits(context.Background(), r.Git(), a, head, "no-such-commit")
	if err == nil || files != nil {
		t.Fatalf("files = %q, err = %v; want an error, not conflicts", files, err)
	}
	if !strings.Contains(err.Error(), "no-such-commit") {
		t.Errorf("error should explain the failure: %v", err)
	}
}

func TestCheckSkipsAgentsWithoutSnapshots(t *testing.T) {
	ix := overlap.New()
	ix.Update("/wt/a", []string{"x.go"})
	ix.Update("/wt/b", []string{"x.go"})
	// A missing binary proves no git call is attempted.
	g := &gitx.Git{Bin: "/nonexistent/git"}
	conflicts, err := Check(context.Background(), g, ix, map[string]watcher.Snapshot{})
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("conflicts = %v, err = %v; want nothing", conflicts, err)
	}
}

func TestCheckReportsFailuresAndCancellation(t *testing.T) {
	r, a, b, _ := setup(t)
	r.Write(a, "shared.go", lines(12, map[int]string{1: "A"}))
	r.Write(b, "shared.go", lines(12, map[int]string{1: "B"}))
	ix, snaps := state(t, r)

	broken := map[string]watcher.Snapshot{}
	for id, s := range snaps {
		s.Tree = strings.Repeat("0", 40) // no such tree
		broken[id] = s
	}
	if _, err := Check(context.Background(), r.Git(), ix, broken); err == nil {
		t.Error("want an error when a snapshot commit cannot be made")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Check(ctx, r.Git(), ix, snaps); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled check: err = %v, want context.Canceled", err)
	}
}
