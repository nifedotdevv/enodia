# Phase 1 report: Watch

**Gate:** Enodia flags a conflict between two agents before any merge.

**Status:** the gate passes. `make e2e` runs the real binary with scripted agents and flags every conflict before any merge, and Enodia itself never merges or commits. In the [gate demo](#real-agent-demo-results), two real Claude Code sessions, run headless, made colliding changes: Enodia flagged all five conflicting files 0.57 to 0.66 s after the edit that caused each, exactly the files `git merge-tree` reports, with no false alarms.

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
- **CI** (`.github/workflows/ci.yml`) runs vet, `make test` with `-race` and `make e2e` on ubuntu-latest, and `make test-fast` on macos-latest, with git config isolated and every test run fresh (`-count=1`). Both jobs pass on GitHub. The first macOS run failed one test that relied on Linux's large socket buffers; the test was fixed.

## Measured against the PRD budget

These are measured on this machine (Linux, Go 1.27, git 2.53), with 5 agents whose worktrees hold 2,000 files each in 100 folders (518 folder watches).

| Measure | PRD target | Measured |
| --- | --- | --- |
| Idle CPU | About 0% | 0 CPU ticks over 60 s idle (0.000%) |
| Memory for 5 agents | Under 50 MB | 12.2 MB after start and after a minute idle; 13.5 MB peak after a burst of 50 edits and 5 new folders that produced 100 conflicts |
| Hook latency (p99) | Under 50 ms | No hooks yet. Their path, a status request over the socket, took 0.74 ms at p99 on a quiet machine and 5.7 ms today under a load average of 3.5 (200 requests, each a new connection) |
| Change detected to warning ready | Under 2 s | Conflict between two agents, 0.58 to 0.67 s after the conflicting edit; clean overlap, 0.60 to 0.75 s; conflict with main, 0.93 to 1.03 s after the commit; B vs main after A's work lands, 0.88 to 0.97 s (ten `make e2e` runs). A plain edit shows in status after 0.55 to 0.6 s. With real agents in the gate demo: conflicts 0.57 to 0.66 s, overlaps 0.54 to 0.64 s, `vs main` 0.97 s after the merge |
| Hook timeout before failing open | 200 ms | Phase 2 |

More numbers:

- **Background priority:** every daemon thread runs at nice 10.
- **A stuck merge check** leaves status latency unchanged (p99 0.9 ms today) and edits still show up within about 0.6 s.
- **The whole `enodia status` command**, including starting the process and finding the repository, took 5.4 ms at p50 and 8.2 ms at p99 on a quiet machine. Today it took 43 and 74 ms, at a time when starting `/bin/true` alone took 16 ms. The command starts itself and one `git rev-parse`, so it depends on how fast the machine starts processes. Phase 2 hooks must not start git on every call.

## Known limitations

- **Tracked files inside ignored folders are not watched.** A file force-added inside an ignored folder (`build/keep.txt` under a `build/` rule) triggers no snapshot when edited. Its change shows up at the agent's next other edit.
- **Conflicts can be briefly stale while worktrees are processed one at a time.** After an edit, an agent's overlaps and conflicts update only once its own snapshot (after 0.5 to 2 s of debounce) and the merge check have run. Each worktree is snapshotted separately, so after edits in two worktrees, status can for a moment pair one agent's new work with the other's previous work. When the base branch moves, status deliberately keeps the previous conflicts until every agent is re-checked (about 1 s, 10 s at most), so nothing goes missing in between.
- **macOS is untested by hand.** Everything builds for macOS, and the quick tests pass on a real Mac in CI (macos-latest, arm64). The tests that wait in real time, kqueue file watching under load and the end-to-end test have not run on a Mac, and nobody has used Enodia there. On macOS the peer user ID is not checked; the socket's 0600 mode and 0700 folder keep other users out.
- **Repositories using git's reftable backend** get no `HEAD` or base-branch events: a branch switch that changes no file, or a base move, is noticed at the agent's next edit.
- **`enodia status --check` exits 0 if the first merge checks never finished.** This can only happen when `enodia up` returned through its 10 s fallback.
- **Only textual conflicts.** Changes that merge cleanly but break the build or tests are not detected (Phase 3: speculative build and test).
- **The daemon log is rotated only at `enodia up`**, once it is past 10 MB.
- **Windows** builds, but the daemon does not run there.
- **Harness files count as changes.** Claude Code's Bash sandbox creates empty placeholders (`.bashrc`, `.gitconfig`, `.claude/settings.json` and 20 more) in the working folder while a sandboxed command runs. Enodia reports them as new files in every agent, so they fill Overlaps; they never conflict and go away when the command ends.
- **`head` in `status --json` goes stale after a commit.** It comes from the worktree list, which is re-read only when worktrees are added or removed. Conflict checks are not affected: each snapshot reads the worktree's `HEAD` itself. Fixed after Phase 1: the engine now watches each agent's branch ref and reports the head its snapshot read.

## What Phase 2 needs

- **Claims in git refs:** an append-only event log under `refs/enodia/`, written in batches, synced by normal fetch and push.
- **MCP server** in the daemon, with `claim`, `who_owns`, `peers` and `report_done`.
- **Claude Code hooks:** a pre-edit hook that asks the daemon about the file being edited, answers in under 50 ms from memory, and fails open after 200 ms. It must find the daemon without starting git.
- **In-context warnings:** one to three lines built from structured facts (agent, branch, file, conflict type, time), only about the file being edited, never repeated.
- **Re-check a conflict just before warning an agent**, because a stored result can be up to one check cycle old (see the stale-conflict limitation).
- **Protocol:** add `check_edit` and `claim` requests. Protocol version 1 already allows new request types without a version bump.
- **Ignore known harness files** such as the sandbox placeholders above, so they never reach Overlaps or an agent's warnings.
- **Hooks must fail open under memory pressure.** During the gate demo, on a machine swapping hard, one `enodia status` call took over 2 s and hit the client's timeout. A hook has to give up at 200 ms, never wait.
- **Before starting:** a first hand run on a Mac.

## Real-agent demo results

The [gate demo](phase-1-plan.md#gate-demo), run on 2026-12-13 with the checklist's sample project, task prompts and conflict timer. Instead of two interactive sessions, the two agents ran as headless Claude Code sessions (`claude -p`, Claude Code 2.1.346, Opus 5.5), started together, one per worktree. Each could edit files only in its own worktree and run only `go build` and `go test`, inside Claude Code's sandbox with no network. A permission check run beforehand confirmed that git, curl, writes outside the worktree and network connections were all refused. Both agents finished in about 190 s, and both changes build and pass their tests.

| What | Result |
| --- | --- |
| Agents | `agent/rename` renamed `FormatPrice` to `FormatAmount` (5 edits); `agent/ctx` added a `ctx context.Context` parameter and threaded it through `Lines` and `Invoice` (7 edits). Neither committed or ran git |
| First conflicting edit to detection | 0.59 s: `money.go`, both agents' first edit (the timer said 0.60 s) |
| Slowest detection | 0.66 s (`main.go`). All five conflicts took 0.57 to 0.66 s after the edit that completed them; overlaps took 0.54 to 0.64 s |
| Files Enodia flagged as conflicts | `cart.go`, `invoice.go`, `main.go`, `money.go`, `money_test.go`, all content conflicts between `agent/ctx` and `agent/rename` |
| Files `git merge-tree` reports as conflicts | The same five, all `CONFLICT (content)`, after both agents' work was committed |
| False alarms | None. No conflict ever disappeared and came back while the agents worked |
| Missed conflicts | None |
| Did `agent/ctx vs main` replace the pair conflict with no gap? | Yes. After `git merge --ff-only agent/rename`, the five conflicts became `agent/ctx vs main` 0.97 s later. In 6,435 status reads (one every 50 to 80 ms, none failed) and in the daemon log, there was no moment without conflicts |
| Daemon memory during the demo | 13.5 to 13.8 MB |
| Anything confusing in `enodia status` | Claude Code's sandbox placeholders: while the agents' `go build && go test` ran, 23 empty files such as `.bashrc` and `.claude/settings.json` showed up in both agents and filled Overlaps (28 instead of 5) for about 2.5 minutes. They never conflicted (see Known limitations) |

Notes:

- **The timer once printed `no conflicts` for 2 s, at 20:34:54. Enodia did not report that.** A separate recorder polling `enodia status --json` every 50 ms saw all five conflicts the whole time. The checklist's timer then counted a failed `enodia status` call as "no conflicts"; it now prints `status failed` instead. The call most likely failed because the machine was short of memory: 7.3 GB of RAM with 1.7 GB in swap, while running two agent sessions, two first-time Go builds and a browser. Read four minutes after the agents finished, the kernel's pressure counters still showed tasks fully stalled on I/O for 15% of the previous five minutes. The same pressure made each agent's first `go build && go test` take over two minutes, and one Enodia snapshot (`git add -A` on a temp index) hit its 30 s timeout. Enodia showed that agent's error, kept the last results and recovered 11 s later.
- **Both agents tried one shell command first** (`ls && sed -i ...`, `ls && find ... | xargs cat`), which the command filter blocked; both then used the file tools.
- **Everything is kept in `~/enodia-gate`:** the sample repository with both branches committed and `agent/rename` merged into `main`, the agents' full transcripts, every status change, the timer output, the daemon log, the analysis and the harness scripts (`logs/` and `harness/`).
