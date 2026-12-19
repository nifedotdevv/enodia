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

// ID is the worktree's stable internal key: its absolute, cleaned path.
func (w Worktree) ID() string { return filepath.Clean(w.Path) }

// shortName is the short branch name, or the folder name if HEAD is
// detached.
func (w Worktree) shortName() string {
	if b, ok := strings.CutPrefix(w.Branch, "refs/heads/"); ok {
		return b
	}
	if w.Branch != "" {
		return w.Branch
	}
	return filepath.Base(filepath.Clean(w.Path))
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

// Config controls which worktrees count as agents and what their work is
// compared against. The zero value uses DefaultBase and leaves the base
// branch's worktree out.
type Config struct {
	// Base is the branch agents' work is compared against; DefaultBase if
	// empty. A short name ("main") or a full ref ("refs/heads/main").
	Base string
	// IncludeBaseWorktree makes a worktree checked out on Base count as an
	// agent. By default it is left out: it is usually the developer's own
	// checkout, where finished work lands, not an agent.
	IncludeBaseWorktree bool
	// Enforce is enodia.enforce: EnforceOff, EnforceOnce or EnforceStrict;
	// EnforceOnce if empty. The engine does not use it; the daemon does.
	Enforce string
}

// EnforceMode returns the configured enodia.enforce, or EnforceOnce.
func (c Config) EnforceMode() string {
	if c.Enforce == "" {
		return EnforceOnce
	}
	return c.Enforce
}

// BaseBranch returns the configured base, or DefaultBase.
func (c Config) BaseBranch() string {
	if c.Base == "" {
		return DefaultBase
	}
	return c.Base
}

// onBase reports whether w has the base branch checked out. A detached
// HEAD never counts, even at the base branch's commit.
func (c Config) onBase(w Worktree) bool {
	ref := c.BaseBranch()
	if !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	return w.Branch == ref
}

// Agent is one coding agent: a worktree, a stable ID and a display name.
type Agent struct {
	ID       string // absolute worktree path; the key used everywhere inside Enodia
	Name     string // for people and warnings; unique among the agents named together
	Worktree Worktree
}

// Agents returns the agents among wts, in git's order: every worktree that
// IsAgent, except one checked out on the base branch unless
// cfg.IncludeBaseWorktree is set. Names are assigned with NameAgents.
func Agents(wts []Worktree, cfg Config) []Agent {
	var keep []Worktree
	for _, w := range wts {
		if !w.IsAgent() || (cfg.onBase(w) && !cfg.IncludeBaseWorktree) {
			continue
		}
		keep = append(keep, w)
	}
	return NameAgents(keep)
}

// NameAgents turns worktrees into agents. Each display name is the short
// branch name, or the folder name if HEAD is detached. When names collide,
// each colliding agent gets the shortest trailing part of its path that
// tells them apart, e.g. "scratch (one/scratch)" and "scratch (two/scratch)".
func NameAgents(wts []Worktree) []Agent {
	agents := make([]Agent, len(wts))
	groups := map[string][]int{}
	for i, w := range wts {
		agents[i] = Agent{ID: w.ID(), Name: w.shortName(), Worktree: w}
		groups[agents[i].Name] = append(groups[agents[i].Name], i)
	}
	for name, idx := range groups {
		if len(idx) < 2 {
			continue
		}
		paths := make([]string, len(idx))
		for j, i := range idx {
			paths[j] = agents[i].ID
		}
		for j, suffix := range uniqueSuffixes(paths) {
			agents[idx[j]].Name = name + " (" + suffix + ")"
		}
	}
	return agents
}

// uniqueSuffixes returns, for each path, its last k slash-separated
// components, with the smallest k (at least 1) that makes them all differ.
func uniqueSuffixes(paths []string) []string {
	parts := make([][]string, len(paths))
	longest := 0
	for i, p := range paths {
		parts[i] = strings.Split(strings.Trim(filepath.ToSlash(p), "/"), "/")
		longest = max(longest, len(parts[i]))
	}
	suffix := func(i, k int) string {
		ps := parts[i]
		return strings.Join(ps[max(0, len(ps)-k):], "/")
	}
	for k := 1; ; k++ {
		seen := map[string]bool{}
		out := make([]string, len(paths))
		dup := false
		for i := range paths {
			out[i] = suffix(i, k)
			dup = dup || seen[out[i]]
			seen[out[i]] = true
		}
		if !dup || k >= longest {
			return out
		}
	}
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
