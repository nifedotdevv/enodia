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

	// The file's mode and blob ID in the merge base (for a rename, at
	// OldPath) and in the snapshot, as `git diff --raw` gives them. Both
	// are empty on the side with no file: the merge base for Added, the
	// snapshot for Deleted. The daemon compares them with the file as it
	// is now, without git, to tell whether a fact is still current.
	OldMode, NewMode string
	OldBlob, NewBlob string
	// ModTime is the file's modification time when the snapshot was
	// taken; zero for Deleted, or if the file was gone by then.
	ModTime time.Time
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

	if s.Tree, s.Changes, err = treeAndChanges(ctx, g, dir, s.MergeBase, nil); err != nil {
		return Snapshot{}, err
	}
	// Claude Code's sandbox puts empty read-only placeholder files where
	// protected paths do not exist, for as long as a sandboxed command
	// runs. They are no one's work: written again without them. This
	// costs nothing unless an added file is empty.
	if ph, err := placeholders(ctx, g, dir, s.Changes); err != nil {
		return Snapshot{}, err
	} else if len(ph) > 0 {
		if s.Tree, s.Changes, err = treeAndChanges(ctx, g, dir, s.MergeBase, ph); err != nil {
			return Snapshot{}, err
		}
	}
	s.Modified = stampModTimes(dir, s.Changes)
	return s, nil
}

// treeAndChanges writes dir's working state, leaving out the paths in
// exclude, and lists its changes from mergeBase.
func treeAndChanges(ctx context.Context, g *gitx.Git, dir, mergeBase string, exclude []string) (string, []FileChange, error) {
	tree, err := SnapshotTree(ctx, g, dir, exclude...)
	if err != nil {
		return "", nil, err
	}
	out, err := g.RunWith(ctx, dir, gitx.Opts{Timeout: SnapshotTimeout}, "diff", "--raw", "-z", "-M", "--no-abbrev",
		"--no-ext-diff", "--no-relative", mergeBase, tree)
	if err != nil {
		return "", nil, err
	}
	changes, err := ParseRaw(out)
	return tree, changes, err
}

// Empty blob IDs, SHA-1 and SHA-256.
const (
	emptyBlobSHA1   = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
	emptyBlobSHA256 = "473a0f4c3be8a93681a267e3b1e9a7dcda1185436fe141f7749120a303721813"
)

// placeholders returns the added files that are Claude Code sandbox
// placeholders: empty regular files with no write permission that are
// not in the real index (untracked). Bubblewrap makes them on the real
// disk to mount /dev/null over protected paths that do not exist (the
// hooks spike saw 22, from .bashrc to .claude/settings.local.json). A
// real file that is empty, untracked and read-only at once is hidden too;
// none with content is.
func placeholders(ctx context.Context, g *gitx.Git, dir string, changes []FileChange) ([]string, error) {
	var cand []string
	for _, c := range changes {
		if c.Kind != Added || (c.NewBlob != emptyBlobSHA1 && c.NewBlob != emptyBlobSHA256) {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(c.Path)))
		if err == nil && info.Mode().IsRegular() && info.Size() == 0 && info.Mode().Perm()&0o222 == 0 {
			cand = append(cand, c.Path)
		}
	}
	if len(cand) == 0 {
		return nil, nil
	}
	// Tracked files are someone's on purpose, even empty and read-only.
	out, err := g.Run(ctx, dir, append([]string{"ls-files", "-z", "--full-name", "--"}, literal(cand)...)...)
	if err != nil {
		return nil, err
	}
	tracked := map[string]bool{}
	for _, p := range strings.Split(string(out), "\x00") {
		tracked[p] = true
	}
	var ph []string
	for _, p := range cand {
		if !tracked[p] {
			ph = append(ph, p)
		}
	}
	return ph, nil
}

// literal turns paths into pathspecs that match only themselves, from the
// top of the worktree.
func literal(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = ":(top,literal)" + p
	}
	return out
}

