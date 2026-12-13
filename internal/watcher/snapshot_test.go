package watcher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

func TestParseNameStatus(t *testing.T) {
	z := func(fields ...string) string { return strings.Join(fields, "\x00") + "\x00" }
	tests := []struct {
		name    string
		in      string
		want    []FileChange
		wantErr bool
	}{
		{name: "empty", in: "", want: nil},
		{
			name: "all kinds, sorted by path",
			in:   z("M", "b.go", "A", "a.go", "D", "c.go", "R087", "old.go", "d.go", "T", "link", "C100", "src.go", "copy.go"),
			want: []FileChange{
				{Kind: Added, Path: "a.go"},
				{Kind: Modified, Path: "b.go"},
				{Kind: Deleted, Path: "c.go"},
				{Kind: Added, Path: "copy.go"},
				{Kind: Renamed, Path: "d.go", OldPath: "old.go"},
				{Kind: Modified, Path: "link"},
			},
		},
		{
			name: "paths with spaces, tabs and newlines",
			in:   z("A", "dir/a b.txt", "M", "tab\there", "D", "new\nline"),
			want: []FileChange{
				{Kind: Added, Path: "dir/a b.txt"},
				{Kind: Deleted, Path: "new\nline"},
				{Kind: Modified, Path: "tab\there"},
			},
		},
		{name: "missing path", in: "M\x00", wantErr: true},
		{name: "rename missing new path", in: z("R100", "old.go"), wantErr: true},
		{name: "unknown status", in: z("X", "a"), wantErr: true},
		{name: "empty status", in: "\x00a\x00", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseNameStatus([]byte(tt.in))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got  %v\nwant %v", got, tt.want)
			}
		})
	}
}

func TestSnapshotPaths(t *testing.T) {
	s := Snapshot{Changes: []FileChange{
		{Kind: Modified, Path: "b"},
		{Kind: Renamed, OldPath: "z", Path: "a"},
		{Kind: Renamed, OldPath: "b", Path: "c"}, // b appears twice
	}}
	want := []string{"a", "b", "c", "z"}
	if got := s.Paths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Paths() = %q, want %q", got, want)
	}
}

// renameBody is long enough for git's rename detection to pair old and new.
const renameBody = "line one\nline two\nline three\nline four\nline five\n"

// scenario builds a repository with two agents:
//
//   - feat/a has committed, staged, unstaged, untracked, ignored, renamed
//     and deleted files, plus a file added then removed;
//   - feat/b has no changes.
//
// main also moves on after the agents branch, which must not show up as an
// agent change.
func scenario(t *testing.T) (r *gittest.Repo, a, b string) {
	t.Helper()
	r = gittest.NewRepo(t)
	for path, body := range map[string]string{
		".gitignore":           "*.log\nbuild/\n",
		"keep.txt":             "untouched\n",
		"staged.txt":           "v1\n",
		"mod-committed.go":     "package x // v1\n",
		"mod-uncommitted.go":   "package x // v1\n",
		"del-committed.txt":    "bye\n",
		"del-uncommitted.txt":  "bye\n",
		"ren-committed-old.md": renameBody + "committed\n",
		"ren-unc-old.md":       renameBody + "uncommitted\n",
	} {
		r.Write(r.Dir, path, body)
	}
	r.Commit(r.Dir, "base files")

	a = r.AddWorktree("agent-a", "feat/a")
	b = r.AddWorktree("agent-b", "feat/b")

	// main moves on: not agent A's change.
	r.Write(r.Dir, "README.md", "# changed on main\n")
	r.Commit(r.Dir, "main moves on")

	// Committed on feat/a.
	r.Write(a, "mod-committed.go", "package x // v2\n")
	r.Write(a, "added-committed.txt", "new\n")
	r.Write(a, "added-then-removed.txt", "temporary\n")
	r.Remove(a, "del-committed.txt")
	r.Run(a, "mv", "ren-committed-old.md", "ren-committed-new.md")
	r.Commit(a, "agent a work")

	// Uncommitted on feat/a.
	r.Write(a, "staged.txt", "v2\n")
	r.Run(a, "add", "staged.txt")
	r.Write(a, "mod-uncommitted.go", "package x // v2\n")
	r.Remove(a, "del-uncommitted.txt")
	r.Remove(a, "added-then-removed.txt")
	if err := os.Rename(filepath.Join(a, "ren-unc-old.md"), filepath.Join(a, "ren-unc-new.md")); err != nil {
		t.Fatal(err)
	}
	r.Write(a, "new-untracked.txt", "untracked\n")
	r.Write(a, "dir/nested-untracked.txt", "untracked\n")

	// Ignored on feat/a.
	r.Write(a, "debug.log", "ignored\n")
	r.Write(a, "build/out.bin", "ignored\n")
	return r, a, b
}

func TestTakeSnapshot(t *testing.T) {
	r, a, b := scenario(t)
	ctx := context.Background()
	g := r.Git()

	s, err := TakeSnapshot(ctx, g, agentAt(a, "feat/a"), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []FileChange{
		{Kind: Added, Path: "added-committed.txt"},
		{Kind: Deleted, Path: "del-committed.txt"},
		{Kind: Deleted, Path: "del-uncommitted.txt"},
		{Kind: Added, Path: "dir/nested-untracked.txt"},
		{Kind: Modified, Path: "mod-committed.go"},
		{Kind: Modified, Path: "mod-uncommitted.go"},
		{Kind: Added, Path: "new-untracked.txt"},
		{Kind: Renamed, OldPath: "ren-committed-old.md", Path: "ren-committed-new.md"},
		{Kind: Renamed, OldPath: "ren-unc-old.md", Path: "ren-unc-new.md"},
		{Kind: Modified, Path: "staged.txt"},
	}
	if !reflect.DeepEqual(s.Changes, want) {
		t.Fatalf("changes:\n got  %v\n want %v", s.Changes, want)
	}

	if s.Agent.Name != "feat/a" || s.Agent.ID != a || s.Base != DefaultBase {
		t.Errorf("agent/base = %+v/%q, want feat/a at %s on main", s.Agent, s.Base, a)
	}
	if got := r.Run(a, "rev-parse", "HEAD"); s.Head != got {
		t.Errorf("Head = %s, want %s", s.Head, got)
	}
	if got := r.Run(a, "merge-base", "main", "HEAD"); s.MergeBase != got {
		t.Errorf("MergeBase = %s, want %s", s.MergeBase, got)
	}

	// The tree holds uncommitted work and untracked files but no ignored ones.
	if got := r.Run(a, "cat-file", "-p", s.Tree+":mod-uncommitted.go"); got != "package x // v2" {
		t.Errorf("tree has mod-uncommitted.go = %q, want the uncommitted v2", got)
	}
	files := r.Run(a, "ls-tree", "-r", "--name-only", s.Tree)
	for _, f := range []string{"new-untracked.txt", "dir/nested-untracked.txt", "ren-unc-new.md"} {
		if !containsLine(files, f) {
			t.Errorf("tree is missing %s", f)
		}
	}
	for _, f := range []string{"debug.log", "build/out.bin", "del-uncommitted.txt", "added-then-removed.txt"} {
		if containsLine(files, f) {
			t.Errorf("tree should not contain %s", f)
		}
	}

	// An agent with no work has no changes, and its tree is HEAD's tree.
	sb, err := TakeSnapshot(ctx, g, agentAt(b, "feat/b"), "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(sb.Changes) != 0 {
		t.Errorf("feat/b changes = %v, want none", sb.Changes)
	}
	if want := r.Run(b, "rev-parse", "HEAD^{tree}"); sb.Tree != want {
		t.Errorf("feat/b tree = %s, want HEAD tree %s", sb.Tree, want)
	}
}

func TestTakeSnapshotBaseOverride(t *testing.T) {
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.Write(a, "first.txt", "1\n")
	r.Commit(a, "first")
	r.Run(a, "branch", "checkpoint")
	r.Write(a, "second.txt", "2\n")
	r.Commit(a, "second")
	wt := agentAt(a, "feat/a")
	ctx := context.Background()

	for _, tt := range []struct {
		base string
		want []string
	}{
		{"main", []string{"first.txt", "second.txt"}},
		{"checkpoint", []string{"second.txt"}},
	} {
		s, err := TakeSnapshot(ctx, r.Git(), wt, tt.base)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Paths(); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("base %s: paths = %q, want %q", tt.base, got, tt.want)
		}
	}

	if _, err := TakeSnapshot(ctx, r.Git(), wt, "no-such-branch"); err == nil ||
		!strings.Contains(err.Error(), "no-such-branch") {
		t.Fatalf("unknown base: err = %v, want an error naming the base", err)
	}
}

