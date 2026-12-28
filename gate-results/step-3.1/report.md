| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | worktree-without | 5 | 0 | 0% (0–43%) | — | 0.0 | 0.0 | 1.8 | — | — | — | — | 88 | 687754 | $0.025 |
| landing | worktree | 5 | 2 | 40% (12–77%) | — | 0.0 | 1.8 | 1.0 | 8.0 | 1.8 | 1.0 | 2.0 | 68 | 1053494 | $0.036 |
| registry | worktree-without | 5 | 0 | 0% (0–43%) | 0 | 0.0 | 0.0 | 1.6 | — | — | — | — | 191 | 485207 | $0.019 |
| registry | worktree | 5 | 0 | 0% (0–43%) | 0 | 0.0 | 0.0 | 2.0 | 16.2 | 0.0 | 0.0 | 6.4 | 79 | 741346 | $0.026 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | worktree-without | 0% (0/5) | 44.6 | 4.4 | — | 88 |
| landing | worktree | 40% (2/5) | 64.8 | 6.8 | 6.8 | 68 |
| registry | worktree-without | 0% (0/5) | 38.2 | 6.2 | — | 191 |
| registry | worktree | 0% (0/5) | 56.2 | 13.2 | 13.6 | 79 |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| worktree | 795 | 21 ms | 112 ms | 251 ms | 702 | 72 | 1 |

Pass rates against worktree-without (two-sided):

- landing: worktree 2/5 vs worktree-without 0/5, Fisher's exact p = 0.444
- registry: worktree 0/5 vs worktree-without 0/5, Fisher's exact p = 1.000
