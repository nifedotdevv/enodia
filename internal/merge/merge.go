package merge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/overlap"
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

// Side is one agent's current work, as merge checks need it.
type Side struct {
	ID   string // agent ID (absolute worktree path), or the base branch's ID
	Name string // display name
	Dir  string // folder to run git in
	Head string // commit checked out
	Tree string // snapshot tree of the full working state; unused for the base
	Base bool   // the base branch's tip: Head is merged as it is, with no snapshot
}

// AgentRef identifies an agent, or the base branch, in a result.
type AgentRef struct {
	ID   string // absolute worktree path, or the base branch's ID
	Name string // display name
	Base bool   // the base branch, not an agent
}

// ConflictType says how a file conflicts. It comes from the stable
// conflict-type strings in merge-tree's informational messages.
type ConflictType string

const (
	ConflictContent         ConflictType = "content"          // both sides changed the same lines
	ConflictAddAdd          ConflictType = "add/add"          // both sides added the file with different content
	ConflictBinary          ConflictType = "binary"           // both sides changed a binary file
	ConflictModifyDelete    ConflictType = "modify/delete"    // one side changed the file, the other deleted it
	ConflictRenameDelete    ConflictType = "rename/delete"    // one side renamed the file, the other deleted it
	ConflictRenameRename    ConflictType = "rename/rename"    // the sides renamed the file to different names
	ConflictRename          ConflictType = "rename"           // a rename collides with another path
	ConflictDirectoryRename ConflictType = "directory-rename" // a directory rename makes the result unclear
	ConflictFileDirectory   ConflictType = "file/directory"   // a file on one side, a directory on the other
	ConflictFileType        ConflictType = "file-type"        // different kinds of entry, such as file and symlink
	ConflictSubmodule       ConflictType = "submodule"        // a submodule could not be merged
	ConflictOther           ConflictType = "other"            // any other conflict git reports
	// ConflictAdditive: both sides only added lines, and the merge driver,
	// which is installed and applies to the file, keeps both.
	ConflictAdditive ConflictType = "additive"
)

// Entry is one side's version of a conflicted file: its mode and blob ID,
// both empty when that side has no file at the path.
type Entry struct {
	Mode, Blob string
}

// FileConflict is one conflicted file.
type FileConflict struct {
	Path string
	Type ConflictType
	// The versions merge-tree merged at Path, from its conflicted-file
	// lines: the merge base's (stage 1), A's (stage 2) and B's (stage 3).
	// With the heads in Conflict, they let the daemon tell, without git,
	// whether the result is still current: merging the same inputs gives
	// the same answer.
	Base, A, B Entry
}

// Conflict is a structured fact: merging two agents' current work would
// conflict in these files.
type Conflict struct {
	A, B  AgentRef       // A.ID < B.ID; for an agent and the base, the agent is A
	Files []FileConflict // sorted by path
	// The commits A's and B's work started from: each agent's HEAD when
	// its snapshot was taken, or the base branch's tip that was merged.
	HeadA, HeadB string
}

// Paths returns the conflicted file paths, sorted.
func (c Conflict) Paths() []string { return paths(c.Files) }

// PairResult is the outcome of test-merging one pair of agents.
type PairResult struct {
	A, B         AgentRef       // A.ID < B.ID; for an agent and the base, the agent is A
	Files        []FileConflict // sorted by path; empty when the merge is clean
	HeadA, HeadB string         // the commits each side's work started from (see Conflict)
	Err          error          // set if the pair could not be checked
}

// Paths returns the conflicted file paths, sorted.
func (r PairResult) Paths() []string { return paths(r.Files) }

func paths(files []FileConflict) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Path
	}
	return out
}

// Conflict returns the result as a Conflict, and false if the pair merged
// cleanly or could not be checked.
func (r PairResult) Conflict() (Conflict, bool) {
	if r.Err != nil || len(r.Files) == 0 {
		return Conflict{}, false
	}
	return Conflict{A: r.A, B: r.B, Files: r.Files, HeadA: r.HeadA, HeadB: r.HeadB}, true
}

