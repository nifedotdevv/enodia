# Phase 1 plan: Watch

## Goal

Get the branch watcher, overlap detection and `enodia status` working with two local agents.

**Gate:** Enodia flags a conflict between two agents before any merge.

## How each step runs

1. **Plan:** decide the API, the git commands and the tests.
2. **Code and tests:** write them together.
3. **Checks:** `make test`, `go vet ./...` and `go test -race ./...` must all pass.
4. **Review:** read the diff against the PRD's design and safety rules.
5. **Commit:** one commit per step.

## Testing layers

| Layer | What it covers | How |
| --- | --- | --- |
| Unit | Pure logic: parsers, allowlists, the overlap index | Table-driven Go tests, no git |
| Integration | Real git behaviour | Throwaway repos in `t.TempDir()` with worktrees and scripted edits; git config isolated so no test can prompt |
| End-to-end | The daemon and CLI working together | Scripted "agents" editing worktrees while the daemon runs |
| Real-agent demo | The gate | Two real harness sessions, one about to break the other |

## Steps

| Step | Goal | Acceptance test |
| --- | --- | --- |
| 1.1 Worktree discovery | A `gitx` wrapper that is the only place git runs (subcommand allowlist, timeout, clean env), plus a parser for `git worktree list --porcelain -z`; each worktree is an agent | Allowlist unit tests; a temp repo with a main worktree and two linked worktrees (one detached) is discovered with the right paths, branches and agent IDs |
| 1.2 Change snapshot | Capture each worktree's state, uncommitted work included, as a git tree using a temp index, then list changed files as one diff from the merge-base to that tree | Committed, uncommitted, new, deleted, renamed and gitignored files are reported correctly; the real index bytes and `git status --porcelain` are unchanged afterwards |
| 1.3 Overlap index | In-memory map from each file to the agents changing it, safe for concurrent use | Unit tests for overlaps, no false overlaps, agent removal and stable ordering; concurrent updates pass under `-race` |
| 1.4 Conflict check | Run `git merge-tree --write-tree` on snapshot trees, but only for agent pairs that share files; and, once the base branch has moved past an agent's merge base, on the agent's snapshot against the base's tip, but only if the base changed one of the agent's files | Two worktrees editing the same lines are reported as a conflict; non-overlapping pairs are never merged; a commit on the base that conflicts with an agent's uncommitted work is reported as `<agent> vs <base>`; when one agent's work is merged into the base, its conflict with another agent turns into that agent's conflict with the base, with no gap |
| 1.5 Event-driven watcher | `fsnotify` plus a debounce (about 0.5 s) triggers re-snapshots, with no polling | An edit in a worktree updates its snapshot within 2 s; idle CPU stays near zero |
| 1.6 Daemon and status | `enodia up` runs the daemon on a user-only Unix socket; `enodia status` lists agents, branches, overlaps and conflicts | End-to-end: two scripted agents create a conflict and `enodia status` shows it |
| 1.7 Gate demo script | A repeatable script for the gate demo | The script shows a conflict flagged before either branch is merged |

## Known limitations

- **Tracked files inside ignored folders are not watched.** The watcher skips any folder that `git check-ignore` reports as ignored, so a file that was force-added (`git add -f`) inside an ignored folder, such as `build/keep.txt` under a `build/` rule, does not trigger a snapshot when edited. Its changes still appear in the next snapshot that another edit triggers.
- **Repositories using git's reftable backend do not get HEAD or base-branch events.** The engine watches each worktree's `HEAD` file, the base branch's loose ref file and `packed-refs`; with `extensions.refStorage=reftable` those files are not where refs live. A branch switch that changes no file, or a base-branch move, is then noticed at the agent's next edit.
