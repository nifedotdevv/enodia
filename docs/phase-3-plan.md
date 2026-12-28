# Phase 3 plan: Prove

## Goal

Phase 2 showed that Enodia stops harm it can see before a tool runs: blind overwrites fell from 15 to 0, and no add/add conflict was left between worktrees. It did not show a better pass rate. Phase 3 asks whether it can, and makes it cheaper to run:

- a **control** that separates the cost of worktree isolation from what Enodia adds to it;
- **additive merges**, the conflict behind every remaining worktree failure: several agents adding lines at the same spot of one shared file;
- **less noise**, since Enodia's extra tool calls are its own MCP tools and notices;
- **faster hooks**, measured on a quiet machine;
- a **re-run** of the evaluation with all of it.

The results come from the gate batch (`scripts/gate`) of step 2.8. See [docs/phase-2-report.md](phase-2-report.md#step-28-the-batch) for its numbers.

**Gate:** in step 3.5's re-run, on landing or registry, a worktree arm with Enodia passes more often than the worktree arm without it (Fisher's exact p under 0.05, 10 runs each). In the same run, Enodia's shared-folder arm makes at most 20% more tool calls than without.

## Decisions

Made before coding, on the plan's first draft.

1. **Additive merges are a git merge driver.** `enodia install merge-driver`, which is opt-in, registers it in the repository's own `.git/config` and `.git/info/attributes`, never in a committed file. git runs it during a normal `git merge`. Enodia hands back the combined content for an additive conflict, or exits non-zero to leave a normal conflict, and git does the rest of the writing: the work tree, the index and the commit. The gate's merge step is a plain `git merge` with the driver installed (`--no-commit`, so its checker runs before each commit). `enodia uninstall merge-driver` removes it. So Enodia still never edits files, commits or touches branches.
2. **Checks run only each task's existing checker** (`go build`, `go vet`, and landing's static checks), never agent-written tests.
3. **No reordering.** Combined additions keep merge order. Registry reports two numbers: the full check, and "builds, with every entry". The hotspot notice tells agents to add their entry in alphabetical order, to spread insertions apart.
4. **Props is redesigned as the breaking-change case.** The page parts are told to use the existing `ui.Button`, and only the button part learns the new signature. In worktrees the pages then build against a Button that is gone by merge time: a semantic conflict with no textual one. It tests whether Enodia's "changing `ui/button.go`" notice reaches the page parts. It is dropped if two calibration runs without Enodia still pass.
5. **The MCP tools are measured with and without first.** If they cause most of the overhead, step 3.3 proposes making them opt-in, and the change waits for approval.

The gate above and the PRD changes below are approved.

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

- **Combine only what is safe.** In a real repository the driver runs during the user's own `git merge`, with no checker behind it. A file is *additive* only when all of these hold; anything else stays a normal conflict:
  - The base is not empty. An add/add conflict has no base, so "both only added" would be trivially true, and keeping both gives one file's contents twice over (two `Button` declarations).
  - Both sides purely added lines: every base line is still there, in order, in each side, anywhere in the file, not only in the conflicting hunk.
  - The file is not binary, not a lockfile (by name), and not generated (`linguist-generated`, or a `Code generated ... DO NOT EDIT.` line).
  - Base, ours and theirs each end with a newline, or the file is left alone.
- **The result** is built from `git merge-file -p --diff3`: each hunk becomes ours then theirs, whole. `--union` is not used, since it also drops lines the two sides share at a hunk's edges. Two sides adding the very same line keep both copies.
- **The driver: `enodia merge-driver %O %A %B %L %P %S %X %Y`.**
  - git runs a file's driver whenever both sides changed it, so the driver first does git's own text merge. A clean one is written as it is.
  - Exit 0: written, clean or combined. Exit 1: a normal conflict, written with markers. It writes `%A` once, at the end, so any other exit leaves `%A` untouched.
  - **The configured command falls back.** A missing or crashing binary would otherwise leave a conflict holding only our side, with no markers, and `git add` would drop theirs. So the command is a shell line that runs `git merge-file` on the same files unless the driver exited 0 or 1.
  - **Every combined file is printed** on stderr, with its hunk count, so the user can review it: `enodia: combined both sides' additions in PLUGINS.md (1 hunk); review it`.
  - `%S %X %Y` need git 2.44, so install refuses older versions.
  - `merge.enodia.recursive = text`, so the driver sees only the real merge.
- **Install and uninstall:** `enodia install merge-driver [pattern...]` writes `merge.enodia.*` to `.git/config` through a narrow `gitx` form.
  - With no pattern it sets `merge.default = enodia`, which applies only to files with no `merge` attribute, so committed `merge=`, `-merge` and `binary` attributes all win (checked with git 2.53). A `merge.default` the user already set is never replaced.
  - With patterns it adds a marked block of `<pattern> merge=enodia` lines to the shared `info/attributes`, edited as text like `info/exclude`.
  - It never writes a committed `.gitattributes`. `enodia uninstall merge-driver` removes exactly what install added. `enodia doctor` reports whether the driver is installed, whether its binary exists and whether git is new enough.
