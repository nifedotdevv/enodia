# Phase 3 report

Started with step 3.1. Later steps add their sections. The plan is [phase-3-plan.md](phase-3-plan.md).

## Step 3.1: the control

### What ran

- **Arms:** `worktree-without` (new: the `worktree` arm's subagents and merge, with no Enodia) and `worktree`, on landing and registry, 10 runs each, 40 runs, Haiku (`claude-haiku-5-5`), 2026-12-28.
- **Why `worktree` ran again:** Claude Code moved from 2.1.355 in step 2.8 to 2.1.358, so the control is compared with `worktree` runs made beside it.
- **One run was made again.** Landing `worktree-without` run 2 first failed with `API Error: Can't reach the API server` before any subagent. It was rerun the same day with the same versions, and the table has the rerun. The failed run is kept beside the run folders.
- **Cost:** $1.09, the rerun included, against a cap of $1.90. The props calibration before it cost $0.03.
- Summaries are in `gate-results/step-3.1/`, and the run folders in `~/enodia-gate-runs/step-3.1/`.

### Results

| Task | Arm | Claude Code | Passed (95% CI) | Conflicted branches | Tool calls | Time (s) | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- |
| landing | worktree-without | 2.1.358 | 0/10 (0–28%) | 2.3 | 57 | 82 | $0.032 |
| landing | worktree | 2.1.358 | 3/10 (11–60%) | 1.0 | 63 | 112 | $0.034 |
| landing | worktree (step 2.8) | 2.1.355 | 5/10 (24–76%) | 0.7 | 75 | 101 | $0.038 |
| registry | worktree-without | 2.1.358 | 0/10 (0–28%) | 1.8 | 41 | 121 | $0.020 |
| registry | worktree | 2.1.358 | 0/10 (0–28%) | 2.0 | 56 | 77 | $0.026 |
| registry | worktree (step 2.8) | 2.1.355 | 0/10 (0–28%) | 2.0 | 57 | 47 | $0.026 |

Conflicted branches, tool calls, time and cost are means per run. Intervals are Wilson's. Times are not comparable between the two batches: the machine was busier (load 2.8 to 4.6 at the start of each half) in this one.

### What it shows

- **Enodia in worktrees is not shown to help.** Landing passed 3/10 with it and 0/10 without (Fisher's exact p = 0.21). Registry passed nothing either way. Phase 3's gate asks for p < 0.05.
- **It left fewer branches in conflict on landing:** 1.0 per run against 2.3. Without Enodia, `index.html`, `Button.js` and `Button.css` conflicted; with it, only `index.html` did.
- **Registry's failures are mostly the conflicts** that step 3.2 is about: `plugins/registry.go` and `PLUGINS.md` conflicted in 9 of 10 runs without Enodia and all 10 with it.
- **Isolation is most of the cost.** In step 2.8 the shared folder without Enodia passed 8/10 on landing and 10/10 on registry. In worktrees without Enodia, nothing passed. Those are different Claude Code versions, so this is not a like-for-like test.
- **The version change shows no clear effect.** `worktree` went from 5/10 to 3/10 on landing (p = 0.65) and stayed at 0/10 on registry. Ten runs cannot show a change of that size either way.

### Props

The task was redesigned as the plan's decision 4 describes and calibrated with one run each, `without` and `worktree-without`. Both failed the build, so it was not dropped. It was left out of this batch because its answer can leak: the new signature is in `BUTTON.md`, and in the worktree run a page's subagent read that file. Props needs that closed and a new calibration before it is measured.

## Step 3.2: replays before building

The 40 runs' merges were replayed offline with a throwaway driver, one branch at a time as the gate merges them, and each result judged by the gate's checker. These are predictions: agents may behave differently with the driver and hotspot notices live.

| Task, arm | As measured | Combining additions | With sorted insertion |
| --- | --- | --- | --- |
| landing, worktree | 3/10 | 8/10 | 8/10 |
| landing, worktree-without | 0/10 | 0/10 | 0/10 |
| registry, worktree | 0/10 | 2/10 | 10/10 |
| registry, worktree-without | 0/10 | 2/10 | 9/10 |

- **Combining** follows step 3.2's rules: a non-empty base and nothing removed by either side. The control rows show what the driver would do to runs made without Enodia; the real control has no driver.
- **git's own union merge** would predict 9/10 on landing with Enodia. It also combines add/add conflicts: 6 of 7 such landing results that the checker passed did not parse as JavaScript. The checker now fails a `Button` declared twice; no recorded run's result changes.
- **Sorted insertion:** when both sides add single-line entries to a block that was sorted in the base, put them in sorted order. Registry's blocks start with one entry. Asking for two entries before calling a block sorted leaves registry at 2/10. It is not built.

