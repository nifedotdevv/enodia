| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | worktree-without | 10 | 0 | 0% (0–28%) | — | 0.0 | 0.0 | 2.3 | — | — | — | — | 82 | 872375 | $0.032 |
| landing | worktree | 10 | 3 | 30% (11–60%) | — | 0.0 | 1.8 | 1.0 | 8.3 | 1.8 | 1.0 | 2.2 | 112 | 943634 | $0.034 |
| registry | worktree-without | 10 | 0 | 0% (0–28%) | 0 | 0.0 | 0.0 | 1.8 | — | — | — | — | 121 | 517563 | $0.020 |
| registry | worktree | 10 | 0 | 0% (0–28%) | 0 | 0.0 | 0.1 | 2.0 | 16.3 | 0.1 | 0.1 | 6.7 | 77 | 763816 | $0.026 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | worktree-without | 0% (0/10) | 56.5 | 3.6 | — | 82 |
| landing | worktree | 30% (3/10) | 63.0 | 7.6 | 6.6 | 112 |
| registry | worktree-without | 0% (0/10) | 41.2 | 5.7 | — | 121 |
| registry | worktree | 0% (0/10) | 55.8 | 12.4 | 13.6 | 77 |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| worktree | 1560 | 19 ms | 106 ms | 251 ms | 1361 | 122 | 1 |

Pass rates against worktree-without (two-sided):

- landing: worktree 3/10 vs worktree-without 0/10, Fisher's exact p = 0.211
- registry: worktree 0/10 vs worktree-without 0/10, Fisher's exact p = 1.000