- **The daemon's merge checks:** `merge-tree` runs drivers too, and they write temp files into the folder it runs from. With the driver installed, a check runs from a private temp folder with `GIT_DIR`, reads committed attributes through `GIT_ATTR_SOURCE` (without it they are ignored there), and points `merge.enodia.driver` at `git merge-file` through `GIT_CONFIG_COUNT`. So checks keep every conflicted file's stages, clean files stay clean, and no worktree is written. The daemon classifies the conflicted files itself, and calls one `additive` only if the driver is installed and applies to it (its `merge` attribute is `enodia`, or unspecified with `merge.default=enodia`): without the driver git does stop on it, so it stays a content conflict and blocks as before.
- **Report:** a new conflict type, `additive`, in status, warnings and `who_owns`, meaning "a merge with the driver keeps both". A confirmed additive conflict is never blocked. It is still told, as a fact, saying the driver keeps both.
- **Confirm (gate):** the gate installs the driver in its scratch repository before the session in the `worktree` arms, and merges each branch with `git merge --no-commit`. The task's full checker cannot judge part of a task, so a merge the driver combined anything in is checked by what must already hold: a Go task builds and vets, and landing declares `Button` once. If that fails, the merge is aborted and recorded as rejected, beside the conflicts. The full checker judges the end state, as before; its landing part now fails a `Button` declared twice, which it used to pass.
- **Hotspots:** a file two or more other agents are adding lines to in their worktrees is a hotspot. An agent that reads or edits it is told, as a fact: which agents are adding to it and where (line ranges in the base version), never their lines' text. It also tells the agent to add its entry as lines of their own, in alphabetical order, to spread insertions apart. Example: `Enodia: feat/a and feat/b are adding lines to plugins/registry.go (after base lines 5 and 11). Add your entry as lines of its own, in alphabetical order, so the merge keeps everyone's.` Told once per listener.

**Acceptance tests**

- Unit tests for the classifier, each case its own test: both sides insert at one spot (additive); one side also deletes or changes a base line, at that spot or elsewhere (not additive); an empty base (not additive); CRLF; no final newline, binary, lockfile and generated files (never additive).
- The driver, against temp repositories, each a plain `git merge`:
  - an additive conflict merges cleanly with both sides' lines, and prints the file and hunk count;
  - a non-additive or add/add conflict leaves the same conflict markers and index stages as a merge without the driver;
  - a file both sides changed without a conflict comes out byte for byte as without the driver, and nothing is printed;
  - a missing binary and a failing one both leave a normal conflict with markers;
  - a criss-cross merge uses git's text merge for the inner merge.
- Install and uninstall: install then uninstall gives back `.git/config` and `info/attributes` byte for byte; a second install changes nothing; committed `merge=` and `binary` attributes still apply; a committed `.gitattributes` is never written; an existing `merge.default` is kept; the new `gitx` config form refuses every other key.
- The daemon's merge checks with the driver installed still report the conflict, classified `additive`, write nothing in any worktree, and `TestClaimsWriteNothingElse` still passes.
- A confirmed additive conflict is never blocked in `once` or `strict`, and a non-additive one still is.
- `gate`'s integration step: an additive conflict merges with the driver; a combined result that fails the partial check is undone and recorded.
- A recorded-payload e2e test: the hotspot notice at a Read names the other agents, the line ranges and the alphabetical-order advice, and no line of their files.
- **Success:** registry's worktree pass rate rises from 0/10 in step 3.5, with "builds, with every entry" reported beside it.

**Risks**

- **Keeping both is wrong when additions interact.** Two agents adding the same function, or two `case "x":` with the same name, merge textually and fail to build. The checker catches what builds can; for landing, a duplicated section line passes the build and is caught only by the end-state check.
- **Order is not semantics** (decision 3). A union keeps merge order, so a sorted list stays sorted only by chance. Alphabetical insertion spreads entries only where the base gives them somewhere to go: in registry, `count` goes before `Echo,`, but `reverse`, `sum` and `upper` all still land after it, at one spot.
- **A driver for every file is a large surface.** A bug in the clean-merge path would change merges that never conflicted. That path is git's own `merge-file`, and a test compares it with a merge without the driver; users can also install it for chosen patterns only.
- **Unmarked generated files are combined.** Only the attribute, the header and the lockfile names are recognised.
- **Sorted insertion is not built.** Offline, it takes registry's predicted pass rate from 2/10 to 10/10 (see [phase-3-report.md](phase-3-report.md)), but only if a one-line block counts as sorted, which could reorder imports or registrations in real code. Decided separately.
- **"Where they are adding" is close to free text.** Line ranges are facts; the lines themselves would put one agent's text into another's context, which the design rules forbid. The notice gives positions only.

### 3.3 Less noise

**Goal:** Enodia costs at most 20% more tool calls than no Enodia, in a shared folder, on every task.

- **A notice only when the agent can act on it:**
  - At a Read: facts about that file only.
  - At a Write that creates a file: the files the folder's other agents created in the same folder, not every file in the last 10 minutes (the noise step 2.7 found).
  - Nothing about a file the agent has already read since the fact appeared.
- **Short:** one line per fact, at most three lines; a roster of at most five files per agent.
- **Never repeated:** a fact told to a listener is never told again, across Read, Bash read and edit. Bash reads already use a Read's fact keys; a test pins that down across all three, and the batch's transcripts are checked for any fact a listener was told twice.
- **The MCP tools:** measure first, with a calibration of 3 runs per task with the MCP server registered and 3 without. If they cause most of the overhead, propose making them opt-in (`enodia install claude-code --mcp`), with the numbers, and change nothing until that is approved. Shorter tool descriptions come first, if they are enough.
- **Counted per run:** tool calls by tool, so the report shows where the overhead goes.

**Acceptance tests**

- Unit tests of the warning builder: a notice at a Read of file A says nothing about file B; a create notice lists only same-folder files; a fact told at a Bash read is not told at the next Read or edit; no warning has more than three lines.
- The e2e flows still pass, with their expected warnings updated where a notice was dropped on purpose.
- **Target, measured in step 3.5:** tool calls with Enodia at most 1.20 times without, per task, in a shared folder, with the overwrite and add/add results of step 2.8 kept (0 blind overwrites, 0 add/add conflicts left).

**Risks**

- **Fewer notices can mean more collisions.** The overwrite count is the guard: it must stay at 0.
- **Agents call MCP tools because they exist.** Their calls are the model's choice, not Enodia's, so only leaving them out by default may be enough. That trades away explicit claims, which agents used in 88 of 90 Enodia runs in step 2.8.

### 3.4 Hook latency

**Goal:** know the hook's real cost on a machine that isn't swapping, and cut what Enodia controls.

- **Measure on a quiet machine:** no other sessions, no swap in use, load under 1. Record `/bin/true` beside the hook in each measurement, so a loaded machine shows. Measure Claude Code's time per call from the transcripts of a calibration batch, and the hook process alone (exec to exit) with and without a daemon.
- **Cut process start:**
  - First measure where the hook's ~10 ms goes: Go runtime start, package init (`GODEBUG=inittrace=1`), reading stdin, the dial and the answer.
  - Then shrink what is Enodia's: no package-level work the hook path doesn't need (the hook runs from the full `enodia` binary), a smaller binary for the hook path if that helps, and stdin read in one call.
  - The plan's Plan B, `mcp_tool` hooks through the session's MCP server (3 ms transport in the spike), is measured as an alternative. It is adopted only if it fails open as the command hook does.
- **The 16 MiB test:** `TestHookAsksDaemon`'s 16 MiB Write case failed on loaded machines, CI's macOS runner included (201 to 205 ms, past the hook's 200 ms deadline). That test checks what reaches the daemon, so it now gives every call a 10 s budget instead of the deadline. `TestHookFailsOpen` still checks the deadline, with the same 10 s bound on its two 16 MiB cases, and `TestHookOwnTime` the speed.

**Acceptance tests**

- On a quiet machine, with the numbers in the report: the hook's own time under 10 ms at p99 (the plan's target since step 2.8), and Claude Code's time per call under 50 ms at p99 (the PRD's budget). If Claude Code's own share keeps that out of reach, the report says by how much, from the measurements.
- `TestHookAsksDaemon` passes 20 times in a row under a synthetic load (a CPU-bound process per core), and still fails if the hook drops a 16 MiB payload.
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

The PRD's Phase 3 was "speculative merge, breaking changes, benchmark runs", with the gate "beats the baseline on public benchmarks". This plan covers speculative merge (3.2) and benchmark runs on the gate's own tasks (3.5). Approved with the plan, and made in the PRD:

- **Breaking changes** stay in Phase 3, after 3.5. The redesigned props task is their first test.
- **Public benchmarks** move after 3.5, since the gate's own tasks still show no pass-rate benefit. Running public ones first would cost more and explain less.
- **The roadmap's Phase 3 gate** is the gate above until then.

## Safety rules this plan touches

- **Read-only toward user code:** kept. The merge driver runs only inside a merge the user (or `gate`, as the user's stand-in) started, writes only git's own temp file, and leaves git to write the work tree, index and commit. The daemon never runs a merge.
- **Install's writes:** install now also writes `.git/config` (`merge.enodia.*` and `merge.default`) and, for chosen patterns, `info/attributes` (a marked block), and only when the user runs `enodia install merge-driver`. The daemon still never writes settings.
- **`gitx`:** new forms, each with a test that it refuses everything else. `config --local` sets or unsets only `merge.enodia.name`, `.driver`, `.recursive` and `merge.default` (only to or from `enodia`), for install and uninstall. `merge-file -p` takes three files and only writes to stdout. `check-attr` reads `linguist-generated` for one path. The daemon's override of `merge.enodia.driver` goes through `GIT_CONFIG_COUNT`, never `-c`.
- **No agent code runs:** kept (decision 2).
- **Facts, not free text:** the hotspot notice gives agents, files and line positions, never lines.

## Not in Phase 3

- Function-level claims and symbol detail in warnings.
- Harnesses other than Claude Code.
- A first hand run on a Mac, unless one becomes available.
