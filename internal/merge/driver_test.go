package merge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// With the driver installed a check still sees git's conflicts, says which
// ones the driver would combine, and writes nothing into the worktree.
func TestChecksWithDriverInstalled(t *testing.T) {
	gittest.Slow(t)
	r := gittest.NewRepo(t)
	files := map[string][3]string{
		// base, main, other
		"add.go":    {"a\nz\n", "a\nb\nz\n", "a\nc\nz\n"},
		"change.go": {"a\nz\n", "a\nb\nz\n", "A\nc\nz\n"},
		"clean.go":  {"1\n2\n3\n4\n5\n", "one\n2\n3\n4\n5\n", "1\n2\n3\n4\nfive\n"},
		"go.sum":    {"a\n", "a\nb\n", "a\nc\n"},
		"notes.txt": {"a\n", "a\nb\n", "a\nc\n"}, // merge=text: not the driver's
		"gen.go":    {"a\n", "a\nb\n", "a\nc\n"}, // linguist-generated
	}
	write := func(side int) {
		for path, c := range files {
			r.Write(r.Dir, path, c[side])
		}
	}
	write(0)
	r.Write(r.Dir, ".gitattributes", "notes.txt merge=text\ngen.go linguist-generated\n")
	r.Commit(r.Dir, "base")
	r.Run(r.Dir, "branch", "other")
	write(1)
	r.Commit(r.Dir, "ours")
	r.Run(r.Dir, "checkout", "-q", "other")
	write(2)
	r.Commit(r.Dir, "theirs")
	r.Run(r.Dir, "checkout", "-q", "main")

	check := func() map[string]ConflictType {
		t.Helper()
		got, err := MergeCommits(context.Background(), r.Git(), r.Dir, "main", "other")
		if err != nil {
			t.Fatal(err)
		}
		types := map[string]ConflictType{}
		for _, f := range got {
			types[f.Path] = f.Type
		}
		return types
	}
	plain := check()
	if len(plain) != 5 || plain["add.go"] != ConflictContent {
		t.Fatalf("without the driver: %v", plain)
	}

	// A driver that would leave a mark if a check ran it.
	mark := filepath.Join(t.TempDir(), "ran")
	r.Run(r.Dir, "config", "merge.enodia.driver", "touch '"+mark+"'; exit 0")
	r.Run(r.Dir, "config", "merge.default", "enodia")
	// The folder is watched for changes: a temp file in it would show.
	before := modTime(t, r.Dir)
	got := check()
	want := map[string]ConflictType{"add.go": ConflictAdditive, "change.go": ConflictContent,
		"go.sum": ConflictContent, "notes.txt": ConflictContent, "gen.go": ConflictContent}
	if len(got) != len(want) {
		t.Errorf("with the driver: %v, want %v", got, want)
	}
	for path, typ := range want {
		if got[path] != typ {
			t.Errorf("%s: %q, want %q", path, got[path], typ)
		}
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("the check ran the installed driver")
	}
	if after := modTime(t, r.Dir); !after.Equal(before) {
		t.Error("the check wrote into the worktree's folder")
	}
}

func modTime(t *testing.T, dir string) time.Time {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}
