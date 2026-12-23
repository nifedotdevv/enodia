# Phase 3 plan: Prove

## Goal

Phase 2 showed that Enodia stops harm it can see before a tool runs: blind overwrites fell from 15 to 0, and no add/add conflict was left between worktrees. It did not show a better pass rate. Phase 3 asks whether it can, and makes it cheaper to run:

- a **control** that separates the cost of worktree isolation from what Enodia adds to it;
- **additive merges**, the conflict behind every remaining worktree failure: several agents adding lines at the same spot of one shared file;
- **less noise**, since Enodia's extra tool calls are its own MCP tools and notices;
- **faster hooks**, measured on a quiet machine;
- a **re-run** of the evaluation with all of it.

The results come from the gate batch (`scripts/gate`) of step 2.8. See [docs/phase-2-report.md](phase-2-report.md#step-28-the-batch) for its numbers.

**Gate (proposed):** in step 3.5's re-run, on landing or registry, a worktree arm with Enodia passes more often than the worktree arm without it (Fisher's exact p under 0.05, 10 runs each). In the same run, Enodia's shared-folder arm makes at most 20% more tool calls than without.

## Decisions for you before coding

These change what gets built. Each has a recommendation.

1. **Where an additive merge is applied.** Enodia's design rule is read-only toward user code: it never merges, commits or touches a branch.
   - **Recommended:** Enodia detects and classifies additive conflicts, and computes the merged result inside git's object store, as its merge checks do now. Status, warnings and the MCP tools report "these two merge if both additions are kept". Applying the merge stays with whoever merges: in the gate that is `gate`'s own integration step, standing in for the user.
   - **Alternative:** a new opt-in `enodia merge --additive` command that writes the merge into a branch. That would be the first exception to the read-only rule, and needs its own safety review.
2. **What "run build/tests to confirm" may run.**
   - **Recommended:** in the gate, the task's existing checker, which runs only `go build` and `go vet` (never `go test`, so no agent code runs). For landing, its static checks.
   - **Not recommended for now:** running a project's tests from Enodia. That executes agent-written code, which Enodia has never done.
3. **Order of combined additions.** Registry's task asks for `All` and the `PLUGINS.md` table in alphabetical order. A union merge keeps both sides' lines in merge order, ours then theirs (checked with git 2.53). So three plugins added after `Echo,` come out in an alphabetical order only by chance: about 1 in 6.
   - **Recommended:** keep merge order, never reorder lines (reordering is a semantic guess), and report two numbers for registry: the full check, and "builds, vets and has every entry".
   - **Alternative:** combine pure insertions in sorted order when the base's surrounding lines are sorted. This would pass more often and is a heuristic that can be wrong.
4. **Props: redesign, not drop.** It passed 39 of 40 runs because `TASK.md` spells out the new Button for every part.
   - **Recommended:** the page parts are told to use the existing `ui.Button`, and only the button part learns the new signature. In worktrees the pages then build against a Button that is gone by merge time: a semantic conflict with no textual one. This is the PRD's breaking-change case, and it tests whether Enodia's "changing `ui/button.go`" notice reaches the page parts.
   - Drop it if two calibration runs without Enodia still pass.
5. **The MCP tools in the default install.** They are most of Enodia's overhead (below). Step 3.3 measures with and without them before anything is removed.

## Where the overhead comes from

Tool calls per run in step 2.8's batch, without Enodia and with it (shared folder):

| Task | Without | With | Of the difference |
| --- | --- | --- | --- |
| landing | 50.0 | 62.9 | Enodia's MCP tools 13.9, `ToolSearch` 3.9 (loading their schemas); fewer Bash and Edit calls |
| props | 26.0 | 38.2 | MCP tools 10.4, `ToolSearch` 3.9 |
| registry | 61.8 | 89.0 | MCP tools 14.1, `ToolSearch` 4.0, 8.0 more Reads |

The notices' own cost is the re-reads they prompt (registry). The rest is agents choosing to call `claim`, `who_owns`, `peers` and `report_done`, unprompted. A +20% target means at most 60, 31 and 74 calls.

## How each step runs

As in Phase 2:

1. **Plan:** decide the API, the git commands and the tests.
2. **Code and tests:** write them together.
3. **Checks:** `make lint`, `go test -race ./...` and `make e2e` pass before every push.
4. **Review:** read the diff against the PRD, the design rules in CLAUDE.md and this plan. Update CLAUDE.md and AGENTS.md when a step changes a rule.
5. **Commit:** small commits, one change each. Push `nifs` and open a PR into `main` per step; never merge.

