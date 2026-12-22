| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | with | 2 | 1 | 50% (9–91%) | — | 0.0 | 1.0 | — | 13.5 | 0.0 | 0.0 | 0.5 | 45 | 865152 | $0.028 |
| landing | without | 2 | 2 | 100% (34–100%) | — | 2.0 | 2.0 | — | — | — | — | — | 49 | 793936 | $0.029 |
| landing | worktree | 2 | 1 | 50% (9–91%) | — | 0.0 | 3.0 | 0.0 | 8.0 | 3.0 | 3.0 | 2.0 | 63 | 1126626 | $0.036 |
| landing | worktree-strict | 2 | 0 | 0% (0–66%) | — | 0.0 | 4.5 | 2.0 | 13.5 | 4.5 | 3.0 | 3.5 | 71 | 1239837 | $0.040 |
| props | with | 2 | 2 | 100% (34–100%) | 0 | 0.0 | 0.0 | — | 2.0 | 0.0 | 0.0 | 0.0 | 31 | 544227 | $0.018 |
| props | without | 2 | 2 | 100% (34–100%) | 0 | 0.0 | 0.0 | — | — | — | — | — | 27 | 468152 | $0.017 |
| props | worktree | 2 | 2 | 100% (34–100%) | 0 | 0.0 | 0.0 | 0.0 | 0.5 | 0.0 | 0.0 | 0.0 | 63 | 608300 | $0.020 |
| props | worktree-strict | 2 | 2 | 100% (34–100%) | 0 | 0.0 | 0.0 | 0.0 | 1.0 | 0.0 | 0.0 | 0.0 | 32 | 616134 | $0.021 |
| registry | with | 1 | 1 | 100% (21–100%) | 0 | 0.0 | 4.0 | — | 17.0 | 0.0 | 0.0 | 6.0 | 41 | 962076 | $0.027 |
| registry | without | 1 | 1 | 100% (21–100%) | 0 | 0.0 | 4.0 | — | — | — | — | — | 36 | 575513 | $0.021 |
| registry | worktree | 1 | 0 | 0% (0–79%) | 0 | 0.0 | 0.0 | 2.0 | 19.0 | 0.0 | 0.0 | 6.0 | 36 | 826317 | $0.027 |
| registry | worktree-strict | 2 | 0 | 0% (0–66%) | 0 | 0.0 | 1.5 | 2.0 | 14.0 | 1.5 | 1.0 | 4.0 | 42 | 739004 | $0.027 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | with | 50% (1/2) | 57.5 (×1.01) | 10.5 | 10.5 | 45 (×0.92) |
| landing | without | 100% (2/2) | 57.0 (×1.00) | 18.0 | — | 49 (×1.00) |
| landing | worktree | 50% (1/2) | 72.0 (×1.26) | 7.5 | 7.0 | 63 (×1.28) |
| landing | worktree-strict | 0% (0/2) | 80.0 (×1.40) | 6.5 | 10.5 | 71 (×1.43) |
| props | with | 100% (2/2) | 33.0 (×1.14) | 2.5 | 2.0 | 31 (×1.13) |
| props | without | 100% (2/2) | 29.0 (×1.00) | 4.5 | — | 27 (×1.00) |
| props | worktree | 100% (2/2) | 36.0 (×1.24) | 2.5 | 0.5 | 63 (×2.31) |
| props | worktree-strict | 100% (2/2) | 51.0 (×1.76) | 5.0 | 1.0 | 32 (×1.17) |
| registry | with | 100% (1/1) | 72.0 (×1.44) | 23.0 | 16.0 | 41 (×1.13) |
| registry | without | 100% (1/1) | 50.0 (×1.00) | 19.0 | — | 36 (×1.00) |
| registry | worktree | 0% (0/1) | 66.0 (×1.32) | 11.0 | 16.0 | 36 (×1.00) |
| registry | worktree-strict | 0% (0/2) | 55.5 (×1.11) | 13.0 | 13.0 | 42 (×1.17) |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| with | 315 | 22 ms | 91 ms | 203 ms | 293 | 21 | 1 |
| worktree | 360 | 21 ms | 99 ms | 213 ms | 314 | 20 | 1 |
| worktree-strict | 476 | 21 ms | 93 ms | 139 ms | 413 | 43 | 0 |

Pass rates against without (two-sided):

- landing: with 1/2 vs without 2/2, Fisher's exact p = 1.000
- landing: worktree 1/2 vs without 2/2, Fisher's exact p = 1.000
- landing: worktree-strict 0/2 vs without 2/2, Fisher's exact p = 0.333
- props: with 2/2 vs without 2/2, Fisher's exact p = 1.000
- props: worktree 2/2 vs without 2/2, Fisher's exact p = 1.000
- props: worktree-strict 2/2 vs without 2/2, Fisher's exact p = 1.000
- registry: with 1/1 vs without 1/1, Fisher's exact p = 1.000
- registry: worktree 0/1 vs without 1/1, Fisher's exact p = 1.000
- registry: worktree-strict 0/2 vs without 1/1, Fisher's exact p = 0.333
