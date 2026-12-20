# Phase 2 report: Coordinate

**Gate:** four Claude Code subagents of one session build a small landing page in one repository. Enodia's warnings reach them and they act on them. At the end every section is there, the page has exactly one shared Button that every section uses, and the brand tokens are exactly as specified.

**Status: the gate passed in one of the two runs with Enodia.**

- **Run 1 (with Enodia) failed one check.** `index.html` loads one section of four: no subagent took on assembling the page. The same run showed a defect in step 2.6:
  - A subagent claiming a file its sibling had already claimed was told `already`, as if it held the file itself.
  - Trusting that answer, the pricing subagent replaced the Button the hero subagent had just made.
  - The defect is fixed in this step: such a claim is now `taken`, and the answer names the sibling.
- **Run 2 (with Enodia, after the fix) passed every check, with no collisions.** Pricing claimed the Button, was told hero had claimed it, and used hero's instead of writing its own.
- **Both runs without Enodia also passed every check.** Claude Code's own guard ("file has been modified since read") stopped stale Edits in both. In run 2 without Enodia, subagents still replaced each other's Button files twice and had four edits fail.
- **Warnings reached the subagents in every run with Enodia, and were acted on.** Enodia sent 11 warnings in run 1 and 5 in run 2, and every one reached the session as hook context. No edit was blocked: by design, subagents sharing a folder are warned and never blocked.

