package watcher

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// DefaultBase is the branch agents' work is compared against.
const DefaultBase = "main"

// ChangeKind says how a file changed relative to the base.
type ChangeKind byte

const (
	Added    ChangeKind = 'A'
	Modified ChangeKind = 'M'
	Deleted  ChangeKind = 'D'
	Renamed  ChangeKind = 'R'
)

func (k ChangeKind) String() string { return string(k) }

// FileChange is one changed file. For a rename, OldPath is the path in the
// base and Path the new one; both count as touched.
type FileChange struct {
	Kind    ChangeKind
	Path    string // slash-separated, relative to the repository root
	OldPath string // set only for Renamed
}

// Paths returns every path this change touches.
func (c FileChange) Paths() []string {
	if c.Kind == Renamed {
		return []string{c.OldPath, c.Path}
	}
	return []string{c.Path}
}

func (c FileChange) String() string {
	if c.Kind == Renamed {
		return fmt.Sprintf("R %s -> %s", c.OldPath, c.Path)
	}
	return fmt.Sprintf("%s %s", c.Kind, c.Path)
}

// Snapshot is the state of one agent's worktree at one moment.
type Snapshot struct {
	Agent     string       // agent ID (see Worktree.AgentID)
	Worktree  string       // worktree folder
	Head      string       // commit checked out
	Base      string       // base branch compared against
	MergeBase string       // merge-base of Base and Head
	Tree      string       // tree of the full working state, uncommitted work included
	Changes   []FileChange // net changes from MergeBase to Tree, sorted by Path
}

// Paths returns every path the agent has touched, sorted, renames counted
// under both names.
func (s Snapshot) Paths() []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range s.Changes {
		for _, p := range c.Paths() {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// TakeSnapshot captures a worktree's current state and its changes since it
// branched from base (DefaultBase if empty).
//
// It first writes the full working state (committed, staged, unstaged and
// untracked files, minus ignored ones) to a tree using a temporary index,
// then diffs the merge-base against that tree. Neither step touches the
// worktree's real index, its files or any ref. A plain `git diff HEAD`
// would not do: it rewrites the real index to refresh file timestamps and
// takes index.lock, which can make an agent's own git commands fail.
func TakeSnapshot(ctx context.Context, g *gitx.Git, wt Worktree, base string) (Snapshot, error) {
	if base == "" {
		base = DefaultBase
	}
	s := Snapshot{Agent: wt.AgentID(), Worktree: wt.Path, Base: base}

	head, err := revParse(ctx, g, wt.Path, "HEAD^{commit}")
	if err != nil {
		return Snapshot{}, err
	}
	s.Head = head

	out, err := g.Run(ctx, wt.Path, "merge-base", base, head)
	if err != nil {
		return Snapshot{}, fmt.Errorf("finding where %s branched from %s: %w", s.Agent, base, err)
	}
	s.MergeBase = strings.TrimSpace(string(out))

	if s.Tree, err = SnapshotTree(ctx, g, wt.Path); err != nil {
		return Snapshot{}, err
	}

	out, err = g.Run(ctx, wt.Path, "diff", "--name-status", "-z", "-M",
		"--no-ext-diff", "--no-relative", s.MergeBase, s.Tree)
	if err != nil {
		return Snapshot{}, err
	}
	if s.Changes, err = ParseNameStatus(out); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

// SnapshotTree writes the full working state of the worktree at dir to a
// git tree and returns its ID, without touching the real index or any file:
// GIT_INDEX_FILE=<temp> read-tree HEAD → add -A → write-tree. The only
// lasting effect is new blob and tree objects, which git gc clears if
// nothing refers to them. The temp index is always deleted.
func SnapshotTree(ctx context.Context, g *gitx.Git, dir string) (string, error) {
	tmp, err := os.MkdirTemp("", "enodia-snap-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) // index and any index.lock git left beside it
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}

	if _, err := g.RunEnv(ctx, dir, env, "read-tree", "HEAD"); err != nil {
		return "", err
	}
	if _, err := g.RunEnv(ctx, dir, env, "add", "-A"); err != nil {
		return "", err
	}
	out, err := g.RunEnv(ctx, dir, env, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func revParse(ctx context.Context, g *gitx.Git, dir, rev string) (string, error) {
	out, err := g.Run(ctx, dir, "rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ParseNameStatus parses `git diff --name-status -z` output into changes
// sorted by path. Type changes (T) count as Modified and copies (C) as an
// added new path.
func ParseNameStatus(data []byte) ([]FileChange, error) {
	fields := bytes.Split(data, []byte{0})
	if n := len(fields); n > 0 && len(fields[n-1]) == 0 {
		fields = fields[:n-1] // trailing NUL
	}
	next := func(i *int) (string, error) {
		if *i >= len(fields) {
			return "", fmt.Errorf("name-status: missing path after field %d", *i-1)
		}
		s := string(fields[*i])
		*i++
		return s, nil
	}

	var out []FileChange
	for i := 0; i < len(fields); {
		status, _ := next(&i)
		if status == "" {
			return nil, fmt.Errorf("name-status: empty status in field %d", i-1)
		}
		path, err := next(&i)
		if err != nil {
			return nil, err
		}
		var c FileChange
		switch status[0] {
		case 'A':
			c = FileChange{Kind: Added, Path: path}
		case 'M', 'T', 'U':
			c = FileChange{Kind: Modified, Path: path}
		case 'D':
			c = FileChange{Kind: Deleted, Path: path}
		case 'R', 'C':
			newPath, err := next(&i)
			if err != nil {
				return nil, err
			}
			if status[0] == 'R' {
				c = FileChange{Kind: Renamed, Path: newPath, OldPath: path}
			} else {
				c = FileChange{Kind: Added, Path: newPath}
			}
		default:
			return nil, fmt.Errorf("name-status: unknown status %q", status)
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Path < out[b].Path })
	return out, nil
}
