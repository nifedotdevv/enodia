package watcher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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
	Agent     Agent        // whose worktree this is
	Head      string       // commit checked out
	Base      string       // base branch compared against
	MergeBase string       // merge-base of Base and Head
	Tree      string       // tree of the full working state, uncommitted work included
	Changes   []FileChange // net changes from MergeBase to Tree, sorted by Path
	Modified  time.Time    // newest modification time of the changed files that still exist; zero if none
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

// TakeSnapshot captures an agent's worktree's current state and its changes
// since it branched from base (DefaultBase if empty).
//
// It first writes the full working state (committed, staged, unstaged and
// untracked files, minus ignored ones) to a tree using a temporary index,
// then diffs the merge-base against that tree. Neither step touches the
// worktree's real index, its files or any ref. A plain `git diff HEAD`
// would not do: it rewrites the real index to refresh file timestamps and
// takes index.lock, which can make an agent's own git commands fail.
func TakeSnapshot(ctx context.Context, g *gitx.Git, a Agent, base string) (Snapshot, error) {
	if base == "" {
		base = DefaultBase
	}
	s := Snapshot{Agent: a, Base: base}
	dir := a.Worktree.Path

	head, err := revParse(ctx, g, dir, "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return Snapshot{}, err
	}
	s.Head = head

	out, err := g.Run(ctx, dir, "merge-base", base, head)
	if err != nil {
		return Snapshot{}, fmt.Errorf("finding where %s branched from %s: %w", a.Name, base, err)
	}
	s.MergeBase = strings.TrimSpace(string(out))

	if s.Tree, err = SnapshotTree(ctx, g, dir); err != nil {
		return Snapshot{}, err
	}

	out, err = g.RunWith(ctx, dir, gitx.Opts{Timeout: SnapshotTimeout}, "diff", "--name-status", "-z", "-M",
		"--no-ext-diff", "--no-relative", s.MergeBase, s.Tree)
	if err != nil {
		return Snapshot{}, err
	}
	if s.Changes, err = ParseNameStatus(out); err != nil {
		return Snapshot{}, err
	}
	s.Modified = newestModTime(dir, s.Changes)
	return s, nil
}

// newestModTime returns the newest modification time among the changed
// files still present in dir, or zero if there are none.
func newestModTime(dir string, changes []FileChange) time.Time {
	var newest time.Time
	for _, c := range changes {
		if c.Kind == Deleted {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(c.Path)))
		if err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

// SnapshotTimeout bounds each git call while snapshotting: `add -A` reads
// every changed file, which can take a while in a large worktree.
const SnapshotTimeout = 30 * time.Second

// SnapshotTree writes the full working state of the worktree at dir to a
// git tree and returns its ID, without touching the real index or any file.
//
// The temp index starts as a byte copy of the worktree's real index, read
// but never modified, so `add -A` reuses its cached file timestamps and
// hashes only files that changed. If the worktree has no index yet, it
// starts from `read-tree HEAD` instead. Then `add -A` brings it to the
// working state and `write-tree` saves it. Split index is turned off for
// these calls so git never writes shared index files into the repository.
// The only lasting effect is new blob and tree objects, which git gc clears
// if nothing refers to them. The temp index is always deleted.
func SnapshotTree(ctx context.Context, g *gitx.Git, dir string) (string, error) {
	realIndex, err := revParse(ctx, g, dir, "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "enodia-snap-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) // the temp index and any index.lock beside it
	tempIndex := filepath.Join(tmp, "index")
	opts := gitx.Opts{Timeout: SnapshotTimeout, Env: []string{
		"GIT_INDEX_FILE=" + tempIndex,
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=core.splitIndex",
		"GIT_CONFIG_VALUE_0=false",
	}}

	copied, err := copyFile(realIndex, tempIndex)
	if err != nil {
		return "", fmt.Errorf("copying the index of %s: %w", dir, err)
	}
	if !copied {
		if _, err := g.RunWith(ctx, dir, opts, "read-tree", "HEAD"); err != nil {
			return "", err
		}
	}
	if _, err := g.RunWith(ctx, dir, opts, "add", "-A"); err != nil {
		return "", err
	}
	out, err := g.RunWith(ctx, dir, opts, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// copyFile copies the index at src to a new file dst, opening src
// read-only, and gives dst src's modification time. It reports false, with
// no error, if src does not exist. Git replaces the index by renaming a
// finished file over it, so a read sees either the old or the new index,
// never a half-written one.
//
// Keeping the modification time matters: git trusts an entry's cached file
// stats only if the file is older than the index file itself; otherwise
// the entry is "racily clean" and git compares contents. A fresh timestamp
// on the copy would make git trust stats it should not, and miss a
// same-size edit made in the same second as the last index write.
func copyFile(src, dst string) (bool, error) {
	in, err := os.Open(src)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return false, err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return false, err
	}
	if err := out.Close(); err != nil {
		return false, err
	}
	return true, os.Chtimes(dst, time.Time{}, info.ModTime()) // zero atime: leave it unchanged
}

func revParse(ctx context.Context, g *gitx.Git, dir string, args ...string) (string, error) {
	out, err := g.Run(ctx, dir, append([]string{"rev-parse"}, args...)...)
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
