| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | with | 7 | 5 | 71% (36–92%) | — | 0.0 | 1.0 | — | 12.3 | 0.1 | 0.0 | 0.6 | 58 | 855457 | $0.028 |
| landing | without | 7 | 6 | 86% (49–97%) | — | 1.6 | 1.6 | — | — | — | — | — | 46 | 746523 | $0.027 |
| landing | worktree | 7 | 3 | 43% (16–75%) | — | 0.0 | 3.4 | 0.6 | 7.6 | 3.4 | 3.3 | 1.7 | 117 | 1170616 | $0.038 |
| landing | worktree-strict | 7 | 1 | 14% (3–51%) | — | 0.0 | 2.9 | 1.4 | 8.4 | 2.9 | 2.0 | 2.3 | 85 | 1086086 | $0.038 |
| props | with | 7 | 7 | 100% (65–100%) | 0 | 0.0 | 0.0 | — | 3.4 | 0.0 | 0.0 | 0.0 | 35 | 567038 | $0.019 |
| props | without | 7 | 7 | 100% (65–100%) | 0 | 0.0 | 0.0 | — | — | — | — | — | 33 | 448635 | $0.017 |
| props | worktree | 7 | 6 | 86% (49–97%) | 0 | 0.0 | 0.3 | 0.0 | 2.3 | 0.0 | 0.0 | 0.0 | 51 | 628678 | $0.021 |
| props | worktree-strict | 7 | 7 | 100% (65–100%) | 0 | 0.0 | 0.0 | 0.0 | 2.0 | 0.0 | 0.0 | 0.0 | 42 | 606115 | $0.021 |
| registry | with | 6 | 6 | 100% (61–100%) | 0 | 0.0 | 9.0 | — | 19.5 | 0.0 | 0.0 | 5.5 | 82 | 1288646 | $0.035 |
| registry | without | 7 | 7 | 100% (65–100%) | 0 | 0.0 | 7.1 | — | — | — | — | — | 119 | 776080 | $0.026 |
| registry | worktree | 6 | 0 | 0% (0–39%) | 0 | 0.0 | 0.3 | 2.0 | 13.5 | 0.3 | 0.3 | 4.8 | 52 | 752130 | $0.025 |
| registry | worktree-strict | 6 | 0 | 0% (0–39%) | 0 | 0.0 | 1.0 | 2.0 | 17.3 | 1.0 | 0.7 | 5.3 | 78 | 727698 | $0.026 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | with | 71% (5/7) | 61.0 (×1.16) | 12.7 | 10.6 | 58 (×1.27) |
| landing | without | 86% (6/7) | 52.4 (×1.00) | 17.0 | — | 46 (×1.00) |
| landing | worktree | 43% (3/7) | 76.1 (×1.45) | 7.6 | 6.9 | 117 (×2.54) |
| landing | worktree-strict | 14% (1/7) | 70.6 (×1.35) | 6.0 | 7.0 | 85 (×1.85) |
| props | with | 100% (7/7) | 36.7 (×1.38) | 5.6 | 3.4 | 35 (×1.08) |
| props | without | 100% (7/7) | 26.6 (×1.00) | 4.9 | — | 33 (×1.00) |
| props | worktree | 86% (6/7) | 40.0 (×1.51) | 4.0 | 2.1 | 51 (×1.57) |
| props | worktree-strict | 100% (7/7) | 41.7 (×1.57) | 3.4 | 2.0 | 42 (×1.28) |
| registry | with | 100% (6/6) | 90.8 (×1.47) | 30.3 | 18.0 | 82 (×0.69) |
| registry | without | 100% (7/7) | 61.7 (×1.00) | 24.3 | — | 119 (×1.00) |
| registry | worktree | 0% (0/6) | 53.0 (×0.86) | 9.0 | 11.8 | 52 (×0.43) |
| registry | worktree-strict | 0% (0/6) | 53.7 (×0.87) | 9.5 | 14.5 | 78 (×0.66) |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| with | 1461 | 22 ms | 108 ms | 240 ms | 1328 | 124 | 3 |
| worktree | 1468 | 21 ms | 101 ms | 270 ms | 1284 | 97 | 3 |
| worktree-strict | 1436 | 21 ms | 101 ms | 149 ms | 1284 | 116 | 0 |

Pass rates against without (two-sided):

- landing: with 5/7 vs without 6/7, Fisher's exact p = 1.000
- landing: worktree 3/7 vs without 6/7, Fisher's exact p = 0.266
- landing: worktree-strict 1/7 vs without 6/7, Fisher's exact p = 0.029
- props: with 7/7 vs without 7/7, Fisher's exact p = 1.000
- props: worktree 6/7 vs without 7/7, Fisher's exact p = 1.000
- props: worktree-strict 7/7 vs without 7/7, Fisher's exact p = 1.000
- registry: with 6/6 vs without 7/7, Fisher's exact p = 1.000
- registry: worktree 0/6 vs without 7/7, Fisher's exact p = 0.001
- registry: worktree-strict 0/6 vs without 7/7, Fisher's exact p = 0.001
