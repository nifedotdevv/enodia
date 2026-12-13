package watcher

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// Worktree is one entry from `git worktree list --porcelain -z`.
type Worktree struct {
	Path        string // absolute path of the worktree folder
	Head        string // commit ID checked out (all zeros if the branch has no commits)
	Branch      string // full ref, e.g. refs/heads/feat/x; empty if detached or bare
	Detached    bool
	Bare        bool
	Locked      bool
	LockReason  string
	Prunable    bool // the folder is gone; git would prune this entry
	PruneReason string
}

// AgentID names the agent working in this worktree: the short branch name,
// or the folder name if HEAD is detached.
func (w Worktree) AgentID() string {
	if b, ok := strings.CutPrefix(w.Branch, "refs/heads/"); ok {
		return b
	}
	if w.Branch != "" {
		return w.Branch
	}
	return filepath.Base(w.Path)
}

// IsAgent reports whether this worktree can host an agent: it has a working
// folder (not bare) that still exists (not prunable).
func (w Worktree) IsAgent() bool { return !w.Bare && !w.Prunable }

// DiscoverWorktrees lists every worktree of the repository containing dir.
func DiscoverWorktrees(ctx context.Context, g *gitx.Git, dir string) ([]Worktree, error) {
	out, err := g.Run(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return ParseWorktreeList(out)
}

// Agents returns the worktrees that can host an agent, in git's order.
func Agents(wts []Worktree) []Worktree {
	var out []Worktree
	for _, w := range wts {
		if w.IsAgent() {
			out = append(out, w)
		}
	}
	return out
}

// ParseWorktreeList parses `git worktree list --porcelain -z` output. Each
// attribute ends with NUL and each record ends with an extra NUL. Unknown
// attributes are ignored so newer git versions still parse.
func ParseWorktreeList(data []byte) ([]Worktree, error) {
	var (
		wts []Worktree
		cur *Worktree
	)
	flush := func() {
		if cur != nil {
			wts = append(wts, *cur)
			cur = nil
		}
	}
	fields := bytes.Split(data, []byte{0})
	for i, f := range fields {
		line := string(f)
		if line == "" {
			flush() // end of record (or trailing NUL)
			continue
		}
		key, val, _ := strings.Cut(line, " ")
		if key == "worktree" {
			flush()
			if val == "" {
				return nil, fmt.Errorf("worktree list: empty path in field %d", i)
			}
			cur = &Worktree{Path: val}
			continue
		}
		if cur == nil {
			return nil, fmt.Errorf("worktree list: %q before any worktree line", key)
		}
		switch key {
		case "HEAD":
			cur.Head = val
		case "branch":
			cur.Branch = val
		case "detached":
			cur.Detached = true
		case "bare":
			cur.Bare = true
		case "locked":
			cur.Locked, cur.LockReason = true, val
		case "prunable":
			cur.Prunable, cur.PruneReason = true, val
		}
	}
	flush()
	return wts, nil
}
