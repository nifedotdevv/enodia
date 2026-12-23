| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | with | 10 | 8 | 80% (49–94%) | — | 0.0 | 1.5 | — | 12.2 | 0.6 | 0.0 | 0.4 | 53 | 844603 | $0.028 |
| landing | without | 10 | 8 | 80% (49–94%) | — | 1.5 | 1.7 | — | — | — | — | — | 45 | 738051 | $0.027 |
| landing | worktree | 10 | 5 | 50% (24–76%) | — | 0.0 | 3.1 | 0.7 | 7.1 | 3.1 | 2.5 | 1.6 | 101 | 1177743 | $0.038 |
| landing | worktree-strict | 10 | 2 | 20% (6–51%) | — | 0.0 | 2.4 | 1.0 | 7.0 | 2.4 | 1.4 | 1.8 | 81 | 1061142 | $0.037 |
| props | with | 10 | 10 | 100% (72–100%) | 0 | 0.0 | 0.0 | — | 3.5 | 0.0 | 0.0 | 0.0 | 38 | 560780 | $0.019 |
| props | without | 10 | 10 | 100% (72–100%) | 0 | 0.0 | 0.0 | — | — | — | — | — | 32 | 448292 | $0.016 |
| props | worktree | 10 | 9 | 90% (60–98%) | 0 | 0.0 | 0.2 | 0.0 | 2.3 | 0.0 | 0.0 | 0.0 | 48 | 600536 | $0.021 |
| props | worktree-strict | 10 | 10 | 100% (72–100%) | 0 | 0.0 | 0.0 | 0.0 | 2.2 | 0.0 | 0.0 | 0.0 | 39 | 601460 | $0.021 |
| registry | with | 10 | 10 | 100% (72–100%) | 0 | 0.0 | 9.2 | — | 18.1 | 0.0 | 0.0 | 5.7 | 74 | 1254766 | $0.034 |
| registry | without | 10 | 10 | 100% (72–100%) | 0 | 0.0 | 7.6 | — | — | — | — | — | 102 | 798771 | $0.026 |
| registry | worktree | 10 | 0 | 0% (0–28%) | 0 | 0.0 | 0.3 | 2.0 | 14.8 | 0.3 | 0.3 | 5.3 | 47 | 767460 | $0.026 |
| registry | worktree-strict | 10 | 0 | 0% (0–28%) | 0 | 0.0 | 1.6 | 2.0 | 15.8 | 1.6 | 1.1 | 5.0 | 105 | 784431 | $0.027 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | with | 80% (8/10) | 62.9 (×1.26) | 13.6 | 10.6 | 53 (×1.17) |
| landing | without | 80% (8/10) | 50.0 (×1.00) | 14.6 | — | 45 (×1.00) |
| landing | worktree | 50% (5/10) | 75.2 (×1.50) | 7.0 | 6.3 | 101 (×2.22) |
| landing | worktree-strict | 20% (2/10) | 67.5 (×1.35) | 5.6 | 5.9 | 81 (×1.78) |
| props | with | 100% (10/10) | 38.2 (×1.47) | 4.4 | 3.5 | 38 (×1.21) |
| props | without | 100% (10/10) | 26.0 (×1.00) | 5.5 | — | 32 (×1.00) |
| props | worktree | 90% (9/10) | 37.9 (×1.46) | 3.9 | 2.1 | 48 (×1.52) |
| props | worktree-strict | 100% (10/10) | 40.1 (×1.54) | 4.0 | 2.2 | 39 (×1.22) |
| registry | with | 100% (10/10) | 89.0 (×1.44) | 30.8 | 17.2 | 74 (×0.72) |
| registry | without | 100% (10/10) | 61.8 (×1.00) | 22.8 | — | 102 (×1.00) |
| registry | worktree | 0% (0/10) | 57.2 (×0.93) | 10.1 | 12.7 | 47 (×0.46) |
| registry | worktree-strict | 0% (0/10) | 55.4 (×0.90) | 9.5 | 13.5 | 105 (×1.03) |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| with | 2239 | 20 ms | 107 ms | 240 ms | 1964 | 168 | 3 |
| worktree | 2204 | 19 ms | 100 ms | 270 ms | 1870 | 136 | 3 |
| worktree-strict | 2115 | 20 ms | 95 ms | 160 ms | 1794 | 161 | 0 |

Pass rates against without (two-sided):

- landing: with 8/10 vs without 8/10, Fisher's exact p = 1.000
- landing: worktree 5/10 vs without 8/10, Fisher's exact p = 0.350
- landing: worktree-strict 2/10 vs without 8/10, Fisher's exact p = 0.023
- props: with 10/10 vs without 10/10, Fisher's exact p = 1.000
- props: worktree 9/10 vs without 10/10, Fisher's exact p = 1.000
- props: worktree-strict 10/10 vs without 10/10, Fisher's exact p = 1.000
- registry: with 10/10 vs without 10/10, Fisher's exact p = 1.000
- registry: worktree 0/10 vs without 10/10, Fisher's exact p = 0.000
- registry: worktree-strict 0/10 vs without 10/10, Fisher's exact p = 0.000
