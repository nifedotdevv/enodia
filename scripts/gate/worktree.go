package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Arms are the ways a task is run: with Enodia, without it, and with
// Enodia and every subagent in its own git worktree, merged afterwards,
// so Enodia's merge checks see real conflicts and can block; that last
// with enodia.enforce at once (worktree) or strict (worktree-strict).
// worktree-without is the worktree arms' control: the same subagents,
// worktrees and merges, without Enodia.
var Arms = []string{"with", "without", "worktree-without", "worktree", "worktree-strict"}

// armEnodia reports whether an arm installs and runs Enodia.
func armEnodia(arm string) bool { return arm != "without" && arm != "worktree-without" }

// armEnforce is the enodia.enforce an arm runs with: once (the default)
// unless it says strict.
func armEnforce(arm string) string {
	if strings.HasSuffix(arm, "-strict") {
		return "strict"
	}
	return "once"
}

// AgentType is the subagent type the worktree arm launches, defined in
// the repository's .claude/agents with isolation: worktree.
const AgentType = "part-worker"

// agentFile defines AgentType. It leaves out tools, so the subagent has
// the session's.
const agentFile = `---
name: ` + AgentType + `
description: Does one part of TASK.md, in its own git worktree.
isolation: worktree
---
You do one part of the task in TASK.md, in your own git worktree; the
other parts are done at the same time in other worktrees and merged with
yours afterwards. Do the part you were given, following all of TASK.md.
`

// Integration is the worktree arm's end: each subagent's worktree
// committed and merged into the session's branch, one at a time.
type Integration struct {
	Worktrees []string            `json:"worktrees"`  // the subagents' worktree branches, in merge order
	Committed []string            `json:"committed"`  // those with work left uncommitted, committed by the gate
	Merged    []string            `json:"merged"`     // merged cleanly
	Conflicts map[string][]string `json:"conflicts"`  // branch -> the files that conflicted; the merge was aborted
	Unchanged []string            `json:"unchanged"`  // nothing to merge
	MainDirty bool                `json:"main_dirty"` // the main checkout had changes of its own, committed first
	Error     string              `json:"error,omitempty"`
	// With the merge driver installed: what it combined in each branch's
	// merge, and why a combined result was undone. A rejected branch is
	// listed in Conflicts too.
	Combined map[string][]string `json:"combined,omitempty"`
	Rejected map[string][]string `json:"rejected,omitempty"`
}

// combinedPrefix starts the merge driver's line for each file it combined.
const combinedPrefix = "enodia: combined both sides' additions in "

// worktreePrefix is where Claude Code puts subagents' worktrees.
const worktreePrefix = ".claude/worktrees/"

// integrate commits each subagent worktree's work and merges it into the
// branch checked out in repo, recording conflicts and aborting those
// merges. A merge the merge driver combined anything in is checked with
// merged before it is committed, and undone if that finds problems. Only
// the gate's scratch repository is ever touched.
func integrate(repo string, env []string, merged func(dir string) []string) Integration {
	in := Integration{Conflicts: map[string][]string{}}
	list, err := git(repo, env, "worktree", "list", "--porcelain")
	if err != nil {
		in.Error = err.Error()
		return in
	}
	// git lists worktrees with symlinks resolved (macOS's temp folder is
	// under /var, a link to /private/var): compare resolved paths.
	root := repo
	if r, err := filepath.EvalSymlinks(repo); err == nil {
		root = r
	}
	type wt struct{ path, branch string }
	var wts []wt
	var cur wt
	for _, line := range strings.Split(list+"\n", "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			cur = wt{path: strings.TrimPrefix(line, "worktree ")}
		case strings.HasPrefix(line, "branch "):
			cur.branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case line == "":
			path := cur.path
			if r, err := filepath.EvalSymlinks(path); err == nil {
				path = r
			}
			if rel, err := filepath.Rel(root, path); err == nil && strings.HasPrefix(filepath.ToSlash(rel)+"/", worktreePrefix) && cur.branch != "" {
				wts = append(wts, cur)
			}
			cur = wt{}
		}
	}
	slices.SortFunc(wts, func(a, b wt) int { return strings.Compare(a.branch, b.branch) })
	commit := func(dir, msg string) (bool, error) {
		// Subagents' worktrees sit inside the main checkout: never add them.
		st, err := git(dir, env, "status", "--porcelain", "--untracked-files=all", "--", ".", ":(exclude).claude/worktrees")
		if err != nil || strings.TrimSpace(st) == "" {
			return false, err
		}
		if _, err := git(dir, env, "add", "-A", "--", ".", ":(exclude).claude/worktrees"); err != nil {
			return false, err
		}
		_, err = git(dir, env, "commit", "-q", "--no-verify", "-m", msg)
		return err == nil, err
	}
	for _, w := range wts {
		in.Worktrees = append(in.Worktrees, w.branch)
		if ok, err := commit(w.path, "Work left in "+w.branch); err != nil {
			in.Error = err.Error()
			return in
		} else if ok {
			in.Committed = append(in.Committed, w.branch)
		}
	}
	ok, err := commit(repo, "Changes made in the main checkout")
	if err != nil {
		in.Error = err.Error()
		return in
	}
	in.MainDirty = ok
	for _, w := range in.Worktrees {
		if n, _ := git(repo, env, "rev-list", "--count", "HEAD.."+w); strings.TrimSpace(n) == "0" {
			in.Unchanged = append(in.Unchanged, w)
			continue
		}
		output, mergeErr := gitAll(repo, env, "merge", "--no-ff", "--no-commit", "--no-verify", w)
		var combined []string
		for _, line := range strings.Split(output, "\n") {
			if rest, ok := strings.CutPrefix(line, combinedPrefix); ok {
				combined = append(combined, strings.TrimSuffix(rest, "; review it"))
			}
		}
		if mergeErr == nil {
			var problems []string
			if len(combined) > 0 {
				if in.Combined == nil {
					in.Combined = map[string][]string{}
				}
				in.Combined[w] = combined
				problems = merged(repo)
			}
			if len(problems) == 0 {
				if _, err := git(repo, env, "commit", "-q", "--no-verify", "-m", "Merge "+w); err != nil {
					in.Error = err.Error()
					return in
				}
				in.Merged = append(in.Merged, w)
				continue
			}
			if in.Rejected == nil {
				in.Rejected = map[string][]string{}
			}
			in.Rejected[w] = problems
			files, _ := git(repo, env, "diff", "--cached", "--name-only")
			in.Conflicts[w] = strings.Fields(files)
		} else {
			files, _ := git(repo, env, "diff", "--name-only", "--diff-filter=U")
			in.Conflicts[w] = strings.Fields(files)
		}
		if _, err := git(repo, env, "merge", "--abort"); err != nil {
			in.Error = fmt.Sprintf("merge --abort after %s: %v", w, err)
			return in
		}
	}
	return in
}

// writeAgentFile adds the worktree arm's subagent definition to repo.
func writeAgentFile(repo string) error {
	dir := filepath.Join(repo, ".claude", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, AgentType+".md"), []byte(agentFile), 0o644)
}

// baseFile is a path with a subagent worktree's prefix taken off: the
// same file in every worktree.
func baseFile(rel string) string {
	if !strings.HasPrefix(rel, worktreePrefix) {
		return rel
	}
	rest := strings.TrimPrefix(rel, worktreePrefix)
	if _, after, ok := strings.Cut(rest, "/"); ok {
		return after
	}
	return rel
}