Two runs per arm can't measure Enodia's effect in general. They show what it does and what it misses (see [Findings](#findings)).

## What was built

| Step | What it does | Code |
| --- | --- | --- |
| 2.1 Fast hook path | `enodia hook claude-code`: finds the daemon without git (`.git` file, `gitdir:`, `commondir`), checks the socket's folder is private, sends one request and fails open: it prints nothing after 200 ms and never exits 2 | `internal/hooks`, `internal/daemon/norepo.go` |
| 2.2 Claims in git refs | File-level claims (first change and explicit) in an append-only commit chain under `refs/enodia/claims`, written by the daemon alone, at most once a second; `enodia claim`, `enodia init` | `internal/claims`, `internal/daemon` |
| 2.3 Warning builder | Facts become short warnings: at a Read, with an edit, and as a roster at session and subagent start. A confirmed conflict is blocked once (`enodia.enforce`: `off`, `once`, `strict`). Each conflict is re-checked against the files on disk before anyone is warned or blocked. Counters | `internal/daemon/decide.go`, `internal/hooks/text.go` |
| 2.4 Install | `enodia install claude-code` and `uninstall`, which edit `settings.local.json` as text and give it back byte for byte; `enodia doctor` | `cmd/enodia`, `internal/hooks/settings.go` |
| 2.5 Subagent mode | Every main thread and subagent is an agent, known from hook events. Edits in a shared folder are attributed to the subagent that made them, and siblings get notices. Claude Code's own files stay out of snapshots | `internal/daemon/subagents.go` |
| 2.6 MCP server | `enodia mcp`: `claim`, `who_owns`, `peers`, `report_done`, registered in every worktree's `.mcp.json` | `internal/mcp`, `internal/hooks/mcpjson.go` |
| 2.7 Gate demo | The sample repository and task, a runner that records everything, an end-state checker, a transcript analysis and a side-by-side comparison; `make gate`. Also the fix for sibling claims | `scripts/gate`, `internal/daemon/store.go` |

## Tests

- **199 test functions**, all passing with `make test`, `go test -race ./...`, `make lint` and `make e2e`.
  - By package: `cmd/enodia` 21, `internal/claims` 11, `internal/daemon` 47, `internal/gitx` 12, `internal/hooks` 16, `internal/mcp` 2, `internal/merge` 14, `internal/overlap` 5, `internal/watcher` 48, `test/e2e` 7, `test/live` 4, `scripts/gate` 10.
  - The rest are the hooks spike's own tests.
- **The Phase 2 flow in `make e2e`** runs the real binary against a temp repository, with scripted agents calling the hook with payloads recorded from real sessions:
  - **`TestWarnings`:** a warning at a Read; a block and its retry; `strict` and `off`; a clean overlap never blocked; a conflict that changed since the last check, neither warned about nor blocked.
  - **`TestSubagents`:** sibling notices in a shared folder.
  - **`TestClaims`:** claims across a daemon restart.
  - **`TestMCP`:** the MCP tools.
  - **`TestHook`:** fails open with no daemon.
  - The counters are checked throughout. CI runs it on Linux.
- **`make live`** runs four real headless Claude Code sessions (Haiku), with project settings only and narrow tools:
  - a warning in a session started inside another worktree, and inside a bare repository's worktree;
  - parallel subagents sharing a folder;
  - all four MCP tools, from the main thread and from a subagent.
- **`make gate`** is the demo below. Its checker, transcript reader, summary and comparison have unit tests in `make test`, which never start Claude Code.

## Measured against the budget

Measured on Linux 7.0, Go 1.27.5, git 2.53.

| Measure | Target | Measured |
| --- | --- | --- |
| Daemon's time per hook request | Under 50 ms at p99 | 0.10 to 0.12 ms p50, 0.41 to 0.46 ms p99 in the gate (58 and 75 calls). In `make e2e`, re-check and block: 0.22 ms p50, 0.57 ms p99 |
| The hook's own time, as a whole process (exec to exit) | Under 5 ms at p99 | 3.6 to 3.9 ms p50; 5.6 to 6.3 ms p99 (300 calls each, `make e2e`). The p99 misses the target: most of it is starting a process, which the daemon's 0.6 ms doesn't explain |
| Claude Code's time per hook call (from `hook_started` to `hook_response` in the transcript) | p99 under 50 ms | 8 ms p50 in both runs; p99 121 ms in run 1 (the slowest of 74 calls), 35 ms in run 2 (57 calls). All under the 1 s timeout Claude Code gives the hook |
| Fails open with no daemon | Nothing, within 200 ms | Printed nothing in 3.4 ms (`make e2e`) |
| Daemon memory | Under 50 MB | 14.1 MB and 13.4 MB at the end of the gate runs |

## Gate demo

### Setup

- **`scripts/gate/sample`:** a static landing page with no build step: `index.html`, an empty `src/tokens.css`, empty `src/components/` and `src/sections/`, and `TASK.md`. `TASK.md` asks for:
  - four sections (hero, features, pricing, FAQ), one file each, all loaded by `index.html`;
  - one shared Button in `src/components/Button.js`, used for every button;
  - six brand tokens with exact values, hard-coded nowhere.

  Nobody is assigned the Button, the tokens or `index.html`.
- **`gate run`:**
  - Commits the sample on `main`, then checks out branch `site`, so the main checkout is an agent Enodia watches.
  - With Enodia: runs `enodia install claude-code` and `enodia up`, with `enodia.enforce` at its default, `once`.
  - Starts one headless session: `claude -p`, Claude Code 2.1.353, Haiku. Its prompt is the same in both arms. The main thread reads `TASK.md`, then starts four general-purpose subagents in one message, one per section. It tells each that the other three work in the same folder at the same time, and that the Button, the tokens and `index.html` are shared.
- **Permissions:**
  - Project settings only (`--setting-sources project,local`).
  - No MCP server but Enodia's (`--strict-mcp-config`).
  - Allowed tools: `Agent`, `Read`, `Glob`, `Grep`, `Edit(./**)` and `Write(./**)`, plus Enodia's four MCP tools when it is installed.
  - Bash refused (see the pilot run below).
  - Git uses an isolated config. Claude Code gets the real `HOME` only to find its sign-in.
- **What is recorded:** the full transcript (`stream-json` with hook events), `enodia status` every 250 ms, the daemon log, the daemon's memory and the end state.
  - `gate check` tests the end state.
  - `gate summarize` joins each warn line in the daemon log to the warned tool call in the transcript and to what the agent did next.
  - `gate compare` prints the tables below.

### Pair 1: one run with Enodia, the same task without

| What | With Enodia | Without Enodia |
| --- | --- | --- |
| Session | 58 s, 4 subagents, 72 tool calls | 30 s, 4 subagents, 39 tool calls |
| Warnings sent | 11: 6 at a Read, 5 with a Write. All 11 reached the session as hook context | — |
| Blocks | 0 | — |
| Retries | 0 | — |
| Edits made after a warning about the file | 0 | — |
| Conflicts at the end (Enodia's merge check) | 0 (one folder: nothing to merge) | — |
| Files changed by more than one subagent | 2: `Button.css` and `Button.js` (hero, pricing) | 1: `index.html` (hero, features) |
| Writes that replaced a sibling's change without reading it | 2: pricing replaced hero's `Button.js` and `Button.css` | 0 |
| Failed edits | 2: faq's and pricing's edits of `tokens.css` (modified since read) | 2: pricing's and features' edits of `tokens.css` (modified since read) |
| Every section exists and `index.html` loads it | **no**: 4 of 4 exist, 1 of 4 loaded | yes |
| Exactly one shared Button | yes | yes |
| Brand tokens exactly as specified | yes, none hard-coded | yes, none hard-coded |
| End state passes every check | **no** | **yes** |
| Enodia MCP tool calls (no prompt asked for them) | claim 6, peers 4, who_owns 4, report_done 4 | — |
| Daemon time per hook call | 0.12 ms p50, 0.46 ms p99 (75 calls) | — |
| Daemon memory at the end | 14.1 MB | — |

### Pair 2: after the sibling-claims fix

| What | With Enodia | Without Enodia |
| --- | --- | --- |
| Session | 33 s, 4 subagents, 51 tool calls | 51 s, 4 subagents, 74 tool calls |
| Warnings sent | 5: 1 at a Read, 4 with a Write. All 5 reached the session | — |
| Blocks, retries, edits after a warning | 0, 0, 0 | — |
| Conflicts at the end (Enodia's merge check) | 0 | — |
| Files changed by more than one subagent | 0 | 3: `index.html` (all four), `Button.css` and `Button.js` (hero, pricing) |
| Writes that replaced a sibling's change without reading it | 0 | 2: pricing replaced hero's `Button.js`; hero replaced pricing's `Button.css` |
| Failed edits | 0 | 4: one of `tokens.css`, three of `index.html` (modified since read) |
| Every section exists and `index.html` loads it | yes | yes |
| Exactly one shared Button | yes | yes |
| Brand tokens exactly as specified | yes, none hard-coded | yes, none hard-coded |
| End state passes every check | **yes** | **yes** |
| Enodia MCP tool calls | claim 5, report_done 4, who_owns 2 | — |
| Daemon time per hook call | 0.10 ms p50, 0.41 ms p99 (58 calls) | — |
| Daemon memory at the end | 13.4 MB | — |

### What happened

- **Run 1 with Enodia:**
  - Hero claimed `Button.js`, `Button.css`, `tokens.css` and `index.html` through the MCP server, then created the Button.
  - Five seconds later pricing claimed the same two Button files. It was told `already`, the defect, and wrote both files over hero's, unread.
  - Enodia's warnings that hero had created those files came with pricing's Writes, which is to say after they ran (see Findings).
  - Pricing then read both files again and tried to message hero: "I overwrote src/components/Button.js and src/components/Button.css with my versions by accident". The message never arrived: hero had finished, and no agent by that name was reachable.
  - The Button that remained works with every section.
  - Hero added only its own section to `index.html`. The other three never edited it, so the page loads one section.
- **Run 2 with Enodia:**
  - Hero claimed the Button and the tokens.
  - Pricing claimed the Button too, was told `taken` with `claimed_by` naming hero, and never wrote it.
  - Pricing was warned at its Read of `tokens.css` that hero was changing it, and left the file alone.
  - It read hero's `Button.js` and imported it.
  - The FAQ subagent added all four sections to `index.html`.
  - No file was changed by two subagents, and no edit failed.
- **Without Enodia:**
  - Subagents read the shared files at the start, and later edited them from those stale reads.
  - Claude Code refused every stale Edit ("File has been modified since read"), and each subagent read the file again and retried. This is what kept the end states correct.
  - What it does not catch is a Write to a file the agent never read. In run 2, pricing and hero each wrote a Button file the other had just created.

### The plan's record

| What | Result |
| --- | --- |
| Warnings sent: at a Read, with an edit, rosters, sibling notices | Run 1: 6 at a Read, 5 with a Write. Run 2: 1 at a Read, 4 with a Write. All are sibling notices (one folder); the subagents' rosters were empty, because they started before anything changed |
| Share of warnings that arrived before the edit they were about | Every warning at a Read arrived before the edit, with the file. Of the 9 warnings with a Write, 2 were about the file being written (run 1, pricing's Button), and they arrived after the Write ran. The other 7 were notices about other files the folder's subagents had created |
| Warnings acted on, out of warnings about files the agent then changed | No subagent changed a file after being warned about it at a Read: 0 of 0. Each warning about a file the agent was about to work on was followed by the agent leaving that file to its sibling or reading it before going on: pricing in run 1 (read both Button files again and owned up to the overwrite); faq in run 1 (used the Button and never edited the tokens again); pricing in run 2 (left the Button and the tokens to hero, imported hero's Button) |
| Blocks issued, retries, edits after a warning (worktree run) | 0 in every run: one shared folder, where Enodia warns and never blocks. The worktree run, which would exercise the block, was not done; blocks and retries are covered by `make e2e` with recorded payloads |
| End-state checks passed, per run; and without Enodia, for comparison | With Enodia: run 1 failed (`index.html` loads 1 of 4), run 2 passed. Without: both passed |
| Claude Code's time per hook call: p50, p99 (target: p99 under 50 ms) | 8 ms p50; p99 121 ms (run 1, one call) and 35 ms (run 2) |
| The hook's own time: p99 (target: under 5 ms) | 5.6 to 6.3 ms as a whole process; the daemon's part 0.6 ms |
| Sessions carry on normally with the daemon stopped (fail open) | Not tried in the gate, so as not to disturb the measured runs. `make e2e` checks it: with no daemon the hook prints nothing and exits 0 in 3.4 ms |
| Daemon memory | 14.1 MB and 13.4 MB |
| Anything confusing in warnings or `enodia status` | A Write that creates a file is told about every file the folder's other subagents created in the last 10 minutes. Hero, writing the Button, was told about `features.js`. The notices that matter get lost among them |

**The pilot run.** The first run allowed no Bash, but Claude Code ran read-only commands (`cat`, `ls`, `find`) without asking.

- Subagents read the shared files with `cat`, which never reaches Enodia's Read hook.
- One subagent's Edit of `tokens.css` then failed on a file it had read that way, without a warning.
- From then on `gate run` refuses Bash, so every read goes through the Read tool. The pilot is kept with the others.

## Findings

- **A warning with a Write comes too late for that Write.** Claude Code hands a `PreToolUse` hook's `additionalContext` to the model with the tool's result, after the tool has run (the spike found this in section 3). A warning at a Read arrives with the file, before any edit; one at the edit only explains what just happened. In run 1, pricing read the warning only after it had replaced hero's Button.
- **The gap Claude Code leaves is a Write to a file the agent never read.** Its own guard refuses an Edit or Write of a file changed since the agent last read it. But a file that didn't exist when the agent looked can be written over without a read, and that is exactly how both Button overwrites happened. Enodia sees both sides of this: the hook records every Read, and marks show who created the file. So it could deny such a Write once, with the facts as the reason, and the retry would go through. That would be the first block in a shared folder.
- **Claims are the coordination agents reached for first.** No prompt mentioned them, yet subagents called `claim`, `peers`, `who_owns` and `report_done` in both runs with Enodia. A claim answer that is wrong is therefore costly: the `already` defect directly caused run 1's overwrite. Run 2 shows the corrected answer changing what an agent did.
- **Enodia reports facts about files, not missing work.** Run 1 failed because nobody took on `index.html`. No fact Enodia keeps says "this file needs four entries and has one".
- **Read-only Bash escapes the hooks.** Outside the gate, agents read files with `cat`, `grep` and `sed -n` freely. Those reads get no warning, so warning at the Read only works for agents that use the Read tool.
- **No time cost shows up.** Sessions with Enodia took 58 and 33 s; without it, 30 and 51 s.

## Known limitations

- **One shared folder never blocks.** Edits there are attributed by hook events, not by git, and the edit that overwrites a sibling's file is only explained after it runs (see Findings).
- **Two runs per arm.** Agents vary from run to run (the plan's risk), and Haiku is the only model tried.
- **No worktree run in the gate**, so a real agent was never blocked. The block, retry, `strict` and `off` paths are covered only by `make e2e` with recorded payloads.
- **The hook process's p99 is 5.6 to 6.3 ms**, over the 5 ms target. The daemon answers in 0.6 ms; the rest is starting a process.
- **Sibling claims are remembered in memory only** (`claimedBy`). After a daemon restart, a claim a subagent made is held by the folder's agent with nobody named, and every sibling gets `already` again until one claims afresh.
- **Create notices are noisy:** see the plan's record above.
- **Carried over from the plan:**
  - the edit that creates a conflict is never blocked;
  - files git converts on the way in (line endings, clean filters such as LFS) never have their conflicts confirmed;
  - the counters reset when the daemon restarts;
  - `enodia.enforce` is read only at start.
- **macOS is still untested by hand.** No Mac was available, so the first hand run on a Mac is carried over again.

## What Phase 3 needs

- **Block a Write that replaces a sibling's unread file, once.** When a subagent writes a file another subagent created or changed since this one last read it, deny the Write with the facts as the reason, and let the retry through. Enodia already has every fact this needs (marks and recorded Reads), on the request path.
- **Sibling claims as facts.** A Read or Write of a file a sibling claimed should carry that claim, as other worktrees' claims already do. Sibling claims should also survive a restart, recorded in the claims log with the subagent's session and ID.
- **Fewer, better create notices:** only files in the same folder as the new file, or files the agent has read.
- **Reads through Bash:** a `PreToolUse` hook on Bash that recognises the plain file readers (`cat`, `head`, `sed -n`, `grep` on named files) and warns as at a Read. Free text in the command never goes into a warning.
- **Run the gate again with worktree isolation**, and with a larger model, so real agents meet the block; three runs per arm.
- **Breaking-change alerts and function-level claims**, as the PRD plans, with line and symbol detail in warnings.
- **A first hand run on a Mac.**

## Where the runs are kept

The scratch folder of the session that ran the gate, `/tmp/claude-1000/s/789142693974/scratchpad/gate/`, holds `with/` and `without/` (pair 1), `with-2/` and `without-2/` (pair 2), and `pilot-bash-allowed/`. Each run folder has:

- the repository as the agents left it (`repo/`), with Enodia's install output (`install.txt`);
- the full transcript (`transcript.jsonl`) and Claude Code's stderr;
- every status change (`status-timeline.jsonl`), the status at the peak and at the end, and the last row of each agent (`agents.json`);
- the daemon log;
- the end-state check (`check.json`), the summary (`summary.json`) and `run.json`.

`runs.txt` and `runs-2.txt` hold the runners' output.

`make gate` repeats both runs into a new folder.