Batches of real sessions cost money. Each batch states its runs, estimate and cap before it starts, and stops at the cap.

## Steps

| Step | Goal |
| --- | --- |
| [3.1 Control](#31-control) | A worktree arm without Enodia, run on landing and registry; props redesigned or dropped |
| [3.2 Additive merges](#32-additive-merges) | Detect conflicts that are only additions at the same spot, resolve them by keeping both, confirm with the checker; warn at known hotspots |
| [3.3 Less noise](#33-less-noise) | A notice only when the agent can act on it, short and never repeated; at most +20% tool calls |
| [3.4 Hook latency](#34-hook-latency) | p50 and p99 on a quiet machine, a faster hook process, and the 16 MiB test tolerant of load |
| [3.5 Re-run](#35-re-run) | The evaluation again, every arm, and the report updated |

3.1 comes first, so 3.2 and 3.3 are measured against the control. 3.2, 3.3 and 3.4 do not depend on each other. 3.5 comes last.

### 3.1 Control

**Goal:** separate the cost of isolation from Enodia's effect inside worktrees.

- **A `worktree-without` arm:** the same `part-worker` subagent with `isolation: worktree`, the same merge into `site` afterwards, and no Enodia: no install, no daemon, no MCP server.
- **Runs:** 10 each on landing and registry (20 runs, about $0.50 at step 2.8's prices). The existing `with`, `without`, `worktree` and `worktree-strict` results from step 2.8 stay as they are; the new arm is compared with them, with the same Haiku model and Claude Code version, noted if either changed.
- **Props:** redesigned as in decision 4, then two calibration runs without Enodia, in a shared folder and in worktrees. If both pass, props is dropped from the batch; its task and checker stay, with their tests.
- **Report:** a section in `docs/phase-2-report.md` (or a new `docs/phase-3-report.md`, started here) with the new arm's pass rate, merge conflicts, tool calls and time beside the step 2.8 arms.

**Acceptance tests**

- `gate run -arm worktree-without` installs nothing: no `settings.local.json` hooks, no `.mcp.json`, no daemon socket, which a unit test of the run setup checks.
- Its integration step is the same code as the worktree arms', tested by `TestIntegrate`.
- The redesigned props task's reference solution passes its checker, and a solution that leaves one page on the old Button fails the build.
- 20 runs are recorded and summarised; their summaries are committed to `gate-results/`.

**Risks**

- **Ten runs per arm can't show small effects.** Landing's worktree arms were 5/10 and 2/10. If the control lands between them, 3.1 shows only that isolation, not Enodia, is most of the cost.
- **Claude Code or Haiku may change** between step 2.8 and now, which makes comparing with old arms unfair. Then the `worktree` arm is run again beside the control (20 more runs).

### 3.2 Additive merges

**Goal:** most failures left are several agents adding lines at one spot of a shared file (`index.html`, `plugins/registry.go`, `PLUGINS.md`). Treat that as what it is, an addition by each, and keep both.

- **Detect:** a conflicted file is *additive* when, in every conflict hunk, both sides only added lines and removed or changed none of the base's. The merge check already keeps each conflicted file's base, ours and theirs blob IDs (merge-tree's stage lines). Each side is compared with the base, line by line, either in process (the standard library has no diff, so a small one is written) or with `git diff` between two blob IDs, which `gitx` already allows.
- **Compute the merge in the object store.** Checked with git 2.53:
  - `merge-tree --write-tree` has no union strategy option (`-X union` is refused).
  - It does apply a `merge=union` attribute from the work tree's `.gitattributes`, `info/attributes` or the `attr.tree` setting.
  - In a bare clone, a `.gitattributes` committed in the merged commits was ignored.
  - So Enodia can merge with `attr.tree` naming a tree it writes (the repository's own `.gitattributes` plus `merge=union` for the additive files), passed through `GIT_CONFIG_COUNT` as `gitx` requires. Or it can build the merged blob itself and write it with `hash-object -w --stdin` and `mktree`. Both stay inside the object store, and no file, index or branch is touched.
- **Report:** a new conflict type, `additive`, in status, warnings and `who_owns`. A confirmed additive conflict is never blocked: keeping both is a clean answer. It is still told, as a fact.
- **Confirm (gate):** `gate`'s integration step merges with the additive result when Enodia classified the conflict as additive, runs the task's checker on the merged tree, and falls back to the normal conflict (merge aborted, recorded) if the checker fails or the classification is missing.
- **Hotspots:** a file two or more other agents are adding lines to in their worktrees is a hotspot. An agent that reads or edits it is told, as a fact: which agents are adding to it and where (line ranges in the base version), never their lines' text. Example: `Enodia: feat/a and feat/b are adding lines to plugins/registry.go (after base lines 5 and 11). Adding yours as a separate line keeps the merge additive.` Told once per listener.

**Acceptance tests**

- Unit tests for the classifier, each case its own test: both sides insert at one spot (additive); one side also deletes or changes a base line (not additive); insertions at different spots that still conflict (additive); a file with two hunks, one not additive (not additive); CRLF and no final newline; binary files (never additive).
- An integration test against a temp repo: two worktrees each add a plugin line after `Echo,`. The merge check reports `additive` with the combined tree in the object store. The real index, every worktree's files and every ref outside `refs/enodia/` are unchanged, and `TestClaimsWriteNothingElse` still passes.
- A confirmed additive conflict is never blocked in `once` or `strict`, and a non-additive one still is.
- `gate`'s integration step: an additive conflict whose result passes the checker is merged; one whose result fails is aborted and recorded as before.
- A recorded-payload e2e test: the hotspot notice at a Read names the other agents and line ranges, and no line of their files.
- **Success:** registry's worktree pass rate rises from 0/10 in step 3.5. The second number from decision 3 is reported beside it.

**Risks**

- **Union is wrong when additions interact.** Two agents adding the same function, or two `case "x":` with the same name, merge textually and fail to build. The checker catches what builds can; for landing, a duplicated section line passes the build and is caught only by the end-state check.
- **Order is not semantics** (decision 3). A union keeps merge order. A sorted list stays sorted only by chance.
- **`attr.tree` replaces the attribute source** for that call. If the tree Enodia writes leaves out the repository's own attributes (line endings, filters), the merge would differ from the user's real one. Merging the two sets of attributes is part of the step, with a test that a repository's `text eol=crlf` still applies.
- **"Where they are adding" is close to free text.** Line ranges are facts; the lines themselves would put one agent's text into another's context, which the design rules forbid. The notice gives positions only.

### 3.3 Less noise

**Goal:** Enodia costs at most 20% more tool calls than no Enodia, in a shared folder, on every task.

- **A notice only when the agent can act on it:**
  - At a Read: facts about that file only.
  - At a Write that creates a file: the files the folder's other agents created in the same folder, not every file in the last 10 minutes (the noise step 2.7 found).
  - Nothing about a file the agent has already read since the fact appeared.
- **Short:** one line per fact, at most three lines; a roster of at most five files per agent.
- **Never repeated:** a fact told to a listener is never told again, across Read, Bash read and edit. Bash reads already use a Read's fact keys; a test pins that down across all three, and the batch's transcripts are checked for any fact a listener was told twice.
- **The MCP tools:** measure first. A calibration of 3 runs per task with the MCP server registered and 3 without. If the tools cost more than they save (no fewer overwrites or failed edits without them), the default install leaves them out and `enodia install claude-code --mcp` adds them. Shorter tool descriptions come first, if they are enough.
- **Counted per run:** tool calls by tool, so the report shows where the overhead goes.

**Acceptance tests**

- Unit tests of the warning builder: a notice at a Read of file A says nothing about file B; a create notice lists only same-folder files; a fact told at a Bash read is not told at the next Read or edit; no warning has more than three lines.
- The e2e flows still pass, with their expected warnings updated where a notice was dropped on purpose.
- **Target, measured in step 3.5:** tool calls with Enodia at most 1.20 times without, per task, in a shared folder, with the overwrite and add/add results of step 2.8 kept (0 blind overwrites, 0 add/add conflicts left).

**Risks**

- **Fewer notices can mean more collisions.** The overwrite count is the guard: it must stay at 0.
- **Agents call MCP tools because they exist.** Their calls are the model's choice, not Enodia's, so only leaving them out by default may be enough. That trades away claims, which did help in step 2.7.

### 3.4 Hook latency

**Goal:** know the hook's real cost on a machine that isn't swapping, and cut what Enodia controls.

- **Measure on a quiet machine:** no other sessions, no swap in use, load under 1. Record `/bin/true` beside the hook in each measurement, so a loaded machine shows. Measure Claude Code's time per call from the transcripts of a calibration batch, and the hook process alone (exec to exit) with and without a daemon.
- **Cut process start:**
  - First measure where the hook's ~10 ms goes: Go runtime start, package init (`GODEBUG=inittrace=1`), reading stdin, the dial and the answer.
  - Then shrink what is Enodia's: no package-level work the hook path doesn't need (the hook runs from the full `enodia` binary), a smaller binary for the hook path if that helps, and stdin read in one call.
  - The plan's Plan B, `mcp_tool` hooks through the session's MCP server (3 ms transport in the spike), is measured as an alternative. It is adopted only if it fails open as the command hook does.
- **The 16 MiB test:** `TestHookAsksDaemon`'s 16 MiB Write case failed twice on a loaded machine (205 ms, past the hook's 200 ms deadline), and passed on rerun and in CI. The case checks two things: that a 16 MiB payload is read whole and reaches the daemon, and that the hook fails open in time. The test keeps both, but stops asserting the daemon was reached when `/bin/true`'s time in the same test shows the machine is loaded. It skips that half with a logged reason, and a quiet run still fails if the payload doesn't arrive.

**Acceptance tests**

- On a quiet machine, with the numbers in the report: the hook's own time under 10 ms at p99 (the plan's target since step 2.8), and Claude Code's time per call under 50 ms at p99 (the PRD's budget). If Claude Code's own share keeps that out of reach, the report says by how much, from the measurements.
- `TestHookAsksDaemon` passes 20 times in a row under a synthetic load (a CPU-bound process per core), and still fails if the hook drops a 16 MiB payload on a quiet run.
- `TestHookOwnTime` keeps its 10 ms limit.

**Risks**

- **Most of the time may be Claude Code's,** about 10 ms per call in step 2.8, which Enodia can't change.
- **A quiet machine may not be available** for long. Then the measurements are taken in the quietest window and labelled with the load seen.

### 3.5 Re-run

**Goal:** the evaluation again with everything above, against the control, and the report updated.

- **Arms:** `without`, `with`, `worktree-without`, `worktree` and `worktree-strict`. `worktree-strict` is dropped if step 3.2 leaves it no different from `worktree` in calibration.
- **Tasks:** landing, registry, and props if step 3.1 kept it.
- **Runs:** 10 per task and arm, at most 150 runs, about $4 to $5 at step 2.8's prices. The exact number, estimate and cap are proposed before it starts, and it stops at the cap. Results are committed to `gate-results/` every 20 runs.
- **Report:** pass rates with Wilson intervals and Fisher's test against both `without` and `worktree-without`; overhead beside pass rate; blocks by kind; additive merges applied and fallen back; hook latency; and the gate's verdict.

**Acceptance tests**

- Every planned run summarised, or the batch stopped at its cap with the reason recorded.
- The report states the gate's result, met or not, with the numbers.
- The full suite passes, and the PR is open.

**Risks**

- **The gate may not be met.** Then the report says so, as Phase 2's did, and what the numbers do show.
- **Haiku only.** A larger model is worth one smaller batch (landing, `worktree-without` and `worktree`, 5 runs each) if the budget allows; it is proposed with its cost, not run by default.

## PRD changes

The PRD's Phase 3 is "speculative merge, breaking changes, benchmark runs", with the gate "beats the baseline on public benchmarks". This plan covers speculative merge (3.2) and benchmark runs on the gate's own tasks (3.5). Proposed, for when the plan is approved:

- **Breaking changes** stay in Phase 3, after 3.5: the redesigned props task is their first test.
- **Public benchmarks** move after 3.5, since the gate's own tasks still show no pass-rate benefit; running public ones first would cost more and explain less.
- **The roadmap's Phase 3 gate** becomes the gate above until then.

## Safety rules this plan touches

- **Read-only toward user code:** unchanged if decision 1 is taken as recommended. Additive results live in the object store; only `gate`, as the user's stand-in, merges.
- **No agent code runs:** unchanged if decision 2 is taken as recommended.
- **Facts, not free text:** the hotspot notice gives agents, files and line positions, never lines.
- **`gitx`:** if `attr.tree` is used, it is passed through `GIT_CONFIG_COUNT`, never `-c`. No new subcommand is needed: `diff`, `hash-object -w --stdin`, `mktree` and `merge-tree` are already allowed.

## Not in Phase 3

- Function-level claims and symbol detail in warnings.
- Harnesses other than Claude Code.
- A first hand run on a Mac, unless one becomes available.
