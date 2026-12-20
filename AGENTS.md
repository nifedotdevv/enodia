# Enodia

Enodia is a coordination layer for parallel AI coding agents. It is a single Go binary that runs a local daemon beside agents such as Claude Code, Codex and Cursor. It watches each agent's git worktree, tracks who is changing which files, test-merges agents' work in the background with `git merge-tree`, and warns agents through harness hooks before they edit, so parallel agents stop duplicating work and breaking each other's code.

## Design rules

- **Event-driven, never poll.** React to OS file events and git hooks, debounced; never poll `git status` or the file system on a timer.
- **Hooks are fast and fail open.** A hook answers from in-memory state in under 50 ms. If the daemon is slow or down, the hook returns nothing after 200 ms and the agent carries on as if Enodia were not there.
- **Read-only toward user code.** Never edit files, switch branches, commit, push or touch the real index. Enodia's only writes are git objects and refs under `refs/enodia/`, plus what `enodia install claude-code` writes when the user runs it (see Install). The daemon never writes settings files.
- **Merge checks never use a working folder.** Use `git merge-tree --write-tree` on snapshot commits, inside git's object store, and only for agent pairs that share files. merge-tree exits 1 both for conflicts and for some errors, so exit 1 counts as conflicts only when stdout starts with a tree ID.
- **Facts, not free text.** Build every warning from structured data (agent, branch, file, symbol, time). Never pass one agent's messages, commit text or other free text into another agent's context.
- **Local only.** The socket is readable only by the user's account. No network listener, no telemetry.
- **Standard library first.** Add a dependency only when the standard library cannot reasonably do the job. Current dependencies:
  - `github.com/fsnotify/fsnotify` (with `golang.org/x/sys`): cross-platform OS file events (inotify, kqueue, ReadDirectoryChangesW). The standard library has no equivalent, and the only alternative is polling, which the design rules forbid.

## Running git: `internal/gitx`

`internal/gitx` is the only production code that runs git. Keep these rules when changing it:

- **Allowlist.** Only these subcommands run: `worktree list`, `rev-parse`, `merge-base`, `diff`, `ls-files`, `status`, `read-tree`, `add`, `write-tree`, `merge-tree`, `cat-file`, `check-ignore`, `commit-tree`, `hash-object -w --stdin`, `mktree` (stdin only, no `--missing`), `update-ref` (see below), and `config --get <key>` (read one key; every other `config` form is refused). Anything else, including global options before the subcommand (such as `-c`) and `diff --output`, is refused.
- **`update-ref` only under `refs/enodia/`, only from an old value.** It runs only as `update-ref refs/enodia/<name> <new> <old>`, both full object IDs (old all zeros: the ref must not exist yet), with no options: it can never move a branch, delete a ref or overwrite a ref something else moved.
- **No hooks, no reflogs.** Every call sets `core.hooksPath` to the null device and `core.logAllRefUpdates=false` through `GIT_CONFIG_PARAMETERS`: a `reference-transaction` hook would otherwise run on every `update-ref` (and can abort it), a `post-index-change` hook on every snapshot, and `logAllRefUpdates=always` would start a reflog under `.git/logs/refs/enodia/`. Callers add their own settings with `GIT_CONFIG_COUNT`.
- **Temp index only.** `add` and `read-tree` run only when `GIT_INDEX_FILE` names an absolute path inside the system temp folder, so the real index is never written.
- **`commit-tree` never signs.** It runs only with `--no-gpg-sign` and is refused with any `-S`/`--gpg-sign` flag, because `commit.gpgSign` would otherwise ask for a signing key's passphrase. Snapshot commits use a fixed `enodia` identity and date, so they never depend on the user's identity and the same input gives the same commit; they get no ref.
- **Clean environment.** Inherited variables that redirect git (`GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY`, `GIT_COMMON_DIR`, `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_COUNT`/`KEY_*`/`VALUE_*` and similar) are stripped. Every call sets `GIT_OPTIONAL_LOCKS=0`, `GIT_TERMINAL_PROMPT=0` and `LC_ALL=C`, reads stdin only when the caller passes input (`gitx.Opts.Stdin`) and has a timeout (5 s by default, configurable per call with `gitx.Opts`; snapshots use 30 s).
- **Claude Code's own files never reach a snapshot.** `add` always excludes `.claude/worktrees` (nested subagent worktrees would be added gitlinks), and a snapshot whose added files include sandbox placeholders (empty blob, untracked, a regular file of size 0 with no write bit: `watcher.placeholders`) is written again without them, so they are kept out of the tree, never only out of the change list. This costs nothing unless an added file is empty.
- **Snapshots copy the index, never write it.** The temp index starts as a byte copy of the real index (opened read-only), and `core.splitIndex` is forced off for snapshot calls, because otherwise git writes new `sharedindex.*` files into the repository.
- **Never `git diff HEAD` against a worktree.** It rewrites the real index to refresh timestamps and takes `index.lock`, even with `GIT_OPTIONAL_LOCKS=0`. List changes by diffing trees instead (see `internal/watcher/snapshot.go`).

## Watching: `internal/watcher` engine

- **Never react to the rest of `.git`.** Snapshots write objects there, so reacting would loop forever. Under `.git` the engine reacts only to: each worktree's `HEAD` (branch switch, or a detached HEAD moving: re-snapshot that worktree), each agent's branch's loose ref file (a commit, reset or merge moved the branch, perhaps changing no working file: re-snapshot that agent so its head is current; the folders from `refs/heads` down to it are watched, and watched again when git prunes and recreates them), the base branch's loose ref file and `packed-refs` (re-resolve the base; if it moved, re-snapshot every agent and re-check every overlapping pair and every agent the base has moved past), and the `worktrees` folder (re-read `git worktree list`). It never watches `objects/` or `refs/enodia/`; every other event under `.git` is dropped.
- **One watch per folder.** fsnotify is not recursive on Linux: watch each folder, add watches for new folders as they appear, and skip folders git ignores (checked with `git check-ignore`), nested repositories and symlinks.
- **Debounce per worktree:** 500 ms of quiet, never more than 2 s after the first event.
- **Caps:** one snapshot at a time per worktree; merge checks run on their own worker goroutine, one round at a time, and only for pairs whose shared files or overlap changed. A check result whose inputs changed while it ran is dropped and the pair is checked again.
- **Agents are also checked against the base branch.** When the base has moved past an agent's merge base, the agent's snapshot is test-merged with the base's tip commit (no snapshot for the base), but only if the base changed one of the agent's files since that merge base (one tree diff, cached per merge base and tip). These checks share the worker and its queue, and are reported as `<agent> vs <base>`.
- **A base move never leaves a gap.** While the base moves, the conflicts reported stay as they were until every agent has a snapshot started after the move and no check is waiting or running; then they switch in one step (at most 10 s later). So when A's work lands on the base, `A x B` turns into `B vs main` with no moment showing neither.
- **Nothing waits on a check or a reader.** The coordinator never runs a merge check itself, so file events, snapshots and worktree changes carry on during a slow check. Results go through an outbox that never blocks: a slow reader gets fewer, newer results (latest state wins), never a stalled engine.
- **Watch limits are errors, never a reason to poll.** `Engine.Run` returns an error wrapping `ErrWatchLimit` that says how to raise the limit.

## Claims: `internal/claims`

- **Claims only inform.** They go into status and warnings; a claim alone never blocks an edit.
- **Two kinds, file level.** *First change:* the first agent whose snapshot changes a file (a rename's old path included) owns it until that change is gone or the agent is removed; the claim then passes to the agent that has been changing it longest (ties by name). *Explicit:* `enodia claim`, until `enodia claim --release` or the agent's removal; releasing passes the file on the same way. A file has at most one claim; a claim on a file another agent holds is refused with the holder's claim.
- **Stored in one ref.** `refs/enodia/claims` points at an append-only chain of commits (Enodia's fixed identity, the real time, `commit-tree --no-gpg-sign`). Each tree has `claims.json` (version 1, every live claim, so a restart reads one commit) and `events.jsonl` (the events since the commit before, each with a random ID). A `claims.json` the daemon cannot read, or of a newer version, is never written over: claims then stay in memory and status shows the error.
- **The daemon is the only writer.** It reads the log at start (before the first snapshots), writes at most once a second while claims change, and once at shutdown before releasing its lock. A write names the ref's old value; if something else moved the ref, the daemon reads it again, applies its unwritten events on top (dropping any that no longer change anything) and retries. `enodia init` creates the ref only if it is missing.
- **Restart.** Loaded claims keep their owner while agents report again in any order; a first-change claim goes once its agent reports without that file; claims of agents that are gone go when the engine is ready. A restart that changes nothing writes nothing.
- **Agents by worktree path.** A claim records the agent's ID (its worktree path), and its name and branch at the time; status shows the agent's current name.

## Daemon: `internal/daemon`

- **One daemon per repository**, keyed by a hash of the shared `.git` folder, guarded by an flock on `<key>.lock`. The kernel drops a crashed daemon's lock, so a socket file found while holding the lock is stale and is removed.
- **Files outside the repository.** Socket and lock in `$XDG_RUNTIME_DIR/enodia/` (fallback: a 0700 `enodia-<uid>` folder in the system temp folder); log in `$XDG_STATE_HOME/enodia/<key>/`. Folders 0700, socket 0600; a folder owned by another user is refused.
- **Only this user.** On Linux every connection's peer user ID is checked (`SO_PEERCRED`). Never add a network listener.
- **Answer from memory.** A store drains every engine result at once (so the engine never waits) and requests are answered from it alone, claims included: no git on the request path (the claims writer runs git on its own goroutine). Status must stay under 50 ms. The one exception to memory-only is the re-check before a warning or block (see Hooks), which reads files, never git, and never holds the store's lock while it does.
- **Protocol: JSON lines with a version field `v`.** Add request types and fields without bumping `v`: both sides ignore unknown fields, a new type carries its arguments and answer in a field named after it, and an unknown type gets `unknown_type`. Bump `v` only for a change old clients cannot ignore. Request types: `ping`, `status`, `shutdown`, `check_edit`, `claim` (a folder in no agent's worktree gets `not_agent`), `agent_event`.
- **Background work runs at nice 10** (`daemon.LowerPriority`, which on Linux sets every thread).

## Hooks: `internal/hooks`

- **`enodia hook claude-code` never runs git.** It walks up from the payload's `cwd` (symlinks resolved) to `.git`, follows a `.git` file's `gitdir:` line and that folder's `commondir` (`daemon.FindRepoNoGit`), and hashes the shared `.git` folder with the daemon's own `DefaultPaths`. A test checks the walk against `git rev-parse --git-common-dir` for every worktree layout, and the daemon logs a warning at start if the two disagree, since a wrong socket path fails silently.
- **Fails open within 200 ms of the process starting.** On any error, timeout, `unknown_type` or unexpected answer it prints nothing and exits 0. It never exits 2, even for a usage error: Claude Code reads exit 2 from a `PreToolUse` hook as "block this tool call".
- **Talks only to a socket in this user's private folder.** Before dialling, the hook checks that the socket's folder is a real folder owned by this user and closed to others (`daemon.CheckPrivateDir`): another user could create the fallback folder in the shared temp folder first.
- **Keeps only facts from the payload.** It reads at most 16 MiB of stdin and keeps the IDs, `cwd`, event, tool and file path, and for `PostToolUse` on `Agent` the launched subagent's ID and type and the launch description (free text: capped, shown only in `enodia status`, never in another agent's context). The file's contents, prompts, tool output and last messages are never kept or sent.
- **One request per call.** `PreToolUse`, `SessionStart` and `SubagentStart` send `check_edit`, answered from memory: the agent whose worktree holds `cwd` (the deepest one, since Claude Code nests subagent worktrees in the main checkout) and every change and conflict in the file. `PostToolUse` (on Agent, Edit, Write, NotebookEdit), `SubagentStop` and `SessionEnd` send `agent_event` and print nothing. `enodia status` shows the number of hook calls and the daemon's time per call.
- **The daemon decides; the hook only prints.** The decision table is in `docs/phase-2-plan.md` (step 2.3) and in `daemon.decide`. A listener is `(session_id, agent_id)`; a fact (conflict, changing, created, claimed) is told to a listener once, forgotten 30 s after it is gone, and a `SessionStart` with `clear` or `compact` resets the session. `PreToolUse` on Read warns; on Edit/Write/NotebookEdit an untold confirmed conflict is blocked in `once` and `strict` (warned in `off`), and `strict` blocks again while it lasts. `SessionStart` and `SubagentStart` get a roster (10 files per agent, 10 agents). A clean overlap is never blocked.
- **Output:** `additionalContext` for a warning, `permissionDecision: "deny"` with the facts as the reason for a block, nothing otherwise. Never `allow` or `ask`, and never exit 2. All text is built in `internal/hooks/text.go` from the answer's fields; names and paths are quoted when not plain and capped (names 48, paths 160 characters).
- **Re-check before any conflict is warned about or blocked.** Merge checks keep each conflicted file's blob IDs (merge-tree's stage lines) and both heads; snapshots keep blob IDs (`diff --raw`). The daemon hashes the file in-process as git would (`blob <len>\0`, SHA-1 or SHA-256 by the ID's length; files over 4 MiB, special files and paths through a symlinked folder count as unknown) and reads HEADs and refs from files (loose refs, then `packed-refs`). Anything different, or unknown, is stale: no block, the conflict is left out, and the engine is asked to snapshot those agents now (`Engine.Refresh`, at most every 250 ms per agent). The daemon log has a line per call that warned, blocked or re-checked.
- **`git config enodia.enforce`:** `off`, `once` (default) or `strict`, read when the daemon starts; any other value stops `enodia up`. Counters (warnings, blocks, retries, edits after a warning) per agent and in total are in `enodia status`.
- **Subagent mode (`internal/daemon/subagents.go`).** Every session's main thread and subagent is an agent, ID `session:<session_id>/<agent_id|main>`, named `<agent_type> #<last 4 of agent_id>` or "main thread", known from hook events alone. Subagents sharing a folder look like one worktree to git, so a `PreToolUse` edit that is not blocked waits (by `tool_use_id`, 10 min) for its `PostToolUse`, which marks the file changed, or created for a Write of a missing file. A blocked edit has no `PostToolUse` and leaves no mark. Marks outlive `SubagentStop`; they go at `SessionEnd`, when the agent is unheard of for 30 min, or once the file is committed as it is (the mark sweeper: its own goroutine, woken by snapshots, reads HEAD from files and runs `rev-parse <head>:<file>` only when HEAD moved; never on the request path). A sibling reading, editing or creating a file gets the step 2.3 facts from other agents' marks in its folder (`ThisSession`, `InFolder`), plus, when creating, the files others created there in the last 10 min. Mark facts are never conflicts, so a shared folder never blocks. Marks in another watched worktree are left out: its snapshots already report them. A worktree subagent's worktree (branch `worktree-agent-<agent_id>`) shows the subagent's name everywhere (`store.ref`). Status shows a row per subagent (and per main thread that edited something), an overlap per file two of them marked in one folder, and on a worktree row the sessions working in it and how many changes no hook saw made (Bash, by hand).
- **No test in `make test`, `make e2e` or CI runs Claude Code.** Payloads recorded in the hooks spike are fixtures in `internal/hooks/testdata/claude-code`. Only `make live` (`test/live`, build tag `live`) runs real Claude Code sessions: project settings only, from a temp repository (`--setting-sources project,local`), narrow tools (Read; the subagent test also `Agent`, `Edit(./**)`, `Write(./**)` and `Bash(sleep:*)`, with the sandbox on and unsandboxed commands refused), Haiku, every `CLAUDE*` variable removed, and the real `HOME` only so Claude Code finds its sign-in (git keeps the isolated config).

## Install: `enodia install claude-code`

- **Where Claude Code reads the hooks** (checked with Claude Code 2.1.353, and by `make live`): a session in any worktree, linked or nested under `.claude/worktrees/`, reads the main checkout's `.claude/settings.local.json`, so install writes that one file, which also covers worktrees added later. A bare repository has no main checkout, and Claude Code then reads only each worktree's own file: install writes every worktree's (not Claude Code's subagent worktrees), and a worktree added later needs install again (`enodia doctor` names it). Never `.claude/settings.json` (committed) or `~/.claude`.
- **Edits text, never re-encodes.** `internal/hooks/settings.go` parses the file with byte offsets and inserts Enodia's matcher groups after the last item of each container, in the file's own indentation, line endings and separators; uninstall deletes exactly those bytes, and the events and `hooks` object it emptied, so install then uninstall gives back the same bytes. A file that is not a JSON object is refused, never rewritten.
- **Enodia's hooks are recognised** as command hooks running a binary named `enodia` (or the running binary) with `args: ["hook", "claude-code"]`, `timeout: 1`, `onFailure: "continue"`. A second install changes nothing; one from a moved binary replaces them; a hook someone else added to Enodia's matcher group stays.
- **Writes are atomic and check for other writers:** a temp file in the same folder, the old mode kept, renamed into place only if the file still holds what was read (Claude Code writes permission rules into it); otherwise it starts over, three times at most.
- **Kept out of git:** a committed settings file is refused. If `git check-ignore` says the file is not ignored, install adds a marked two-line block to the shared `info/exclude`; uninstall removes exactly that block.
- **`enodia doctor`** checks git, Claude Code's version (2.1.295+), that the hooks are installed and current in every file Claude Code reads, that the binary they run exists, that the file is ignored, that the hook's no-git walk reaches the daemon's socket from every worktree, that the daemon answers, and runs the installed hook from every worktree with a payload nothing is decided on (a Bash call), checking the daemon counted each call. It warns about Claude Code's sandbox placeholder at `.git/config.lock`.

## Tests

- Tests never run git against a real repository, only against throwaway repos in `t.TempDir()`, built with `internal/gittest`.
- Every git call in tests uses isolated config (`internal/gittest`: empty `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_NOSYSTEM=1`, temp `HOME` and `XDG_CONFIG_HOME`, local user and `commit.gpgsign=false`). No test may ever prompt.
- Unit tests for pure logic, integration tests against temp repos, end-to-end tests with scripted agents.
- The end-to-end test (`test/e2e`, behind the `e2e` build tag, run with `make e2e`) builds and runs the real binary. It stops every daemon it starts and removes every temp folder even when it fails or is interrupted.
- Tests that wait in real time (debounce windows, file events, timeouts) call `gittest.Slow(t)` so `go test -short` skips them.
- `cmd/enodia`'s `TestRunExitCodes` runs in this real repository: give it only cases that fail before any git runs (usage errors). Anything that finds the repository, such as `init` or `claim`, belongs in a test with a temp repo.
- `TestClaimsWriteNothingElse` (`internal/daemon`) compares every file of a temp repository and its worktrees, `.git` included, before and after two daemon runs, with every ref update logged and hooks that record each run: only git's objects and `refs/enodia/claims` may change. Keep it passing when adding a write path.

## Commands

```sh
make build            # bin/enodia
make test             # go test ./... (every unit and integration test)
make test-fast        # go test -short ./... (skips tests that wait in real time)
make e2e              # end-to-end: the real binary, a temp repo, scripted agents
make live             # real Claude Code sessions (opt-in, never in CI; needs a signed-in claude)
make lint             # go vet, the end-to-end test included
go test -race ./...   # must pass before every commit
```

## Git

- Commit only as the repository owner's own git identity (from git config). Never pass `--author` or identity overrides.
- No AI attribution anywhere: no `Co-Authored-By` trailers, "Generated with" lines or similar, in commits, PRs or files.
- One commit per step, after `make test`, `make lint`, `go test -race ./...` and `make e2e` pass.
- Never push without asking first.

## Docs

- [docs/PRD.md](docs/PRD.md): product requirements, architecture, performance budget and roadmap.
- [docs/phase-1-plan.md](docs/phase-1-plan.md): Phase 1's steps and acceptance tests, and its gate demo.
- [docs/phase-1-report.md](docs/phase-1-report.md): what Phase 1 built, its measured numbers and known limitations.
- [docs/phase-2-plan.md](docs/phase-2-plan.md): the current phase's steps, acceptance tests and decisions on warnings and blocking.
- [docs/research-review.md](docs/research-review.md): the research behind the design.