// Check test-merges every pair of agents that the overlap index says share
// a file and returns the pairs that conflict. Pairs that share nothing are
// never merged. Failed pairs do not stop the others: their errors are
// joined into the returned error, alongside any conflicts found.
func Check(ctx context.Context, g *gitx.Git, ix *overlap.Index, sides map[string]Side) ([]Conflict, error) {
	var (
		conflicts []Conflict
		errs      []error
	)
	for _, r := range CheckPairs(ctx, g, ix.Pairs(), sides) {
		if r.Err != nil {
			errs = append(errs, r.Err)
		} else if c, ok := r.Conflict(); ok {
			conflicts = append(conflicts, c)
		}
	}
	return conflicts, errors.Join(errs...)
}

// CheckPairs test-merges the given pairs one at a time, in order, and
// returns one result per pair checked. sides maps agent ID to its current
// work; a pair missing a side is skipped. A Base side is the base branch's
// tip commit, merged as it is. Run git in the agent's folder: put the agent
// first (as A) in a pair with the base. If ctx is cancelled, the remaining
// pairs are returned with ctx's error.
func CheckPairs(ctx context.Context, g *gitx.Git, pairs []overlap.Pair, sides map[string]Side) []PairResult {
	commits := map[string]string{} // agent ID → snapshot commit, made once per call
	commitFor := func(s Side) (string, error) {
		if s.Base {
			return s.Head, nil
		}
		if c, ok := commits[s.ID]; ok {
			return c, nil
		}
		c, err := SnapshotCommit(ctx, g, s)
		if err == nil {
			commits[s.ID] = c
		}
		return c, err
	}

	var out []PairResult
	for _, p := range pairs {
		sa, okA := sides[p.A]
		sb, okB := sides[p.B]
		if !okA || !okB {
			continue
		}
		r := PairResult{A: AgentRef{ID: sa.ID, Name: sa.Name, Base: sa.Base}, B: AgentRef{ID: sb.ID, Name: sb.Name, Base: sb.Base},
			HeadA: sa.Head, HeadB: sb.Head}
		if r.Err = ctx.Err(); r.Err != nil {
			out = append(out, r)
			continue
		}
		ca, err := commitFor(sa)
		if err == nil {
			var cb string
			if cb, err = commitFor(sb); err == nil {
				r.Files, err = MergeCommits(ctx, g, sa.Dir, ca, cb)
			}
		}
		if err != nil {
			r.Err = fmt.Errorf("merging %s with %s: %w", sa.Name, sb.Name, err)
		}
		out = append(out, r)
	}
	return out
}

