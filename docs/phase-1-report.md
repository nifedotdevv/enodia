# Phase 1 report: Watch

**Gate:** Enodia flags a conflict between two agents before any merge.

**Status:** the automated gate passes. `make e2e` runs the real binary with scripted agents and flags every conflict before any merge, and Enodia itself never merges or commits. The hand-run demo with two real Claude Code sessions is still to do; its results go in [the last section](#real-agent-demo-results).

## What was built

| Part | What it does | Code |
| --- | --- | --- |
| Git access | The only code that runs git: a subcommand allowlist, a clean environment, timeouts, a temp index for every write, and `commit-tree` only with `--no-gpg-sign` | `internal/gitx` |
| Worktree discovery | Each linked worktree is an agent, keyed by its path and named by its branch; the base branch's worktree is left out unless `enodia.includeBaseWorktree` is set | `internal/watcher` |
| Snapshots | Each agent's full working state, uncommitted work included, as a git tree built from a copy of its index; changes are one tree diff from the merge base. The real index, working files and refs are never touched | `internal/watcher` |
| Overlap index | In memory: which agents are changing which files | `internal/overlap` |
| Conflict checks | `git merge-tree --write-tree` on snapshot commits, only for agent pairs that share files, and for an agent against the base branch's tip once the base has moved past the agent's merge base and changed one of its files. Each conflicted file carries a type (content, add/add, modify/delete, rename/delete and others) | `internal/merge`, `internal/watcher` |
| Watcher engine | OS file events with one watch per folder and a 500 ms debounce (2 s at most); a few targeted watches inside `.git` (worktree `HEAD` files, the base branch's ref, `packed-refs`, the worktree list) and nothing else there; merge checks on their own worker, one round at a time; results that never wait for a slow reader; conflicts that switch in one step when the base moves | `internal/watcher` |
| Daemon | One per repository, guarded by a file lock; a Unix socket (0600, in a 0700 folder) checked for the caller's user ID on Linux; a JSON-lines protocol with a version field (`ping`, `status`, `shutdown`); every answer from memory, never from git; background work at nice 10 | `internal/daemon` |
| CLI | `enodia up` (background, or `--foreground`), `down`, `status` (`--json`, `--check`), `doctor`, `version`; settings from `git config` (`enodia.base`, `enodia.includeBaseWorktree`) | `cmd/enodia` |
| Tests and CI | Unit, integration and end-to-end tests; a GitHub Actions workflow for Linux and macOS | `*_test.go`, `test/e2e`, `.github/workflows/ci.yml` |

## Tests

- **94 test functions, 225 runs counting subtests.** All pass with `make test`, `go test -race ./...` and `make e2e`. By package: `cmd/enodia` 5, `internal/daemon` 14, `internal/gitx` 11, `internal/merge` 14, `internal/overlap` 5, `internal/watcher` 44, `test/e2e` 1.
- **`make test-fast`** skips the 26 tests that wait in real time and takes about 2.5 s. The full `make test` takes about 45 s.
- **`make e2e`** builds `bin/enodia`, starts its daemon on a throwaway repository and runs four scenarios: a conflict between two agents, a clean overlap, a commit on main that conflicts with an agent, and one agent's work landing on main while another conflicts with it. It stops the daemon and removes its temp folders on pass, failure and Ctrl-C.
- **Each key safeguard was broken on purpose and a test failed.** This covered merge checks on the worker, dropping stale check results, re-checking after a base move, ignoring Enodia's own writes under `.git`, the base-move freeze, the base-change filter and its cache, the ready signal waiting for checks, and the wall-clock uptime.
- **CI** (`.github/workflows/ci.yml`) runs vet, `make test` with `-race` and `make e2e` on ubuntu-latest, and `make test-fast` on macos-latest, with git config isolated. It has not run on GitHub yet.

## Measured against the PRD budget

These are measured on this machine (Linux, Go 1.27, git 2.53), with 5 agents whose worktrees hold 2,000 files each in 100 folders (518 folder watches).

| Measure | PRD target | Measured |
| --- | --- | --- |
| Idle CPU | About 0% | 0 CPU ticks over 60 s idle (0.000%) |
| Memory for 5 agents | Under 50 MB | 12.2 MB after start and after a minute idle; 13.5 MB peak after a burst of 50 edits and 5 new folders that produced 100 conflicts |
| Hook latency (p99) | Under 50 ms | No hooks yet. Their path, a status request over the socket, took 0.74 ms at p99 on a quiet machine and 5.7 ms today under a load average of 3.5 (200 requests, each a new connection) |
| Change detected to warning ready | Under 2 s | Conflict between two agents, 0.58 to 0.67 s after the conflicting edit; clean overlap, 0.60 to 0.75 s; conflict with main, 0.93 to 1.03 s after the commit; B vs main after A's work lands, 0.88 to 0.97 s (ten `make e2e` runs). A plain edit shows in status after 0.55 to 0.6 s |
| Hook timeout before failing open | 200 ms | Phase 2 |

More numbers:

- **Background priority:** every daemon thread runs at nice 10.
- **A stuck merge check** leaves status latency unchanged (p99 0.9 ms today) and edits still show up within about 0.6 s.
- **The whole `enodia status` command**, including starting the process and finding the repository, took 5.4 ms at p50 and 8.2 ms at p99 on a quiet machine. Today it took 43 and 74 ms, at a time when starting `/bin/true` alone took 16 ms. The command starts itself and one `git rev-parse`, so it depends on how fast the machine starts processes. Phase 2 hooks must not start git on every call.

## Known limitations

- **Tracked files inside ignored folders are not watched.** A file force-added inside an ignored folder (`build/keep.txt` under a `build/` rule) triggers no snapshot when edited. Its change shows up at the agent's next other edit.
- **Conflicts can be briefly stale while worktrees are processed one at a time.** After an edit, an agent's overlaps and conflicts update only once its own snapshot (after 0.5 to 2 s of debounce) and the merge check have run. Each worktree is snapshotted separately, so after edits in two worktrees, status can for a moment pair one agent's new work with the other's previous work. When the base branch moves, status deliberately keeps the previous conflicts until every agent is re-checked (about 1 s, 10 s at most), so nothing goes missing in between.
- **macOS is untested by hand.** Everything builds for macOS. Its quick tests pass on Linux with an emulated macOS temp folder (symlinked, of macOS's length), and CI runs them on macos-latest. The daemon, kqueue file watching and the end-to-end test have not run on a Mac. There, the peer user ID is not checked; the socket's 0600 mode and 0700 folder keep other users out.
- **Repositories using git's reftable backend** get no `HEAD` or base-branch events: a branch switch that changes no file, or a base move, is noticed at the agent's next edit.
- **`enodia status --check` exits 0 if the first merge checks never finished.** This can only happen when `enodia up` returned through its 10 s fallback.
- **Only textual conflicts.** Changes that merge cleanly but break the build or tests are not detected (Phase 3: speculative build and test).
- **The daemon log is rotated only at `enodia up`**, once it is past 10 MB.
- **Windows** builds, but the daemon does not run there.

## What Phase 2 needs

- **Claims in git refs:** an append-only event log under `refs/enodia/`, written in batches, synced by normal fetch and push.
- **MCP server** in the daemon, with `claim`, `who_owns`, `peers` and `report_done`.
- **Claude Code hooks:** a pre-edit hook that asks the daemon about the file being edited, answers in under 50 ms from memory, and fails open after 200 ms. It must find the daemon without starting git.
- **In-context warnings:** one to three lines built from structured facts (agent, branch, file, conflict type, time), only about the file being edited, never repeated.
- **Re-check a conflict just before warning an agent**, because a stored result can be up to one check cycle old (see the stale-conflict limitation).
- **Protocol:** add `check_edit` and `claim` requests. Protocol version 1 already allows new request types without a version bump.
- **Before starting:** the gate demo below, and a first run on a Mac.

## Real-agent demo results

> **PLACEHOLDER: fill in after running the [gate demo](phase-1-plan.md#gate-demo).**

| What | Result |
| --- | --- |
| Date, Claude Code version | |
| First conflicting edit to detection (timer, first conflict line) | |
| Slowest detection seen (timer) | |
| Files Enodia flagged as conflicts | |
| Files `git merge-tree` reports as conflicts | |
| False alarms (flagged, but merge-tree merges them cleanly) | |
| Missed conflicts (merge-tree conflicts Enodia never flagged) | |
| Did `agent/ctx vs main` replace the pair conflict with no gap? | |
| Daemon memory during the demo | |
| Anything confusing in `enodia status` | |

Notes:
