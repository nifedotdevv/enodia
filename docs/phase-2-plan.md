# Phase 2 plan: Coordinate

## Goal

Tell each agent, in its own context, what other agents are doing to the files it works on before it edits them, and stop it once from editing into a confirmed conflict. Phase 2 adds a fast Claude Code hook, claims stored in git refs, a warning builder with a block-once safety net, `enodia install claude-code`, subagent mode and an MCP server. It builds on the [hooks research spike](research/claude-code-hooks.md) (step 2.0).

**Subagent mode moves up from Phase 3.** The spike showed that every hook call from a subagent carries its `agent_id`, so the hooks Phase 2 builds anyway can tell subagents in one folder apart. The PRD's roadmap now has it in Phase 2.

**Gate:** four Claude Code subagents of one session build a small landing page in one repository. Enodia's warnings reach them and they act on them. At the end every section is there, the page has exactly one shared Button that every section uses, and the brand tokens are exactly as specified. See the [gate demo](#gate-demo).

## Decisions

1. **Warn at the Read, by default.** When an agent reads a file another agent has changed, created or claimed, the facts go into its context with the file's contents, before it writes an edit. Context on the edit itself arrives only after the edit has run (spike, section 3).
2. **Block a confirmed conflict once, as a safety net.** When an agent edits a file with a confirmed conflict it hasn't been told about, the edit is denied once with the facts as the reason, and the retry goes through.
3. **`git config enodia.enforce`** = `off`, `once` or `strict`, default `once`. `off` never blocks; `strict` blocks every edit of a file while its confirmed conflict lasts.
4. **Never block a clean overlap.** Two agents changing one file is a warning; only a conflict merge-tree reports, and the re-check confirms, can be blocked.
5. **Re-check right before warning or blocking,** so no agent acts on a stale merge result.
6. **Hooks fail open at 200 ms and never start git on the hook path.** The daemon answers from memory and from reading files; the hook gives up and prints nothing after 200 ms.
7. **Count warnings sent, blocks issued and retries** in `enodia status`.
8. **Hooks never answer `allow` or `ask`.** `allow` skips the user's permission prompts; `ask` in a headless session denies every later approval in it (spike, section 3).

## How each step runs

1. **Plan:** decide the API, the git commands and the tests.
2. **Code and tests:** write them together.
3. **Checks:** `make test`, `make lint`, `go test -race ./...` and `make e2e` must all pass.
4. **Review:** read the diff against the PRD's design and safety rules and this plan. Update CLAUDE.md and AGENTS.md when a step changes a rule.
5. **Commit:** one commit per step; ask before pushing.

Each step builds on the one before, so they run in order.

## Testing layers

| Layer | What it covers | How |
| --- | --- | --- |
| Unit | Pure logic: hook input, the socket path, the decision table, warning text, the claims format, MCP messages | Table-driven Go tests, no git |
| Integration | Real git: the claims ref, re-checks against real blobs, install | Throwaway repos in `t.TempDir()` with isolated git config, and a temp `HOME`, so no test touches `~/.claude` or `~/.claude.json` |
| Recorded payloads | What Claude Code sends to hooks | Payloads captured in the spike (redacted) as fixtures; no test runs Claude Code |
| End-to-end | The real binary: daemon, hook, CLI and MCP server together | Scripted agents edit worktrees and a shared folder and call `enodia hook claude-code` with recorded payloads |
| Real-agent demo | The gate | Real Claude Code sessions and subagents, run by hand |

## Steps