// SnapshotCommit wraps a snapshot's tree in a commit whose parent is the
// agent's HEAD, because merge-tree merges commits, not trees. The commit is
// never signed and gets no ref; it is only an object, cleared by git gc.
func SnapshotCommit(ctx context.Context, g *gitx.Git, s Side) (string, error) {
	out, err := g.RunWith(ctx, s.Dir, gitx.Opts{Env: snapshotEnv},
		"commit-tree", s.Tree, "-p", s.Head, "--no-gpg-sign", "-m", "enodia-snapshot")
	if err != nil {
		return "", fmt.Errorf("snapshot commit for %s: %w", s.Name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// MergeCommits test-merges two commits with `git merge-tree --write-tree`
// and returns the conflicted files, sorted by path, each with its conflict
// type and the versions merged (a's as A, b's as B); none means the merge
// is clean.
// It touches no working folder or ref. merge-tree exits 1 both for
// conflicts and for some errors (such as an unknown commit), so exit 1
// counts as conflicts only when stdout starts with the merged tree's ID.
func MergeCommits(ctx context.Context, g *gitx.Git, dir, a, b string) ([]FileConflict, error) {
	d, err := findDriver(ctx, g, dir)
	if err != nil {
		return nil, err
	}
	run, env, done, err := d.checkFrom(ctx, g, dir, a)
	if err != nil {
		return nil, err
	}
	defer done()
	out, err := g.RunWith(ctx, run, gitx.Opts{Env: env, Timeout: Timeout},
		"merge-tree", "--write-tree", "-z", a, b)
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
		return files, d.classify(ctx, g, dir, env, files)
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

// parseMergeTree reads `merge-tree --write-tree -z` output: the merged
// tree's ID, then one line per version of each conflicted file,
// "<mode> <blob> <stage>\t<path>", each ending in NUL. An empty field ends
// those lines. Informational messages follow, each as <count> NUL <path>
// NUL ... <type> NUL <message> NUL; their stable type strings give each
// file its conflict type. Returns the files sorted by path, once each, with
// the version of each stage. A file with no recognised message gets
// ConflictOther.
func parseMergeTree(out []byte) ([]FileConflict, error) {
	fields := bytes.Split(out, []byte{0})
	if !isObjectID(string(fields[0])) {
		return nil, fmt.Errorf("merge-tree: output does not start with a tree ID: %q", truncate(out))
	}
	byPath := map[string]*FileConflict{}
	var names []string
	i := 1
	for ; i < len(fields) && len(fields[i]) > 0; i++ {
		mode, blob, stage, name, ok := parseStageLine(string(fields[i]))
		if !ok {
			return nil, fmt.Errorf("merge-tree: not a conflicted-file line: %q", truncate(fields[i]))
		}
		f := byPath[name]
		if f == nil {
			f = &FileConflict{Path: name, Type: ConflictOther}
			byPath[name] = f
			names = append(names, name)
		}
		e := Entry{Mode: mode, Blob: blob}
		switch stage {
		case 1:
			f.Base = e
		case 2:
			f.A = e
		case 3:
			f.B = e
		}
	}
	// Messages: skip the empty field that ended the list, then read each
	// <count> <paths...> <type> <message> record.
	for i++; i < len(fields); {
		n, err := strconv.Atoi(string(fields[i]))
		if err != nil || n < 1 || i+n+2 >= len(fields) {
			break // trailing empty field, or output we do not understand
		}
		paths := fields[i+1 : i+1+n]
		typ := conflictType(string(fields[i+1+n]), string(fields[i+2+n]))
		i += n + 3
		if typ == "" {
			continue // informational, such as "Auto-merging"
		}
		for _, p := range paths {
			if f, ok := byPath[string(p)]; ok && rank(typ) > rank(f.Type) {
				f.Type = typ
			}
		}
	}
	sort.Strings(names)
	files := make([]FileConflict, len(names))
	for i, name := range names {
		files[i] = *byPath[name]
	}
	return files, nil
}

// parseStageLine reads one conflicted-file line: "<mode> <blob> <stage>",
// a tab, then the path, which may itself hold tabs.
func parseStageLine(line string) (mode, blob string, stage int, path string, ok bool) {
	info, path, found := strings.Cut(line, "\t")
	parts := strings.Split(info, " ")
	if !found || path == "" || len(parts) != 3 || !isObjectID(parts[1]) {
		return "", "", 0, "", false
	}
	stage, err := strconv.Atoi(parts[2])
	if err != nil || stage < 1 || stage > 3 || len(parts[0]) != 6 {
		return "", "", 0, "", false
	}
	return parts[0], parts[1], stage, path, true
}

// conflictType maps merge-tree's stable conflict-type string to a
// ConflictType, or "" for messages that are not conflicts. The message
// text is read only to tell add/add from other content conflicts; git
// runs with LC_ALL=C, so it is never translated.
func conflictType(typ, msg string) ConflictType {
	switch {
	case typ == "CONFLICT (contents)":
		if strings.HasPrefix(msg, "CONFLICT (add/add)") {
			return ConflictAddAdd
		}
		return ConflictContent
	case typ == "CONFLICT (binary)":
		return ConflictBinary
	case typ == "CONFLICT (modify/delete)":
		return ConflictModifyDelete
	case typ == "CONFLICT (rename/delete)":
		return ConflictRenameDelete
	case typ == "CONFLICT (rename/rename)":
		return ConflictRenameRename
	case typ == "CONFLICT (rename involved in collision)":
		return ConflictRename
	case strings.Contains(typ, "directory rename"):
		return ConflictDirectoryRename
	case typ == "CONFLICT (file/directory)":
		return ConflictFileDirectory
	case typ == "CONFLICT (distinct modes)":
		return ConflictFileType
	case strings.HasPrefix(typ, "CONFLICT (submodule"):
		return ConflictSubmodule
	case strings.HasPrefix(typ, "CONFLICT"):
		return ConflictOther
	}
	return ""
}

// rank orders types when one file gets several messages: a specific type
// (such as binary, which git follows with a content message) wins over
// content, which wins over other.
func rank(t ConflictType) int {
	switch t {
	case ConflictOther:
		return 0
	case ConflictContent:
		return 1
	}
	return 2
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