// TestSnapshotLeavesRepoUntouched proves a snapshot never writes the real
// index, the working files or any ref, even when file timestamps are stale
// (the case where `git diff HEAD` would rewrite the index), and that the
// temporary index is deleted.
func TestSnapshotLeavesRepoUntouched(t *testing.T) {
	// A private temp folder, so snapshots that other packages' tests take
	// at the same time cannot look like leftovers.
	t.Setenv("TMPDIR", filepath.Dir(t.TempDir())) // this test's own base folder, which holds its repo too
	r, a, _ := scenario(t)
	ctx := context.Background()

	statusBefore := r.Run(a, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	// Make the index's cached timestamps stale without changing content.
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(a, "keep.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	indexPath := r.Run(a, "rev-parse", "--path-format=absolute", "--git-path", "index")
	indexBefore := readFile(t, indexPath)
	indexInfo, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	filesBefore := hashTree(t, a)
	refsBefore := r.Run(r.Dir, "for-each-ref", "--format=%(refname) %(objectname)")
	tempsBefore := snapTemps(t)

	for i := 0; i < 3; i++ {
		if _, err := TakeSnapshot(ctx, r.Git(), agentAt(a, "feat/a"), ""); err != nil {
			t.Fatal(err)
		}
	}

	if !bytes.Equal(readFile(t, indexPath), indexBefore) {
		t.Error("the real index changed")
	}
	if info, err := os.Stat(indexPath); err != nil || !info.ModTime().Equal(indexInfo.ModTime()) || info.Mode() != indexInfo.Mode() {
		t.Errorf("the real index's metadata changed: %v", err)
	}
	if _, err := os.Stat(indexPath + ".lock"); !os.IsNotExist(err) {
		t.Errorf("index.lock exists after snapshot: %v", err)
	}
	if got := hashTree(t, a); !reflect.DeepEqual(got, filesBefore) {
		t.Error("working files changed")
	}
	if got := r.Run(r.Dir, "for-each-ref", "--format=%(refname) %(objectname)"); got != refsBefore {
		t.Errorf("refs changed:\nbefore %s\nafter  %s", refsBefore, got)
	}
	if got := snapTemps(t); !reflect.DeepEqual(got, tempsBefore) {
		t.Errorf("temporary index folders left behind: before %v, after %v", tempsBefore, got)
	}
	// Checked last: status itself may refresh the index.
	if got := r.Run(a, "status", "--porcelain=v1", "-z", "--untracked-files=all"); got != statusBefore {
		t.Errorf("git status changed:\nbefore %q\nafter  %q", statusBefore, got)
	}
}

// TestSnapshotTreeFollowsWorkingFiles checks that starting from a copy of
// the real index still captures the working files, not the index, when the
// two differ.
func TestSnapshotTreeFollowsWorkingFiles(t *testing.T) {
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.Write(a, "keep.txt", "keep\n")
	r.Write(a, "staged.txt", "v1\n")
	r.Commit(a, "files")

	r.Write(a, "staged.txt", "v2\n")
	r.Run(a, "add", "staged.txt")
	r.Write(a, "staged.txt", "v3\n")             // working file differs from the staged v2
	r.Run(a, "rm", "-q", "--cached", "keep.txt") // unstaged from the index, still on disk
	r.Write(a, "ghost.txt", "staged then deleted\n")
	r.Run(a, "add", "ghost.txt")
	r.Remove(a, "ghost.txt") // in the index, gone from disk

	tree, err := SnapshotTree(context.Background(), r.Git(), a)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Run(a, "cat-file", "-p", tree+":staged.txt"); got != "v3" {
		t.Errorf("staged.txt = %q, want the working v3", got)
	}
	files := r.Run(a, "ls-tree", "-r", "--name-only", tree)
	if !containsLine(files, "keep.txt") {
		t.Error("keep.txt is on disk but missing from the tree")
	}
	if containsLine(files, "ghost.txt") {
		t.Error("ghost.txt is gone from disk but still in the tree")
	}
}

// TestSnapshotTreeRacyEdit: a same-size edit made in the same second as
// the last index write must still be captured. core.checkStat=minimal
// makes git compare only whole-second mtimes and sizes, as many git builds
// do, so the copied index must keep the real index's timestamp for git's
// racy-entry check to work.
func TestSnapshotTreeRacyEdit(t *testing.T) {
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.Run(r.Dir, "config", "core.checkStat", "minimal")
	r.Run(r.Dir, "config", "core.trustctime", "false")
	stamp := time.Now().Truncate(time.Second).Add(-time.Hour)

	file := filepath.Join(a, "same.txt")
	r.Write(a, "same.txt", "before\n")
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	r.Run(a, "add", "same.txt") // the index records mtime = stamp
	indexPath := r.Run(a, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err := os.Chtimes(indexPath, stamp, stamp); err != nil { // index written in the same second
		t.Fatal(err)
	}

	r.Write(a, "same.txt", "after!\n")                     // same size
	if err := os.Chtimes(file, stamp, stamp); err != nil { // and the same second
		t.Fatal(err)
	}
	tree, err := SnapshotTree(context.Background(), r.Git(), a)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Run(a, "cat-file", "-p", tree+":same.txt"); got != "after!" {
		t.Fatalf("same.txt = %q, want the edited content", got)
	}
}

func TestSnapshotTreeWithoutIndex(t *testing.T) {
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.Write(a, "new.txt", "new\n")
	indexPath := r.Run(a, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}

	tree, err := SnapshotTree(context.Background(), r.Git(), a)
	if err != nil {
		t.Fatal(err)
	}
	files := r.Run(a, "ls-tree", "-r", "--name-only", tree)
	if !containsLine(files, "README.md") || !containsLine(files, "new.txt") {
		t.Errorf("tree = %q, want README.md and new.txt", files)
	}
	if _, err := os.Stat(indexPath); !os.IsNotExist(err) {
		t.Errorf("snapshot created a real index: %v", err)
	}
}

// TestSnapshotTreeSplitIndex checks that a repository using split index
// gets no new shared index files from a snapshot.
func TestSnapshotTreeSplitIndex(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Run(r.Dir, "config", "core.splitIndex", "true")
	r.Run(r.Dir, "update-index", "--split-index")
	r.Write(r.Dir, "new.txt", "new\n")
	gitDir := r.Run(r.Dir, "rev-parse", "--path-format=absolute", "--git-dir")
	shared := func() []string {
		m, err := filepath.Glob(filepath.Join(gitDir, "sharedindex.*"))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := shared()
	if len(before) == 0 {
		t.Fatal("test setup: expected a shared index file")
	}

	tree, err := SnapshotTree(context.Background(), r.Git(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !containsLine(r.Run(r.Dir, "ls-tree", "-r", "--name-only", tree), "new.txt") {
		t.Error("tree is missing new.txt")
	}
	if after := shared(); !reflect.DeepEqual(after, before) {
		t.Errorf("shared index files changed: before %v, after %v", before, after)
	}
}

func TestSnapshotTreeUnbornHead(t *testing.T) {
	env := gittest.NewEnv(t)
	dir := filepath.Join(t.TempDir(), "empty")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	env.Run(dir, "init", "-q", "-b", "main")
	if _, err := SnapshotTree(context.Background(), env.Git(), dir); err == nil {
		t.Fatal("want an error for a repository with no commits")
	}
}

// agentAt names a single agent on a branch, as Agents would.
func agentAt(dir, branch string) Agent {
	return NameAgents([]Worktree{{Path: dir, Branch: "refs/heads/" + branch}})[0]
}

func containsLine(lines, want string) bool {
	for _, l := range strings.Split(lines, "\n") {
		if l == want {
			return true
		}
	}
	return false
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// hashTree maps each file under dir (skipping .git) to its content hash,
// mode and modification time.
func hashTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil // a linked worktree's .git file
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sum := sha256.Sum256(readFile(t, path))
		out[path] = fmt.Sprintf("%x %v %d", sum, info.Mode(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func snapTemps(t *testing.T) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(os.TempDir(), "enodia-snap-*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}