| Step | Goal |
| --- | --- |
| [2.1 Fast hook path](#21-fast-hook-path) | `enodia hook claude-code` finds the daemon without git, asks one question and fails open at 200 ms |
| [2.2 Claims in git refs](#22-claims-in-git-refs) | An append-only claims log under `refs/enodia/claims`; `enodia claim`; claims in `enodia status` |
| [2.3 Warning builder](#23-warning-builder) | Facts become short warnings at the Read and the edit, a block once per confirmed conflict, `enodia.enforce`, a re-check before acting, and counters |
| [2.4 `enodia install claude-code`](#24-enodia-install-claude-code) | Install and uninstall the hooks in the one settings file every worktree and subagent reads; `enodia doctor` checks them |
| [2.5 Subagent mode](#25-subagent-mode) | Agents are `(session, subagent)`; edits in a shared folder are attributed by hook events; sibling notices; Claude Code's own files stay out of snapshots |
| [2.6 MCP server](#26-mcp-server) | `enodia mcp` with `claim`, `who_owns`, `peers` and `report_done` |
| [2.7 Gate demo](#27-gate-demo) | The Phase 2 flow in `make e2e`, the four-subagent demo, and the Phase 2 report |
| [2.8 Evaluation](#28-evaluation) | Close the gaps 2.7 found (unread Writes, Bash reads, add/add), then a batch of 120 runs over three tasks and four arms, and the hook-latency study |

### 2.1 Fast hook path

**Goal:** a hook call costs the agent as little as possible and can never hold it up.

- **One subcommand of the same binary**, run in exec form: `"command": "/abs/path/enodia", "args": ["hook", "claude-code"], "timeout": 1, "onFailure": "continue"`. `onFailure` makes Code Mode fail open too.
- **Input:** the payload on stdin, read up to 16 MiB (a Write carries the whole file). The hook keeps `session_id`, `agent_id`, `agent_type`, `cwd`, `hook_event_name`, `tool_name`, `tool_use_id` and the file path (`file_path`, or `notebook_path` for NotebookEdit).
- **Finds the daemon without git:** walks up from `cwd` to `.git`. If that is a file, it follows the `gitdir:` line and that folder's `commondir`. It resolves symlinks and hashes the result into the socket path exactly as the daemon does, with the same runtime-folder rules, using the same code.
- **One request, `check_edit`.** The daemon answers from memory with the agent the call belongs to and the facts about the file. In this step the hook prints nothing; what to say is step 2.3.
- **Fails open:** the hook gives up 200 ms after it starts. On any error, timeout, `unknown_type` from an older daemon or unexpected answer, it prints nothing and exits 0.
- **Measured:** the hook's own time from start to exit, by a benchmark, and the daemon's time per request, shown in `enodia status` with the number of hook calls. Claude Code's per-call time comes from its debug log in the demo.

**Acceptance tests**

- The hook finds the daemon's socket for a main checkout, linked worktrees, a bare repository's worktrees, relative worktree paths and symlinked folders, with no git on `PATH`.
- With no daemon, a daemon that never answers, malformed input, a 16 MiB Write or a daemon that doesn't know `check_edit`, it prints nothing and exits 0 within 200 ms.
- Its own time is under 10 ms at p99 on a quiet machine (5 ms until step 2.8, which found process start alone near that), and the daemon answers `check_edit` in under 1 ms at p99.

**Risks**

- **Starting the process is most of the cost.** The spike measured 13 ms at p50 and 29 to 45 ms at p99 under memory pressure, close to the PRD's 50 ms budget, and Enodia can't make it faster. Plan B: `mcp_tool` hooks into the MCP server of step 2.6 (3 ms transport in the spike), at the price of failing while the server is down.
- **A socket path that differs from the daemon's by one character fails silently:** the hook says nothing and nobody notices. Sharing the code with the daemon and a check in `enodia doctor` (step 2.4) cover it.
- **Code Mode fails closed** if `onFailure` is missing, and `onFailure` needs Claude Code 2.1.295 or later.

### 2.2 Claims in git refs

**Goal:** a durable, shared record of who owns which file, readable by every agent on the machine, written without touching anyone's work.

- **Storage:** one ref, `refs/enodia/claims`, pointing at a chain of commits made with `commit-tree --no-gpg-sign` and Enodia's fixed identity. Each commit's tree has `claims.json`, every live claim (so a restart reads one commit), and `events.jsonl`, the events in that batch: claim or release, agent, branch, path, kind, time and a unique ID. The chain is only ever appended to.
- **Writes in batches:** the daemon is the only writer. It writes at most once a second while claims change, and once at shutdown. `update-ref` always names the old value, so if anything else moved the ref, the write fails instead of overwriting it; the daemon then re-reads the ref, re-applies its events and tries again.
- **File-level claims, two kinds:**
  - *First change:* the first agent whose snapshot changes a file, or whose hook events show it creating or editing the file (step 2.5), owns it until that change is gone (undone, or merged into the base) or the agent is removed. The claim then passes to the next agent still changing the file, if any.
  - *Explicit:* `enodia claim <path>...` run in an agent's worktree, or the MCP `claim` tool (step 2.6). It lasts until `enodia claim --release <path>...`, `report_done` or the agent's removal.
- **Claims only inform.** They show up in warnings and `enodia status`; a claim alone never blocks an edit, with one exception from step 2.8: a Write creating a file another agent's worktree has claimed is blocked once (add/add, see step 2.3's table).
- **`enodia init`** checks git (2.38 or later) and creates the ref if it is missing. Running it twice is safe, and the daemon creates the ref on its first write anyway.
- **Protocol:** a new `claim` request; `status` gains the claims.
- **Sync:** all worktrees of a repository share its refs, so every agent on the machine sees one log. Event IDs keep two logs mergeable later. Syncing between machines waits for the team layer, and Enodia never runs fetch or push.
- **gitx:** adds `hash-object -w --stdin`, `mktree` and `update-ref`, the last only for refs under `refs/enodia/` and only with the expected old value.

**Acceptance tests**

- Claims survive a daemon restart; a burst of ten claims makes one commit.
- An update to the ref by anything else is detected and never overwritten; the daemon's events still land after a retry.
- The first agent to change a file owns it until its change is gone, then the claim passes on.
- No ref outside `refs/enodia/`, no index and no working file changes (checked before and after, in a temp repo).
- gitx refuses `update-ref` outside `refs/enodia/` or without an old value.

**Risks**

- **A new write path.** Enodia has only ever written unreferenced objects; this step adds a ref. The gitx allowlist and the before-and-after test above are the guard.
- **The chain grows** by at most one small commit a second while claims change. If it gets large, a later step can squash it into one commit, using the same old-value check.
- **First-change ownership can surprise people** (who owns a file both agents changed). Claims only inform, and `enodia status` shows how each claim was made.

### 2.3 Warning builder

**Goal:** turn the daemon's facts into a few lines of plain text an agent reads at the right moment, and block only when a confirmed conflict would otherwise land unseen.

#### Terms

- A **listener** is the context a warning lands in: `(session_id, agent_id)`; the main thread has no `agent_id`. Its **agent** is the worktree holding the session's folder, or the subagent in a shared folder (step 2.5).
- A **fact** about a file names another agent, or the base branch, and what it is doing to the file: *changing* it, having *created* it, having *claimed* it, or a *conflict* with the listener's agent in it.
- A conflict is **confirmed** when a merge check reported it and the [re-check](#re-check-before-acting) shows the result is still current.
- **Told:** the daemon remembers, per listener and file, every fact it has sent, by warning or by block. No fact is sent twice to one listener. Once a fact has been gone for 30 s it is forgotten, so if it comes back it counts as new, while a conflict that flickers as snapshots catch up is sent only once. When a session starts over with `clear` or `compact`, its context has lost the warnings, so the daemon forgets what it told that session.

#### Decisions for each hook call

Hooks: `PreToolUse` on `Read|Edit|Write|NotebookEdit`, `SessionStart` and `SubagentStart`. "Warn" is `additionalContext`; "block" is `permissionDecision: "deny"` with the facts as the reason; "—" prints nothing.

| Call | What the daemon finds, after the re-check | `off` | `once` (default) | `strict` |
| --- | --- | --- | --- | --- |
| Read | facts the listener hasn't been told | warn | warn | warn |
| Read | nothing new | — | — | — |
| Edit, Write, NotebookEdit | a confirmed conflict the listener hasn't been told about | warn (lands after the edit) | **block** | **block** |
| Edit, Write, NotebookEdit | a confirmed conflict the listener was told about at a Read, that has not yet blocked one of its edits | — | **block** | **block** |
| Edit, Write, NotebookEdit | a confirmed conflict that has already blocked one of the listener's edits | — | — | **block** |
| Write (replacing a file) | a sibling sharing the folder changed or created the file since the writer last read it, or the writer never read it (*unread*) | warn the sibling's change | **block** once | **block** until the writer reads it |
| Write (creating a file) | another agent's worktree has created the file (*add/add*) | warn the other's new file | **block** once | **block** until the writer has read the other's copy |
| Write (creating a file) | another agent's worktree holds the file's claim, and has not created it | warn the claim | **block** once | **block** once (there is no copy to read) |
| Edit, Write, NotebookEdit | other facts the listener hasn't been told | warn (lands after the edit) | warn (lands after the edit) | warn (lands after the edit) |
| Edit, Write, NotebookEdit | only facts already told, or none | — | — | — |
| SessionStart, SubagentStart | other agents are changing, creating or have claimed files | warn: a short roster | warn | warn |

- A block's reason carries every fact about the file the listener hasn't been told, and any conflict it was only warned about at a Read. In `once` each confirmed conflict blocks one edit per listener, told before or not, so its next edit of the file goes ahead: that edit is the **retry**.
- **Changed in step 2.8:** at first, a conflict told at a Read never blocked. The calibration runs showed agents reading the warning and editing anyway, which is the case the safety net exists for, so the first edit is now blocked once even after a warning. Clean overlaps still never block.
- **Added in step 2.8, add/add:** every merge conflict between worktree subagents in the calibration and the first batch runs was add/add: two worktrees creating the same new file. The merge check can only confirm such a conflict after the second Write has made the file, so no edit was ever blocked. A Write that creates a file another agent's worktree has created, or claimed, is now blocked before it runs: once in `once`, the retry going through; in `strict`, until the writer has read the other's copy (a Read or Bash read of that path in the other worktree since its last change), and once for a claim alone. Its reason names the other agent and its worktree and says that merging both would make an add/add conflict. A Write that replaces a file in the writer's own worktree is left to the merge check, and an Edit never creates a file.
- A conflict with the base branch (`feat/a vs main`) is a confirmed conflict like any other.
- The **roster** at the start of a session or subagent lists, per other agent, up to ten files it is changing, has created or has claimed, newest first. Its context arrives before the first prompt (spike, section 3), so an agent starting late learns what already exists before it writes anything.
- Hooks print JSON on stdout and exit 0, never exit 2 (the model would see the hook's command line).

#### Re-check before acting

A stored merge result can be one check cycle old. So each merge check also keeps, for every conflicted file, the blob IDs it merged and the commits it started from: snapshots list changes with `git diff --raw` instead of `--name-status`, and merge checks read merge-tree's conflicted-file lines instead of `--name-only`.

Before any warning that mentions a conflict, and before any block, the daemon hashes the file as it is now in both worktrees (git's blob format, computed in-process, so there is still no git on the request path) and reads both HEADs from their files. For a conflict with the base branch, which has no worktree, it checks that the base's tip is still the commit that was merged.

- **Everything matches:** the result is current, because merging the same inputs gives the same answer.
- **Anything differs:** the result is stale. Nothing is blocked, and the warning leaves the conflict out; it can still say the other agent is changing the file. The daemon asks the engine to snapshot both worktrees now instead of after the debounce, so the next call gets a current answer.

The *changing* fact is re-checked the same way: an agent whose copy of the file is back to the base version is no longer changing it.

#### Warning text

One to three lines, facts only, built from structured data, never from another agent's text. Names and paths are escaped and length-capped. The docs warn that text framed as system orders can trip Claude's prompt-injection defences, which suits Enodia's facts-only rule. For example:

```text
Enodia: feat/payments (worktree ../payments) is also changing api/invoice.go; last change 2 min ago.
Enodia: api/invoice.go is claimed by feat/payments (explicit claim, 10:42).
Enodia: your changes to api/invoice.go conflict with feat/payments (content conflict, checked 10:44:05).
Enodia: your changes to api/invoice.go conflict with main, which changed it after your branch started (content conflict).
Enodia: subagent hero #a1b2 of this session created src/components/Button.js in this folder 40 s ago.
```

A block's reason:

```text
Enodia blocked this edit once: your changes to api/invoice.go conflict with feat/payments (content conflict, re-checked just now). Retrying the edit will go through.
```

In `strict` the last sentence reads: "Edits to this file are blocked while the conflict lasts (enodia.enforce=strict)."

#### Setting, counters and log

- `enodia.enforce` is read from git config when the daemon starts, like the other settings. Any value but `off`, `once` or `strict` stops `enodia up` with an error.
- `enodia status` shows these counters per agent and in total, since the daemon started:

  | Counter | Counts |
  | --- | --- |
  | Warnings sent | at a Read, with an edit, and rosters |
  | Blocks issued | edits denied |
  | Retries | first edit attempt on a file after a block on it |
  | Edits after a warning | first edit of a file that went ahead after the listener was warned about it, so a warned agent that edits anyway leaves a trace |

- The daemon log gets one line per decision: listener, file, facts, re-check result, decision and time, so the demo can be analysed in detail.

**Acceptance tests**

- Every row of the decision table passes with recorded payloads, in each enforce mode.
- A conflict resolved since the last check is neither warned about nor blocked; a clean overlap is never blocked, in any mode.
- No fact is sent twice to one listener; a fact gone for 30 s and back is sent again; `clear` and `compact` reset what a session was told.
- Warning text is built only from structured fields: a branch or path containing newlines or instructions comes out escaped and capped.
- The counters match the calls made; any other `enodia.enforce` value stops `enodia up`.

**Risks**

- **A warning at the Read comes first only if the agent reads the file with the Read tool before editing it.** Newer models can edit a file they haven't read, and reads and edits through Bash aren't hooked. The block covers confirmed conflicts; the demo measures the share of warnings that arrive before the edit.
- **Agents may ignore warnings** (a PRD risk). Short, specific facts, the block for confirmed conflicts and the "edits after a warning" counter make it visible when they do.
- **For about a second after each change to the file**, the re-check can't confirm a conflict, so nothing is blocked then.
- **`SessionStart` with `clear` or `compact`, and context from `SubagentStart`, weren't captured in the spike.** Checked at the start of this step (Claude Code 2.1.353): `SessionStart` fires with `startup`, `resume`, `compact` and `clear`; `compact` keeps the session ID while `clear` starts a new one; `SubagentStart`'s `additionalContext` reaches the subagent, and its payload carries `agent_id`. The payloads are fixtures in `internal/hooks/testdata/claude-code`.
- **Hashing on the request path.** Files over 4 MiB are not hashed, so their conflicts are never confirmed: warnings say only that the other agent is changing the file.
- **`strict` can hold two agents on one file.** The way out is for one of them to undo its change, or for the user to switch to `once`.

### 2.4 `enodia install claude-code`

**Goal:** one command wires Enodia into Claude Code for every session and subagent in the repository, and one command takes it out again.

- **Where:** the main checkout's `.claude/settings.local.json`. It is the one settings file Claude Code reads for sessions in every worktree and for every subagent, and it is never committed (spike, run I). `.claude/settings.json` (committed, read per worktree) and `~/.claude` are left alone. Install may run git to find the main checkout; the hook may not.
- **Checked again with Claude Code 2.1.353** before building: sessions started in a sibling worktree and in a worktree nested under `.claude/worktrees/` ran the main checkout's hooks; a worktree's own `settings.local.json` is read as well, and both files' hooks run. A **bare repository** (including the `.bare` + `.git` file layout) has no main checkout, and there a session ran only its own worktree's file: a file in the bare folder or its parent was ignored. So in a bare repository install writes every worktree's own file, and `enodia doctor` names a worktree added later without one.
- **Merges, never replaces:** every other setting and hook stays as it is. Enodia's entries are recognised by their command (the enodia binary with `hook claude-code`), so a second install changes nothing, a newer one replaces them, and `enodia uninstall claude-code` removes exactly them. The new file is written to a temp file and renamed into place.
- **Entries:** the hooks of steps 2.3 and 2.5, each with the binary's absolute path, `timeout: 1` and `onFailure: "continue"`. Not in agent frontmatter: frontmatter hooks don't run in `-p` sessions (spike, section 2).
- **Kept out of git:** if `git check-ignore` says the file isn't ignored, install adds `/.claude/settings.local.json` to `.git/info/exclude` (shared by all worktrees, never committed) and says so.
- **`enodia doctor`** checks that the hooks are installed, the binary they name exists, the hook finds the daemon's socket from each worktree, the file is ignored, the daemon answers, and Claude Code is 2.1.295 or later. If it finds a sandbox placeholder at `.git/config.lock`, which blocks `git config` writes in every worktree, it says where it comes from.

**Acceptance tests**

- In a temp repo with existing settings and hooks, install keeps every other setting; running it twice changes nothing; uninstall removes exactly Enodia's entries and leaves a byte-identical file when nothing else changed.
- The file ends up ignored by git, without any committed file changing.
- `enodia doctor` reports each failure above in a temp repo built to have it.
- A real session started in a linked worktree, and one in a bare repository's worktree, receive a warning (`make live`, opt-in, never in CI). By hand: a subagent runs the hooks.

**Risks**

- **Damaging the user's settings.** Merge tests with real-world settings files, atomic writes and an exact uninstall are the guard.
- **The binary moves** (an upgrade, a new `GOPATH`): the hooks then name a missing file and fail open silently. `enodia doctor` catches it; install can be re-run.
- **Claude Code's settings format changes quickly.** `doctor` checks the version, and the spike's logging hook can re-run the checks after upgrades.

### 2.5 Subagent mode

**Goal:** subagents of one session, in one folder or in their own worktrees, see each other's work as separate agents.

- **An agent is `(session_id, agent_id)`,** and the main thread is `(session_id, main)`. A subagent is named from its `agent_type` (from `SubagentStart`) and a short ID. Its launch description (from `PostToolUse` on `Agent`) appears in `enodia status` only, never in another agent's context, because it is free text.
- **Shared folder:** subagents in one folder look like one worktree to git, so hook events attribute their edits. A `PreToolUse` on an edit tool marks the file as changed (or created, for a Write of a new file) by that subagent, and the matching `PostToolUse` confirms the edit ran (a blocked edit has none). Marks outlive `SubagentStop`, because the changes stay in the folder, and are dropped at `SessionEnd` or when the file is committed.
- **Sibling notices:** when an agent in a shared folder reads or edits a file another agent changed or created, it gets the warnings of step 2.3. When it creates a new file, the context also lists the files other agents created in the same folder in the last ten minutes, so a second `Button` is noticed right after it is made.
- **Never blocked in a shared folder:** there is nothing to merge, so no conflict is ever confirmed there. Edit's exact-match rule already stops one subagent's edit from silently overwriting another's (spike, section 2).
- **Edits made through Bash** carry no subagent ID. The watcher still sees them, and they are reported as made by "a subagent of session X".
- **Worktree subagents** (`isolation: worktree`) are already team-mode agents. They show their subagent name instead of `worktree-agent-<id>`.
- **Claude Code's own files stay out of snapshots:** nested worktrees under `.claude/worktrees/` (they showed up as added gitlinks in the spike), and the sandbox's placeholders (untracked, empty regular files with no write permission). They never reach Overlaps, claims or warnings.
- **Hooks:** `SubagentStart`, `SubagentStop`, `SessionEnd`, and `PostToolUse` on `Agent` and on `Edit|Write|NotebookEdit`, sent as a new `agent_event` request.

**As built** (differences from the text above, and what it leaves out):

- **Marks come from `PostToolUse`.** The `PreToolUse` only records the edit as waiting, by `tool_use_id`; the mark is made when its `PostToolUse` arrives. So a blocked edit, which has none, leaves no mark.
- **Edits made through Bash** are counted on the folder's worktree row in `enodia status` ("N changed files no hook saw made … in the folder of session X"), not given to siblings, since the reader may be their author. This needs the folder to be a watched worktree: in the main checkout on the base branch (not an agent) Bash edits stay invisible.
- **Claims in a shared folder** still come from snapshots, so they belong to the folder's worktree agent, not to the subagent; hook marks make no first-change claims yet (the claims bullet above says they would).
- **"When the file is committed"** needs git: the mark sweeper runs `rev-parse <HEAD>:<file>` on its own goroutine, after a snapshot, only for folders whose HEAD moved, and compares it with the file hashed in-process.
- **Existing installs** lack the three new hooks: `enodia doctor` reports them as out of date until `enodia install claude-code` runs again.
- **Live proof** (`make live`, `TestParallelSubagentsShareFolder`): one headless session, three parallel subagents (two sharing the main checkout, one `isolation: worktree`), the sandbox on. Where Claude Code's sandbox cannot start (a nested user namespace, as on the machine this was built on), the test plants the spike's 22 placeholders while the subagents work, and logs which it did.

**Acceptance tests**

- Two subagents of one session in one folder: when the second reads a file the first edited, it is warned, and the warning names the first; when the second creates a file next to one the first created, the notice lists the first's file.
- A blocked edit leaves no "changed" mark; marks survive `SubagentStop` and go at `SessionEnd`.
- Sandbox placeholders and nested worktrees under `.claude/worktrees/` never reach Overlaps, in a main checkout that is itself an agent.
- A worktree subagent shows its subagent name in `enodia status`.

**Risks**

- **No blocks in a shared folder.** The gate's shared-folder run relies on warnings alone; the run with `isolation: worktree` exercises the block.
- **Subagents launched together start with an empty roster:** none has written anything yet. The sibling notice on file creation carries that case.
- **Not tested in the spike:** whether `agent_id` survives a resumed subagent, agent teams (in-process teammates also carry `agent_id`), and a Write over a file another subagent changed since the read.
- **The placeholder rule could hide a real file** that is empty, untracked and read-only at once. It hides nothing with content.

### 2.6 MCP server

**Goal:** agents can ask Enodia directly who owns a file and who else is working, and announce what they are about to build.

- **`enodia mcp`**, a stdio MCP server in the same binary: a thin bridge to the daemon's socket. No network listener and no new dependency; the part of MCP it needs (initialize, tools/list, tools/call, ping) is small.
- **Tools:** `claim` (claim or release paths), `who_owns` (a path's claims, the agents changing it and its conflicts), `peers` (the other agents: branch, changed and created files, last change) and `report_done` (releases the caller's explicit claims and marks it done in `enodia status`). Answers are structured facts, under the same rules as warnings.
- **Who is calling:** the agent whose worktree holds the session's folder. For a subagent, a `PreToolUse` hook on `mcp__enodia__.*` records its `tool_use_id`, and the MCP request carries the same ID in `_meta["claudecode/toolUseId"]` (spike, section 2).
- **Registration:** the spike didn't check how Claude Code finds MCP servers for sessions in linked worktrees, so this step starts there. Install registers the server where every worktree's sessions see it without committing a file. It never writes user-level Claude Code config (`~/.claude.json`) unless the user passes a flag for it.

**As built:**

- **Registration, checked with Claude Code 2.1.353:** `.mcp.json` is read from the session's checkout walking up, so the main checkout's reaches nested subagent worktrees but not linked worktrees; `mcpServers` in `settings.local.json` is ignored. Install therefore writes Enodia's entry into every worktree's untracked `.mcp.json` (as text, kept out of git through `info/exclude`), never a committed one and never `~/.claude.json`. A worktree added later needs install again; `enodia doctor` names it. Whether `enabledMcpjsonServers` spares interactive sessions the approval prompt is not checked: `-p` runs never ask.
- **Claims stay per worktree agent.** A subagent sharing a folder claims for the folder's agent; the daemon remembers which subagent made each explicit claim (in memory), names it in answers (`by`, `claimed_by`), and its `report_done` releases only those.
- **Answers** are the daemon's JSON, both as text and `structuredContent`; tool errors are fixed sentences.
- **Live proof** (`make live`, `TestMCPTools`): one headless session in a linked worktree calls all four tools, and so does a subagent it launches; every result, read from Claude Code's own stream, is a JSON object of facts, and the subagent's are attributed to it.

**Acceptance tests**

- A scripted MCP client completes the handshake, lists the four tools and calls each against a temp repo.
- A call carrying a subagent's tool use ID is attributed to that subagent.
- With no daemon, each tool returns an error at once.

**Risks**

- **Registration for linked worktrees is unknown,** and interactive sessions ask before using a project server.
- **Custom subagents with a `tools:` list don't get MCP tools** unless the list names them (spike, run D).
- **Attribution depends on order:** the hook must reach the daemon before the MCP request does. If it doesn't, the call is attributed to the session's main thread.

### 2.7 Gate demo

**Goal:** prove Phase 2 with real agents, and record its numbers.

- **`make e2e`** gains the Phase 2 flow: the real binary, a temp repo and scripted agents calling `enodia hook claude-code` with recorded payloads. It covers a warning at a Read, a block and its retry, `strict`, `off`, a clean overlap never blocked, a conflict resolved since the last check neither warned about nor blocked, sibling notices in a shared folder, claims across a daemon restart, the MCP tools and the counters.
- **The [gate demo](#gate-demo)** by hand, then **`docs/phase-2-report.md`**: what Phase 2 built, its numbers against the budget, its limitations and what Phase 3 needs.
- **A first hand run on a Mac**, carried over from the Phase 1 report, if a Mac is available.

**As built** (results in [docs/phase-2-report.md](phase-2-report.md)):

- **`make e2e`** already covered the Phase 2 flow, step by step:
  - `TestWarnings`: Read warning, block and retry, `strict`, `off`, clean overlap, stale conflict;
  - `TestSubagents`: sibling notices;
  - `TestClaims`: claims across a restart;
  - `TestMCP`: the MCP tools;
  - `TestHook`: fails open;
  - counters throughout.
- **The gate is scripted** (`scripts/gate`, `make gate`): setup, one headless run with or without Enodia, the end-state checker, a transcript analysis and a side-by-side table.
  - Bash is refused: Claude Code runs read-only Bash without asking, and a `cat` never reaches the Read hook.
- **Runs:** two pairs, each one run with Enodia and one without, on Haiku, plus a pilot run with read-only Bash, instead of three runs with Enodia. No worktree run, and no Mac.
- **Results:**
  - Run 1 with Enodia failed on `index.html`: one section loaded of four.
  - Run 1 also showed that a subagent claiming a sibling's file was told `already`. It is now `taken`, with `claimed_by` (fixed in this step).
  - Run 2 with Enodia passed with no collisions.
  - Both runs without Enodia passed, with Claude Code's own stale-write guard doing the work.

**Acceptance tests**

- The Phase 2 end-to-end flow passes in CI.
- The gate demo meets every pass condition below, in each of its three runs.
- `docs/phase-2-report.md` records the numbers.

### 2.8 Evaluation

**Goal:** close the gaps the 2.7 demo found, then measure Enodia over enough runs to see its effect, and explain the hook's latency.

**As built** (results in [docs/phase-2-report.md](phase-2-report.md#step-28-the-batch)):

- **Unread Writes:** a Write replacing a file a sibling in the folder changed or created since the writer last read it is blocked (once; in `strict`, until it reads the file).
- **Bash reads:** the `PreToolUse` hook also runs on Bash. It picks the files out of common read commands (`cat`, `head`, `tail`, `sed -n`, `grep` on named files) and sends only their paths, which the daemon answers as Reads. Bash is never blocked.
- **`once` blocks after a warning too:** calibration showed agents editing on past a Read's warning, so a confirmed conflict now blocks one edit per listener, warned about or not.
- **Add/add:** every worktree conflict in calibration was two worktrees creating the same new file, which the merge check confirms only after the second Write. A Write creating a file another worktree created or claimed is now blocked before it runs (see step 2.3's table).
- **The gate** gained two tasks (`props`, a Go `ui.Button` whose signature changes under existing callers; `registry`, four plugins adding entries to one registry file and table), two worktree arms (`once` and `strict`, each subagent in its own worktree, merged after), read-only Bash, tokens and cost, and per-run overhead (tool calls, Reads, warnings, wall time). `gate batch` runs arms alternating, skips finished runs, stops at a budget and can run in parts; `gate report` gives Wilson 95% intervals and Fisher's exact test.
- **The batch:** 3 tasks × 4 arms (without, with, worktree, worktree-strict) × 10 runs, Haiku, $3.18. Each part's summaries are committed to `gate-results/step-2.8`.
- **Hook latency (A3):** every hook call's time as Claude Code saw it, from the transcripts, against the daemon's own time and the hook process alone.

**Acceptance tests**

- The full suite passes; the add/add, unread and Bash-read blocks each have unit tests and a recorded-payload e2e test.
- The batch's results, overhead and latency are in `docs/phase-2-report.md`.

**Risks**

- **Real agents vary from run to run:** they may not collide, or may not read before editing. The task is built so they must share files, and the demo runs three times.
- **Judging "acted on" means reading transcripts.** The daemon log and the counters narrow it down to the moments that matter.
- **CI can't run real agents,** so CI covers recorded payloads and the demo covers real behaviour.

## Gate demo

The full script is written in step 2.7, once the commands exist. Outline:

### Setup

A script creates a sample repository with a small static landing page, with no dependencies and no build step (HTML, CSS and plain JavaScript modules): `index.html`, which loads the sections; `src/tokens.css`; empty `src/components/` and `src/sections/`; and `TASK.md`, which asks for:

- **Four sections,** hero, features, pricing and FAQ, one file each in `src/sections/`, all loaded by `index.html`.
- **One shared Button component** in `src/components/`, used for every button on the page. Sections don't style buttons themselves.
- **The brand tokens** in `src/tokens.css`, with the exact values `TASK.md` lists. Sections use the tokens and hard-code none of their values.

Nobody is assigned the Button, the tokens or `index.html`: all four section authors need them, which is the collision the gate is about.

### Run

1. `enodia install claude-code`, then `enodia up`, with `enodia.enforce` at its default, `once`.
2. One Claude Code session whose main thread starts four subagents at once, one per section, in the shared folder, each given `TASK.md` and its section.
3. When all four finish, a checker script tests the end state.
4. Three runs. Optional comparisons: the same run with Enodia uninstalled, and one with `isolation: worktree` (each subagent in its own worktree, which exercises the block; its end state is checked after merging the four branches).

### Pass

- **End state, in every run:** the four sections exist and `index.html` loads them; exactly one Button component exists and every section with a button imports it; `src/tokens.css` holds exactly the values in `TASK.md`, and no section hard-codes one of them.
- **Warnings delivered:** every subagent that read, edited or created a file another subagent had changed or created was warned, as the counters, the daemon log and the hook context in its transcript show.
- **Warnings acted on:** after each warning about a file the agent went on to change, its transcript shows it took the warning into account: it read the file again, used the existing component instead of writing its own, or removed a duplicate it had just made.
- **No harm done:** no clean overlap was blocked; sessions carry on normally when the daemon is stopped mid-run (fail open).

### Record

Filled in by the runs in [docs/phase-2-report.md](phase-2-report.md#the-plans-record).

| What | Result |
| --- | --- |
| Warnings sent: at a Read, with an edit, rosters, sibling notices | |
| Share of warnings that arrived before the edit they were about | |
| Warnings acted on, out of warnings about files the agent then changed | |
| Blocks issued, retries, edits after a warning (worktree run) | |
| End-state checks passed, per run; and without Enodia, for comparison | |
| Claude Code's time per hook call: p50, p99 (target: p99 under 50 ms) | |
| The hook's own time: p99 (target: under 10 ms; 5 ms until step 2.8) | |
| Sessions carry on normally with the daemon stopped (fail open) | |
| Daemon memory: `ps -o rss= -p <pid>` | |
| Anything confusing in warnings or `enodia status` | |

## PRD changes

Made with this plan, so the PRD and the plan agree:

- **Roadmap:** subagent mode moves from Phase 3 (Prove) to Phase 2 (Coordinate), and Phase 2's gate becomes "subagents act on warnings".
- **Safety:** "Blocking is opt-in" becomes: by default Enodia blocks at most one edit per confirmed conflict, and only when the agent hasn't been told about it; `enodia.enforce=off` turns blocking off. Blocking writes to claimed files stays the opt-in Phase 4 feature.

## Safety rules this plan changes

- **New git commands:** `hash-object -w --stdin`, `mktree` and `update-ref` (only under `refs/enodia/`, only with the expected old value), for the claims log. Enodia's writes stay inside git's object store and `refs/enodia/`.
- **No repository hooks** (added in step 2.2): every git call sets `core.hooksPath` to the null device and `core.logAllRefUpdates=false`. A `reference-transaction` hook runs on every `update-ref` and can abort it, a `post-index-change` hook ran on every snapshot, and `logAllRefUpdates=always` would write a reflog for `refs/enodia/claims` outside `refs/enodia/`.
- **File reads on the request path:** to re-check a conflict, the daemon reads the edited file in both worktrees. It never writes them, and still runs no git while answering.
- **Writes by install:** `enodia install` and `uninstall`, run by the user, write the main checkout's `.claude/settings.local.json` and one line of `.git/info/exclude`. The daemon writes no file.
- **Blocking is on by default** (`once`), limited to confirmed conflicts: one edit each, per listener (step 2.8: even after a warning at a Read).
- **Hooks never answer `allow` or `ask`.**

## Not in Phase 2

- Function-level claims, and line or symbol detail in warnings (Phase 3, with breaking change alerts).
- Blocking edits to claimed files (the PRD's opt-in enforcement, Phase 4).
- Syncing claims between machines.
- Harnesses other than Claude Code.

## Known limitations

- **The edit that creates a conflict is never blocked.** merge-tree confirms the conflict about a second after the edit lands (debounce, snapshot, check), so the block comes at the agent's next edit of that file. The edit itself carries any untold *changing* fact as context.
- **Files git converts on the way in** (line endings, clean filters such as Git LFS) never match the in-process hash, so their conflicts are never confirmed: no blocks, and warnings say only that the other agent is changing the file.
- **Counters are kept in memory** and reset when the daemon restarts; the daemon log keeps every decision.
- **`enodia.enforce` is read when the daemon starts:** changing it takes `enodia down` and `enodia up`.
