package merge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/overlap"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

// Timeout bounds each merge-tree call; merging large trees can be slow.
const Timeout = 30 * time.Second

// snapshotEnv gives snapshot commits a fixed author, committer and date, so
// they never depend on the user's identity and the same tree and parent
// always produce the same commit: repeated checks of unchanged agents add
// no new objects.
var snapshotEnv = []string{
	"GIT_AUTHOR_NAME=enodia",
	"GIT_AUTHOR_EMAIL=enodia",
	"GIT_AUTHOR_DATE=2000-01-01T00:00:00+0000",
	"GIT_COMMITTER_NAME=enodia",
	"GIT_COMMITTER_EMAIL=enodia",
	"GIT_COMMITTER_DATE=2000-01-01T00:00:00+0000",
}

// AgentRef identifies an agent in a result.
type AgentRef struct {
	ID   string // absolute worktree path
	Name string // display name
}

// Conflict is a structured fact: merging two agents' current work would
// conflict in these files.
type Conflict struct {
	A, B  AgentRef // A.ID < B.ID
	Files []string // conflicted files, sorted
}

// Check test-merges the snapshots of every pair of agents that the overlap
// index says share a file, and returns the pairs that conflict. Pairs that
// share nothing are never merged. snaps maps agent ID to its latest
// snapshot; a pair missing a snapshot is skipped. A failed pair does not
// stop the others: its error is joined into the returned error, alongside
// any conflicts found.
func Check(ctx context.Context, g *gitx.Git, ix *overlap.Index, snaps map[string]watcher.Snapshot) ([]Conflict, error) {
	commits := map[string]string{} // agent ID → snapshot commit, made once per check
	commitFor := func(s watcher.Snapshot) (string, error) {
		if c, ok := commits[s.Agent.ID]; ok {
			return c, nil
		}
		c, err := SnapshotCommit(ctx, g, s)
		if err == nil {
			commits[s.Agent.ID] = c
		}
		return c, err
	}

	var (
		conflicts []Conflict
		errs      []error
	)
	for _, p := range ix.Pairs() {
		if err := ctx.Err(); err != nil {
			return conflicts, errors.Join(append(errs, err)...)
		}
		sa, okA := snaps[p.A]
		sb, okB := snaps[p.B]
		if !okA || !okB {
			continue
		}
		ca, err := commitFor(sa)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		cb, err := commitFor(sb)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		files, err := MergeCommits(ctx, g, sa.Agent.Worktree.Path, ca, cb)
		if err != nil {
			errs = append(errs, fmt.Errorf("merging %s with %s: %w", sa.Agent.Name, sb.Agent.Name, err))
			continue
		}
		if len(files) > 0 {
			conflicts = append(conflicts, Conflict{
				A:     AgentRef{ID: sa.Agent.ID, Name: sa.Agent.Name},
				B:     AgentRef{ID: sb.Agent.ID, Name: sb.Agent.Name},
				Files: files,
			})
		}
	}
	return conflicts, errors.Join(errs...)
}

// SnapshotCommit wraps a snapshot's tree in a commit whose parent is the
// agent's HEAD, because merge-tree merges commits, not trees. The commit is
// never signed and gets no ref; it is only an object, cleared by git gc.
func SnapshotCommit(ctx context.Context, g *gitx.Git, s watcher.Snapshot) (string, error) {
	out, err := g.RunWith(ctx, s.Agent.Worktree.Path, gitx.Opts{Env: snapshotEnv},
		"commit-tree", s.Tree, "-p", s.Head, "--no-gpg-sign", "-m", "enodia-snapshot")
	if err != nil {
		return "", fmt.Errorf("snapshot commit for %s: %w", s.Agent.Name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// MergeCommits test-merges two commits with `git merge-tree --write-tree`
// and returns the conflicted files, sorted; none means the merge is clean.
// It touches no working folder or ref. merge-tree exits 1 both for
// conflicts and for some errors (such as an unknown commit), so exit 1
// counts as conflicts only when stdout starts with the merged tree's ID.
func MergeCommits(ctx context.Context, g *gitx.Git, dir, a, b string) ([]string, error) {
	out, err := g.RunWith(ctx, dir, gitx.Opts{Timeout: Timeout},
		"merge-tree", "--write-tree", "-z", "--name-only", a, b)
	if err != nil {
		var gerr *gitx.Error
		if !errors.As(err, &gerr) || gerr.ExitCode != 1 {
			return nil, err
		}
		files, perr := parseMergeTree(out)
		if perr != nil {
			return nil, err // not a conflict report: keep git's own error
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("merge-tree exited 1 but listed no conflicted files: %w", err)
		}
		return files, nil
	}
	files, err := parseMergeTree(out)
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		return nil, fmt.Errorf("merge-tree exited 0 but listed conflicted files %q", files)
	}
	return nil, nil
}

// parseMergeTree reads `merge-tree --write-tree -z --name-only` output: the
// merged tree's ID, then each conflicted file name, each ending in NUL. An
// empty field ends the file list; informational messages after it are
// ignored. Returns the files sorted and without duplicates.
func parseMergeTree(out []byte) ([]string, error) {
	fields := bytes.Split(out, []byte{0})
	if !isObjectID(string(fields[0])) {
		return nil, fmt.Errorf("merge-tree: output does not start with a tree ID: %q", truncate(out))
	}
	seen := map[string]bool{}
	var files []string
	for _, f := range fields[1:] {
		if len(f) == 0 {
			break
		}
		if name := string(f); !seen[name] {
			seen[name] = true
			files = append(files, name)
		}
	}
	sort.Strings(files)
	return files, nil
}

// isObjectID reports whether s is a full SHA-1 or SHA-256 object ID.
func isObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

func truncate(b []byte) string {
	if len(b) > 80 {
		return string(b[:80]) + "..."
	}
	return string(b)
}
