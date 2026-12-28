# Phase 2 report: Coordinate

**Gate:** four Claude Code subagents of one session build a small landing page in one repository. Enodia's warnings reach them and they act on them. At the end every section is there, the page has exactly one shared Button that every section uses, and the brand tokens are exactly as specified.

**Status: Phase 2 is done as engineering, and its gate is partially met.** The safety benefits are proven: blind overwrites of a sibling's file fell from 15 to 0, and add/add conflicts between worktrees were prevented. A pass-rate benefit is not shown: the gate's end state was reached in 8 of 10 runs with Enodia and in 8 of 10 without it, and the plan asked for every run. [Phase 3](phase-3-plan.md) asks whether Enodia can raise the pass rate. In detail:

- **No sibling's file was written over unread with Enodia.** In 10 landing runs without it, subagents replaced a sibling's file they had never read 15 times; with it, 0 times. The unread-Write block (step 2.8) stopped 6 such Writes before they ran.
- **No add/add conflict was left between worktrees.** In 20 landing runs with each subagent in its own worktree, Enodia blocked 49 Writes that would have created a file another worktree had already created or claimed. No run ended with an add/add conflict. Before this rule (step 2.8), every worktree run had at least one.
- **It costs work.** With Enodia, sessions made 26 to 47% more tool calls and took 17 to 21% longer on landing and props. Registry's median time was the same (58 s against 57 s).
- **Worktrees did worse than a shared folder, Enodia or not.** Landing passed in 7 of 20 worktree runs against 16 of 20 in a shared folder (p = 0.01), and registry in 0 of 20. The merges conflict on `index.html` and on the registry files, edits to existing files that Enodia warns about but never blocks while they are clean. The batch has no worktree arm without Enodia, so it cannot say how much of that is isolation alone.
- **Hook calls take 20 ms at p50 and 101 ms at p99 as Claude Code sees them,** missing the PRD's 50 ms p99. The daemon's part is under 1 ms. The rest is starting a process on a loaded machine, worse when hooks run at the same time (see [Hook latency](#hook-latency-a3)).

Step 2.7 ran the demo twice per arm; step 2.8 closed the gaps it found and ran 120 runs over three tasks and four arms.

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
| 2.8 Evaluation | Blocks for a Write over a sibling's unread file and for a Write creating another worktree's file (add/add); `once` blocks after a Read's warning too; reads through Bash answered as Reads. Two more tasks, two worktree arms, `gate batch` and `gate report`, per-run tokens, cost, overhead and hook timing | `internal/daemon/reads.go`, `internal/daemon/addadd.go`, `internal/hooks/bashreads.go`, `scripts/gate` |

## Tests

- **244 test functions**, all passing with `make test`, `go test -race ./...`, `make lint` and `make e2e`.
  - By package: `cmd/enodia` 22, `internal/claims` 11, `internal/daemon` 57, `internal/gitx` 12, `internal/hooks` 21, `internal/mcp` 2, `internal/merge` 14, `internal/overlap` 5, `internal/watcher` 48, `test/e2e` 11, `test/live` 6, `scripts/gate` 33.
  - The rest are the hooks spike's own tests.
- **The Phase 2 flow in `make e2e`** runs the real binary against a temp repository, with scripted agents calling the hook with payloads recorded from real sessions:
  - **`TestWarnings`:** a warning at a Read; a block and its retry; `strict` and `off`; a clean overlap never blocked; a conflict that changed since the last check, neither warned about nor blocked.
  - **`TestSubagents`:** sibling notices in a shared folder.
  - **`TestClaims`:** claims across a daemon restart.
  - **`TestMCP`:** the MCP tools.
  - **`TestHook`:** fails open with no daemon.
  - **`TestUnreadWrite`, `TestAddAddWrite`, `TestBashRead`** (step 2.8): a Write over a sibling's unread file and a Write creating another worktree's new file, each denied once and let through on retry; recorded Bash reads warned about as Reads.
  - The counters are checked throughout. CI runs it on Linux.
- **`make live`** runs four real headless Claude Code sessions (Haiku), with project settings only and narrow tools:
  - a warning in a session started inside another worktree, and inside a bare repository's worktree;
  - parallel subagents sharing a folder;
  - all four MCP tools, from the main thread and from a subagent.
- **`make gate`** is the demo below. Its checker, transcript reader, summary and comparison have unit tests in `make test`, which never start Claude Code.

## Measured against the budget

Measured on Linux 7.0, Go 1.27.5, git 2.53, Claude Code 2.1.353, on an 8-core laptop with 7 GB of memory that was swapping during the batch.

| Measure | Target | Measured |
| --- | --- | --- |
| Daemon's time per hook request | Under 50 ms at p99 | Under 1 ms at p99 in 86 of 90 batch runs; the slowest run's p99 was 14 ms (6,648 calls). In `make e2e`, re-check and block: 0.86 ms p50, 2.2 ms p99 |
| The hook's own time, as a whole process (exec to exit) | Under 10 ms at p99 (5 ms until step 2.8) | Step 2.7, quiet machine: 3.6 to 3.9 ms p50, 5.6 to 6.3 ms p99. Step 2.8, loaded machine: 14 ms p50, 23 to 26 ms p99 in `make e2e`. The step 2.7 binary was just as slow that day (10.6 ms p50), and so was `/bin/true` (2.5 ms against under 1 ms): the machine, not the code |
| Claude Code's time per hook call (from `hook_started` to `hook_response` in the transcript) | p99 under 50 ms | **Missed:** 20 ms p50, 44 ms p90, 101 ms p99, 270 ms max over 6,558 calls in 90 runs; 465 over 50 ms, 6 over 200 ms. Every call well under the hook's 1 s timeout |
| Fails open with no daemon | Nothing, within 200 ms | Printed nothing in 3.4 ms (`make e2e`) |
| Daemon memory | Under 50 MB | At most 14.7 MB at the end of any batch run |

## Step 2.7: the first gate runs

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

## Step 2.8: the batch

### What changed before it

- **Unread Writes are blocked.** Step 2.7 found the gap Claude Code leaves: a Write to a file the agent never read. Such a Write over a sibling's change is now denied once (in `strict`, until the writer reads the file).
- **Reads through Bash reach Enodia.** The hook picks the files out of `cat`, `head`, `tail`, `sed -n` and `grep` on named files, sends only their paths and is answered as for a Read. Bash itself is never blocked. So the gate now allows read-only Bash, as real sessions do.
- **`once` blocks after a Read's warning too.** Calibration showed agents reading a conflict warning and editing anyway.
- **Add/add is blocked before the Write.** Three worktree runs and two calibrations ended with 0 blocks: every merge conflict was two worktrees creating the same `Button.js` and `Button.css`. Each conflict was confirmed only at the snapshot after the Write that made the second file (for example a Write at 11:47:21, confirmed at 11:47:22), and nobody edited those files again, so nothing could be blocked. A Write creating a file another worktree has created or claimed is now denied before it runs. The second calibration after the change blocked 2 such Writes, and the subagent left both files to their owner.
- **The three Enodia landing runs made before this change** were taken out of the batch and run again (kept in `batch-before-add-add/`).

### Setup

- **Tasks** (each with a reference solution the checker passes):
  - `landing`: as in step 2.7.
  - `props`: one subagent changes a shared Go `ui.Button` to take a props struct and must update its existing callers in `layout/`; three write pages that call it. A missed caller breaks the build.
  - `registry`: four subagents each add a plugin file and its entries in one shared `plugins/registry.go` (a slice and a switch) and `PLUGINS.md` (a table).
  - The Go tasks' checker runs only `go build` and `go vet` and reads the code with `go/ast`. It never runs agent code.
- **Arms:**
  - `without`: no Enodia.
  - `with`: Enodia, `once`, one shared folder.
  - `worktree`: Enodia, `once`, and a `part-worker` subagent with `isolation: worktree`, so each subagent works in its own worktree. Afterwards each worktree's work is committed and merged into `site`; a conflicting merge is recorded and aborted, so that work is missing from the end state.
  - `worktree-strict`: the same with `enodia.enforce=strict`.
- **Runs:** 10 per task and arm, 120 in all, arms alternating. Haiku, headless, project settings only, the same prompt in every arm. 2.1 hours of sessions and $3.18 at list price (96M tokens, almost all cache reads), against a $6 cap.

### Results

| Task | Arm | Passed (95% CI) | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Time (s) | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | without | 8/10 (49–94%) | 1.5 | 1.7 | — | — | — | — | 45 | $0.027 |
| landing | with | 8/10 (49–94%) | 0.0 | 1.5 | — | 12.2 | 0.6 | 0.0 | 53 | $0.028 |
| landing | worktree | 5/10 (24–76%) | 0.0 | 3.1 | 0.7 | 7.1 | 3.1 | 2.5 | 101 | $0.038 |
| landing | worktree-strict | 2/10 (6–51%) | 0.0 | 2.4 | 1.0 | 7.0 | 2.4 | 1.4 | 81 | $0.037 |
| props | without | 10/10 (72–100%) | 0.0 | 0.0 | — | — | — | — | 32 | $0.016 |
| props | with | 10/10 (72–100%) | 0.0 | 0.0 | — | 3.5 | 0.0 | 0.0 | 38 | $0.019 |
| props | worktree | 9/10 (60–98%) | 0.0 | 0.2 | 0.0 | 2.3 | 0.0 | 0.0 | 48 | $0.021 |
| props | worktree-strict | 10/10 (72–100%) | 0.0 | 0.0 | 0.0 | 2.2 | 0.0 | 0.0 | 39 | $0.021 |
| registry | without | 10/10 (72–100%) | 0.0 | 7.6 | — | — | — | — | 102 | $0.026 |
| registry | with | 10/10 (72–100%) | 0.0 | 9.2 | — | 18.1 | 0.0 | 0.0 | 74 | $0.034 |
| registry | worktree | 0/10 (0–28%) | 0.0 | 0.3 | 2.0 | 14.8 | 0.3 | 0.3 | 47 | $0.026 |
| registry | worktree-strict | 0/10 (0–28%) | 0.0 | 1.6 | 2.0 | 15.8 | 1.6 | 1.1 | 105 | $0.027 |

Per-run means, except Passed. *Overwrites:* Writes replacing a sibling's change the writer never read. *Failed edits:* tool errors on Edit and Write, Enodia's blocks included. *Merge conflicts:* worktrees whose merge into `site` conflicted. The full report, with Fisher's exact test per arm, is in `gate-results/step-2.8/report.md`.

**Overhead beside pass rate** (means per run; × against `without`):

| Task | Arm | Passed | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | without | 8/10 | 50.0 | 14.6 | — | 45 |
| landing | with | 8/10 | 62.9 (×1.26) | 13.6 | 10.6 | 53 (×1.17) |
| landing | worktree | 5/10 | 75.2 (×1.50) | 7.0 | 6.3 | 101 (×2.22) |
| landing | worktree-strict | 2/10 | 67.5 (×1.35) | 5.6 | 5.9 | 81 (×1.78) |
| props | without | 10/10 | 26.0 | 5.5 | — | 32 |
| props | with | 10/10 | 38.2 (×1.47) | 4.4 | 3.5 | 38 (×1.21) |
| props | worktree | 9/10 | 37.9 (×1.46) | 3.9 | 2.1 | 48 (×1.52) |
| props | worktree-strict | 10/10 | 40.1 (×1.54) | 4.0 | 2.2 | 39 (×1.22) |
| registry | without | 10/10 | 61.8 | 22.8 | — | 102 |
| registry | with | 10/10 | 89.0 (×1.44) | 30.8 | 17.2 | 74 (×0.72) |
| registry | worktree | 0/10 | 57.2 (×0.93) | 10.1 | 12.7 | 47 (×0.46) |
| registry | worktree-strict | 0/10 | 55.4 (×0.90) | 9.5 | 13.5 | 105 (×1.03) |

Registry's mean time without Enodia is pulled up by two runs of 219 and 351 s. The medians are 57 s without and 58 s with.

**Blocks, by what they were for:**

| Task | Arm | Unread Write | Add/add | Confirmed conflict |
| --- | --- | --- | --- | --- |
| landing | with | 6 | — | — |
| landing | worktree | — | 27 | 4 |
| landing | worktree-strict | — | 22 | 2 |
| registry | worktree | — | — | 3 |
| registry | worktree-strict | — | — | 16 |

No other cell had a block.

### What happened

- **Shared folder, with against without.** The pass rates are the same on every task: 8/10, 10/10, 10/10.
  - The difference is in how the agents got there. Without Enodia, landing subagents wrote over a sibling's unread Button or tokens file 15 times in 10 runs; with Enodia, never.
  - Claude Code's own stale-write guard still keeps most end states right without Enodia, at the cost of failed edits and re-reads (7.6 per registry run without, 9.2 with).
  - Enodia's overhead is 26 to 47% more tool calls and 14 to 57% more tokens, about 4 to 31% more cost per run.
- **Add/add in worktrees.**
  - Of the 49 add/add blocks, none led to an add/add merge conflict. After a block, the subagent either left the file to the worktree that had it or read that copy and wrote the same contents. Identical new files merge cleanly: in several runs two or three worktrees hold the same `Button.js` blob.
  - The landing worktree runs that failed did so on `index.html`: a content conflict in 4 `worktree` and 6 `worktree-strict` runs, and in the other 3 failures the page did not load every section.
  - Every subagent edits `index.html`, an existing file, to add its section. While those edits are clean overlaps, Enodia warns and never blocks, by design. By the time a merge check confirms the conflict, the edits are done.
- **Registry in worktrees fails every time.**
  - All four plugins add a line at the same place in `registry.go`'s slice and switch and in `PLUGINS.md`'s table. The first two merges go through; the third and fourth conflict on both files in all 20 runs.
  - Enodia warned about it (15 to 16 warnings a run) and, in `strict`, blocked 16 edits into the confirmed conflicts. That made runs slower (105 s against 47 s) and saved none: adding the line is the work, and a warning cannot make two adjacent insertions merge.
  - Sharing a folder avoids this: the subagents edit one file in turn.
- **`strict` did no better than `once`:** landing 2/10 against 5/10 (p = 0.35), registry 0/10 both. The worktree arms pooled pass landing 7 of 20 times, against 16 of 20 in a shared folder (p = 0.01).
- **Props does not tell the arms apart:** 39 of 40 runs passed. Haiku updated the existing callers every time. The one failure was a worktree subagent that left a scratch copy of the Button in `.checktmp/`, which merged in as a second `func Button`.

## Hook latency (A3)

Every hook call of the 90 Enodia runs, from `hook_started` to `hook_response` in the transcript (6,558 calls), against the daemon's own time from `enodia status` and the hook process timed alone.

| Hook | Calls | p50 | p99 | Max |
| --- | --- | --- | --- | --- |
| PreToolUse:Bash | 1,443 | 26 ms | 110 ms | 185 ms |
| PreToolUse:Read | 889 | 23 ms | 100 ms | 203 ms |
| PreToolUse:Write | 599 | 18 ms | 93 ms | 256 ms |
| PreToolUse:Edit | 488 | 18 ms | 93 ms | 160 ms |
| PostToolUse (Write, Edit, Agent) | 1,364 | 16 to 19 ms | 76 to 99 ms | 240 ms |
| PreToolUse on Enodia's MCP tools | 965 | 18 to 23 ms | 67 to 127 ms | 270 ms |
| SubagentStart, SubagentStop, SessionStart | 810 | 15 to 35 ms | 47 to 190 ms | 193 ms |
| All | 6,558 | 20 ms | 101 ms | 270 ms |

- **The daemon is not the cause.** Its own time was under 1 ms at p99 in 86 of 90 runs, and 14 ms at worst. The hooks that ask it nothing (PostToolUse, SubagentStop) are no faster than the ones that do.
- **Starting the process is most of it.** Timed alone on the same machine that day, the hook took 10.5 ms p50 and 18 to 20 ms p99 even when it found no repository. The step 2.7 binary took the same, and `/bin/true` took 2.5 ms against well under 1 ms on a quiet machine: the laptop was swapping (1.3 GB) with a desktop session open. Claude Code adds about 10 ms of its own per call (20 ms p50 against 10.5).
- **The slow tail comes when hooks run at once.** Of the calls over 50 ms, 63% had another hook in flight or starting within 50 ms, against 27% of all calls. Four hooks started together had a p99 of 37 ms alone, against 21 ms one at a time.
- **The 42 s call before the crash.** One pre-change worktree-strict run (11:49 on December 21) had a 42 s PostToolUse and three calls over 1 s, though the hook's timeout is 1 s. The daemon took 1.5 ms at most in that run. It ran minutes before the boot that ended with disk I/O errors, so it was the machine stalling, not Enodia.
- **What would help:** the plan's Plan B, `mcp_tool` hooks into the MCP server already running for each session (3 ms transport in the spike), would remove process start from every call. The price is that a hook would fail while the server is down.

## Findings

- **A warning with a Write comes too late for that Write.** Claude Code hands a `PreToolUse` hook's `additionalContext` to the model with the tool's result, after the tool has run (the spike found this in section 3). A warning at a Read arrives with the file, before any edit; one at the edit only explains what just happened. So the only way to stop a harmful Write is to block it, which is what both step 2.8 blocks do.
- **Blocking before the Write works where Enodia knows the harm in advance.** The unread-Write and add/add blocks fire on facts Enodia has before the tool runs (who created the file, who read what), and after each block the agent did the right thing: no overwrite and no add/add conflict was left in 30 runs.
- **Edits to an existing shared file are the gap.** `index.html` and the registry files are edited by every part. Those edits are clean overlaps until they conflict, and Enodia never blocks a clean overlap. In a shared folder Claude Code's own guard serialises them; in worktrees nothing does.
- **Worktree isolation hurt these tasks.** Every task here has a file all parts must add to. Isolation turns those additions into merge conflicts that a shared folder never has. Enodia makes worktrees safer for new files, but not for this.
- **Claims are the coordination agents reached for first,** again in the batch: no prompt mentioned them, yet subagents called `claim` in 88 of the 90 runs with Enodia.
- **Enodia reports facts about files, not missing work.** Three landing failures were pages that did not load every section; no fact says a file needs four entries and has fewer.
- **Enodia costs work.** A quarter to a half more tool calls, and about a fifth more time on landing and props. It did not raise a pass rate in this batch, because Claude Code's own guard already recovers from most collisions in a shared folder, at the cost of more failed edits.
- **One model, small tasks.** Everything here is Haiku on tasks a minute long. A stronger model may collide less, or act on warnings better.

## Known limitations

- **The edit that creates a conflict in an existing file is never blocked.** It is a clean overlap until the second edit, and blocking clean overlaps would stop most parallel work.
- **No worktree arm without Enodia,** so the batch cannot separate the cost of isolation from Enodia's effect inside worktrees.
- **Latency misses the PRD's 50 ms p99** as Claude Code measures it (101 ms), on a loaded laptop. A quiet machine was not measured in step 2.8.
- **Bash reads are recognised only for plain readers** (`cat`, `head`, `tail`, `sed -n`, `grep` on named files); globs, variables, subshells, pipes into other commands, scripts and Bash writes are not seen.
- **Add/add is checked only for Writes into the writer's own worktree,** against other worktrees' snapshots and claims. A file created and deleted again between snapshots is not seen.
- **Sibling claims are remembered in memory only** (`claimedBy`). After a daemon restart, a claim a subagent made is held by the folder's agent with nobody named.
- **Create notices are noisy:** a Write that creates a file is told about every file the folder's other subagents created in the last 10 minutes.
- **Carried over from the plan:** files git converts on the way in (line endings, clean filters such as LFS) never have their conflicts confirmed; the counters reset when the daemon restarts; `enodia.enforce` is read only at start.
- **macOS is still untested by hand.**

## What Phase 3 needs

- **Coordinate additions to a shared file.** The failures left are all several parts adding to one existing file. Options: warn at the first edit of a file another agent is also changing in another worktree, with the other's change; or let `claim` mean "I will add the entries", so the others hand theirs over.
- **A worktree arm without Enodia,** and a larger model, so the batch can say what Enodia adds inside worktrees.
- **Faster hooks:** `mcp_tool` hooks into the session's MCP server, or fewer hook events, then measure on a quiet machine.
- **Sibling claims as facts that survive a restart,** recorded in the claims log with the subagent's session and ID.
- **Fewer, better create notices:** only files in the same folder as the new file, or files the agent has read.
- **Breaking-change alerts and function-level claims**, as the PRD plans, with line and symbol detail in warnings.
- **A first hand run on a Mac.**

## Where the runs are kept

- **Step 2.7:** the scratch folder of the session that ran the gate, `/tmp/claude-1000/s/789142693974/scratchpad/gate/`, held `with/` and `without/` (pair 1), `with-2/` and `without-2/` (pair 2) and `pilot-bash-allowed/`, with `runs.txt` and `runs-2.txt`. A copy is in `~/enodia-gate-runs/step-2.7/`, read-only.
- **Step 2.8:** `~/enodia-gate-runs/step-2.8/` holds `batch/<task>/<arm>/<NN>/` (the 120 runs), `batch-before-add-add/` (the three Enodia landing runs from before the add/add block), `calibration*/` and the logs. Every run's `summary.json` and the batch report are committed in `gate-results/step-2.8/`.
- **Each run folder has:**
  - the repository as the agents left it (`repo/`), with Enodia's install output (`install.txt`);
  - the full transcript (`transcript.jsonl`) and Claude Code's stderr;
  - every status change (`status-timeline.jsonl`), the status at the peak and at the end, and the last row of each agent (`agents.json`);
  - the daemon log;
  - the end-state check (`check.json`), the worktree merges (`integration.json`), the summary (`summary.json`) and `run.json`.

`make gate` repeats the step 2.7 pair into a new folder; `go run ./scripts/gate batch` repeats the batch.