// stampModTimes sets each changed file's modification time, for the files
// still present in dir, and returns the newest, or zero if there are none.
func stampModTimes(dir string, changes []FileChange) time.Time {
	var newest time.Time
	for i := range changes {
		c := &changes[i]
		if c.Kind == Deleted {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(c.Path)))
		if err != nil {
			continue
		}
		c.ModTime = info.ModTime()
		if c.ModTime.After(newest) {
			newest = c.ModTime
		}
	}
	return newest
}

// ClaudeWorktrees is where Claude Code puts subagents' worktrees
// (isolation: worktree), inside the session's checkout.
const ClaudeWorktrees = ".claude/worktrees"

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
//
// Claude Code's own worktrees under .claude/worktrees/ are always left
// out: git would record each as an added gitlink, a change no agent made
// (hooks spike, section 4). So are the paths in exclude.
func SnapshotTree(ctx context.Context, g *gitx.Git, dir string, exclude ...string) (string, error) {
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
	add := []string{"add", "-A", "--", ":(top)", ":(top,exclude)" + ClaudeWorktrees}
	for _, p := range exclude {
		add = append(add, ":(top,exclude,literal)"+p)
	}
	if _, err := g.RunWith(ctx, dir, opts, add...); err != nil {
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

// ParseRaw parses `git diff --raw -z --no-abbrev` output between two trees
// into changes sorted by path. Each record is a header
// ":<old mode> <new mode> <old blob> <new blob> <status>", then the path,
// then a second path for renames and copies, each ending in NUL. Type
// changes (T) count as Modified and copies (C) as an added new path. An
// all-zero blob ID (no file on that side) is kept as empty.
func ParseRaw(data []byte) ([]FileChange, error) {
	fields := bytes.Split(data, []byte{0})
	if n := len(fields); n > 0 && len(fields[n-1]) == 0 {
		fields = fields[:n-1] // trailing NUL
	}
	next := func(i *int) (string, error) {
		if *i >= len(fields) {
			return "", fmt.Errorf("diff --raw: missing path after field %d", *i-1)
		}
		s := string(fields[*i])
		*i++
		return s, nil
	}

	var out []FileChange
	for i := 0; i < len(fields); {
		header, _ := next(&i)
		parts := strings.Fields(strings.TrimPrefix(header, ":"))
		if !strings.HasPrefix(header, ":") || len(parts) != 5 || parts[4] == "" {
			return nil, fmt.Errorf("diff --raw: bad record header %q", header)
		}
		c := FileChange{OldMode: parts[0], NewMode: parts[1], OldBlob: blobID(parts[2]), NewBlob: blobID(parts[3])}
		if c.OldBlob == "" {
			c.OldMode = ""
		}
		if c.NewBlob == "" {
			c.NewMode = ""
		}
		status := parts[4]
		path, err := next(&i)
		if err != nil {
			return nil, err
		}
		switch status[0] {
		case 'A':
			c.Kind, c.Path = Added, path
		case 'M', 'T', 'U':
			c.Kind, c.Path = Modified, path
		case 'D':
			c.Kind, c.Path = Deleted, path
		case 'R', 'C':
			newPath, err := next(&i)
			if err != nil {
				return nil, err
			}
			if status[0] == 'R' {
				c.Kind, c.Path, c.OldPath = Renamed, newPath, path
			} else {
				c.Kind, c.Path = Added, newPath
				c.OldMode, c.OldBlob = "", "" // the copy's new path had no file in the base
			}
		default:
			return nil, fmt.Errorf("diff --raw: unknown status %q", status)
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Path < out[b].Path })
	return out, nil
}

// blobID returns id, or "" if it is all zeros: git's "no file" in --raw
// output.
func blobID(id string) string {
	if strings.Trim(id, "0") == "" {
		return ""
	}
	return id
}
