| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | with | 9 | 7 | 78% (45–94%) | — | 0.0 | 1.4 | — | 12.1 | 0.6 | 0.0 | 0.4 | 55 | 859410 | $0.029 |
| landing | without | 9 | 7 | 78% (45–94%) | — | 1.4 | 1.7 | — | — | — | — | — | 46 | 737070 | $0.027 |
| landing | worktree | 9 | 4 | 44% (19–73%) | — | 0.0 | 3.2 | 0.8 | 7.2 | 3.2 | 2.8 | 1.7 | 106 | 1196996 | $0.038 |
| landing | worktree-strict | 9 | 2 | 22% (6–55%) | — | 0.0 | 2.7 | 1.1 | 7.4 | 2.7 | 1.6 | 2.0 | 83 | 1088543 | $0.037 |
| props | with | 8 | 8 | 100% (68–100%) | 0 | 0.0 | 0.0 | — | 3.4 | 0.0 | 0.0 | 0.0 | 34 | 556563 | $0.019 |
| props | without | 9 | 9 | 100% (70–100%) | 0 | 0.0 | 0.0 | — | — | — | — | — | 32 | 441387 | $0.016 |
| props | worktree | 8 | 7 | 88% (53–98%) | 0 | 0.0 | 0.2 | 0.0 | 2.1 | 0.0 | 0.0 | 0.0 | 48 | 623751 | $0.021 |
| props | worktree-strict | 8 | 8 | 100% (68–100%) | 0 | 0.0 | 0.0 | 0.0 | 1.9 | 0.0 | 0.0 | 0.0 | 40 | 596417 | $0.021 |
| registry | with | 8 | 8 | 100% (68–100%) | 0 | 0.0 | 9.0 | — | 19.0 | 0.0 | 0.0 | 5.8 | 77 | 1255380 | $0.034 |
| registry | without | 8 | 8 | 100% (68–100%) | 0 | 0.0 | 7.0 | — | — | — | — | — | 112 | 775961 | $0.026 |
| registry | worktree | 8 | 0 | 0% (0–32%) | 0 | 0.0 | 0.4 | 2.0 | 13.1 | 0.4 | 0.4 | 4.8 | 49 | 761440 | $0.026 |
| registry | worktree-strict | 8 | 0 | 0% (0–32%) | 0 | 0.0 | 1.4 | 2.0 | 16.5 | 1.4 | 1.0 | 5.1 | 106 | 774771 | $0.026 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | with | 78% (7/9) | 63.0 (×1.26) | 13.2 | 10.4 | 55 (×1.19) |
| landing | without | 78% (7/9) | 50.0 (×1.00) | 14.3 | — | 46 (×1.00) |
| landing | worktree | 44% (4/9) | 75.8 (×1.52) | 6.7 | 6.4 | 106 (×2.31) |
| landing | worktree-strict | 22% (2/9) | 70.2 (×1.40) | 5.6 | 6.3 | 83 (×1.81) |
| props | with | 100% (8/8) | 36.6 (×1.43) | 5.0 | 3.4 | 34 (×1.08) |
| props | without | 100% (9/9) | 25.6 (×1.00) | 4.6 | — | 32 (×1.00) |
| props | worktree | 88% (7/8) | 39.4 (×1.54) | 3.8 | 2.0 | 48 (×1.52) |
| props | worktree-strict | 100% (8/8) | 40.2 (×1.57) | 3.5 | 1.9 | 40 (×1.27) |
| registry | with | 100% (8/8) | 88.9 (×1.45) | 30.0 | 17.9 | 77 (×0.69) |
| registry | without | 100% (8/8) | 61.1 (×1.00) | 23.4 | — | 112 (×1.00) |
| registry | worktree | 0% (0/8) | 55.1 (×0.90) | 9.0 | 11.5 | 49 (×0.44) |
| registry | worktree-strict | 0% (0/8) | 55.8 (×0.91) | 8.9 | 14.0 | 106 (×0.95) |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| with | 1854 | 21 ms | 105 ms | 240 ms | 1643 | 144 | 3 |
| worktree | 1858 | 20 ms | 96 ms | 270 ms | 1592 | 111 | 3 |
| worktree-strict | 1813 | 20 ms | 98 ms | 149 ms | 1575 | 146 | 0 |

Pass rates against without (two-sided):

- landing: with 7/9 vs without 7/9, Fisher's exact p = 1.000
- landing: worktree 4/9 vs without 7/9, Fisher's exact p = 0.335
- landing: worktree-strict 2/9 vs without 7/9, Fisher's exact p = 0.057
- props: with 8/8 vs without 9/9, Fisher's exact p = 1.000
- props: worktree 7/8 vs without 9/9, Fisher's exact p = 0.471
- props: worktree-strict 8/8 vs without 9/9, Fisher's exact p = 1.000
- registry: with 8/8 vs without 8/8, Fisher's exact p = 1.000
- registry: worktree 0/8 vs without 8/8, Fisher's exact p = 0.000
- registry: worktree-strict 0/8 vs without 8/8, Fisher's exact p = 0.000
