| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | with | 5 | 3 | 60% (23–88%) | — | 0.0 | 1.2 | — | 12.6 | 0.2 | 0.0 | 0.6 | 46 | 899717 | $0.029 |
| landing | without | 5 | 4 | 80% (38–96%) | — | 1.6 | 1.6 | — | — | — | — | — | 45 | 770750 | $0.028 |
| landing | worktree | 5 | 2 | 40% (12–77%) | — | 0.0 | 2.6 | 0.4 | 6.0 | 2.6 | 2.6 | 1.8 | 89 | 1065252 | $0.035 |
| landing | worktree-strict | 6 | 1 | 17% (3–56%) | — | 0.0 | 3.0 | 1.5 | 8.8 | 3.0 | 2.0 | 2.3 | 63 | 1126701 | $0.037 |
| props | with | 5 | 5 | 100% (57–100%) | 0 | 0.0 | 0.0 | — | 2.8 | 0.0 | 0.0 | 0.0 | 29 | 517129 | $0.017 |
| props | without | 5 | 5 | 100% (57–100%) | 0 | 0.0 | 0.0 | — | — | — | — | — | 25 | 451190 | $0.017 |
| props | worktree | 5 | 4 | 80% (38–96%) | 0 | 0.0 | 0.4 | 0.0 | 2.2 | 0.0 | 0.0 | 0.0 | 48 | 646195 | $0.022 |
| props | worktree-strict | 5 | 5 | 100% (57–100%) | 0 | 0.0 | 0.0 | 0.0 | 1.6 | 0.0 | 0.0 | 0.0 | 31 | 590518 | $0.020 |
| registry | with | 5 | 5 | 100% (57–100%) | 0 | 0.0 | 8.4 | — | 18.8 | 0.0 | 0.0 | 5.6 | 62 | 1286070 | $0.034 |
| registry | without | 5 | 5 | 100% (57–100%) | 0 | 0.0 | 8.2 | — | — | — | — | — | 107 | 827719 | $0.027 |
| registry | worktree | 5 | 0 | 0% (0–43%) | 0 | 0.0 | 0.4 | 2.0 | 14.2 | 0.4 | 0.4 | 5.2 | 51 | 783526 | $0.026 |
| registry | worktree-strict | 5 | 0 | 0% (0–43%) | 0 | 0.0 | 1.2 | 2.0 | 17.0 | 1.2 | 0.8 | 4.6 | 80 | 727122 | $0.026 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | with | 60% (3/5) | 62.2 (×1.11) | 13.8 | 10.8 | 46 (×1.03) |
| landing | without | 80% (4/5) | 55.8 (×1.00) | 18.2 | — | 45 (×1.00) |
| landing | worktree | 40% (2/5) | 71.2 (×1.28) | 7.2 | 5.4 | 89 (×1.97) |
| landing | worktree-strict | 17% (1/6) | 74.0 (×1.33) | 6.2 | 7.3 | 63 (×1.40) |
| props | with | 100% (5/5) | 33.0 (×1.20) | 2.2 | 2.8 | 29 (×1.15) |
| props | without | 100% (5/5) | 27.4 (×1.00) | 5.6 | — | 25 (×1.00) |
| props | worktree | 80% (4/5) | 40.8 (×1.49) | 2.6 | 2.0 | 48 (×1.89) |
| props | worktree-strict | 100% (5/5) | 43.4 (×1.58) | 4.4 | 1.6 | 31 (×1.20) |
| registry | with | 100% (5/5) | 87.6 (×1.38) | 28.6 | 17.4 | 62 (×0.58) |
| registry | without | 100% (5/5) | 63.4 (×1.00) | 24.0 | — | 107 (×1.00) |
| registry | worktree | 0% (0/5) | 55.0 (×0.87) | 8.2 | 12.2 | 51 (×0.48) |
| registry | worktree-strict | 0% (0/5) | 52.2 (×0.82) | 9.8 | 14.4 | 80 (×0.75) |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| with | 1092 | 22 ms | 108 ms | 240 ms | 994 | 90 | 3 |
| worktree | 1084 | 21 ms | 101 ms | 270 ms | 935 | 75 | 3 |
| worktree-strict | 1193 | 21 ms | 112 ms | 149 ms | 1062 | 105 | 0 |

Pass rates against without (two-sided):

- landing: with 3/5 vs without 4/5, Fisher's exact p = 1.000
- landing: worktree 2/5 vs without 4/5, Fisher's exact p = 0.524
- landing: worktree-strict 1/6 vs without 4/5, Fisher's exact p = 0.080
- props: with 5/5 vs without 5/5, Fisher's exact p = 1.000
- props: worktree 4/5 vs without 5/5, Fisher's exact p = 1.000
- props: worktree-strict 5/5 vs without 5/5, Fisher's exact p = 1.000
- registry: with 5/5 vs without 5/5, Fisher's exact p = 1.000
- registry: worktree 0/5 vs without 5/5, Fisher's exact p = 0.008
- registry: worktree-strict 0/5 vs without 5/5, Fisher's exact p = 0.008
