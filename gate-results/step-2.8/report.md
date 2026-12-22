| Task | Arm | Runs | Passed | Pass rate (95% CI) | Build fails | Overwrites | Failed edits | Merge conflicts | Warnings | Blocks | Retries | Edits after warning | Time (s) | Tokens | Cost |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| landing | with | 4 | 2 | 50% (15–85%) | — | 0.0 | 1.0 | — | 12.2 | 0.2 | 0.0 | 0.8 | 47 | 939480 | $0.030 |
| landing | without | 4 | 4 | 100% (51–100%) | — | 1.0 | 1.5 | — | — | — | — | — | 46 | 806163 | $0.029 |
| landing | worktree | 4 | 1 | 25% (5–70%) | — | 0.0 | 3.2 | 0.5 | 7.0 | 3.2 | 3.2 | 2.2 | 102 | 1143174 | $0.037 |
| landing | worktree-strict | 4 | 1 | 25% (5–70%) | — | 0.0 | 3.8 | 1.8 | 10.2 | 3.8 | 3.0 | 2.2 | 66 | 1181254 | $0.039 |
| props | with | 3 | 3 | 100% (44–100%) | 0 | 0.0 | 0.0 | — | 2.7 | 0.0 | 0.0 | 0.0 | 29 | 533410 | $0.018 |
| props | without | 3 | 3 | 100% (44–100%) | 0 | 0.0 | 0.0 | — | — | — | — | — | 27 | 455585 | $0.017 |
| props | worktree | 3 | 2 | 67% (21–94%) | 0 | 0.0 | 0.7 | 0.0 | 2.3 | 0.0 | 0.0 | 0.0 | 60 | 701809 | $0.023 |
| props | worktree-strict | 4 | 4 | 100% (51–100%) | 0 | 0.0 | 0.0 | 0.0 | 1.8 | 0.0 | 0.0 | 0.0 | 31 | 597709 | $0.021 |
| registry | with | 3 | 3 | 100% (44–100%) | 0 | 0.0 | 6.7 | — | 19.0 | 0.0 | 0.0 | 5.7 | 52 | 1198743 | $0.032 |
| registry | without | 3 | 3 | 100% (44–100%) | 0 | 0.0 | 6.0 | — | — | — | — | — | 44 | 725522 | $0.023 |
| registry | worktree | 3 | 0 | 0% (0–56%) | 0 | 0.0 | 0.7 | 2.0 | 15.3 | 0.7 | 0.7 | 6.0 | 38 | 770924 | $0.025 |
| registry | worktree-strict | 3 | 0 | 0% (0–56%) | 0 | 0.0 | 1.0 | 2.0 | 16.7 | 1.0 | 0.7 | 5.0 | 40 | 758220 | $0.027 |

Overhead beside pass rate (means per run; × is the ratio to without):

| Task | Arm | Pass rate | Tool calls | Reads | Warnings delivered | Wall time (s) |
| --- | --- | --- | --- | --- | --- | --- |
| landing | with | 50% (2/4) | 62.5 (×1.10) | 11.8 | 10.5 | 47 (×1.03) |
| landing | without | 100% (4/4) | 57.0 (×1.00) | 18.8 | — | 46 (×1.00) |
| landing | worktree | 25% (1/4) | 76.2 (×1.34) | 8.8 | 6.2 | 102 (×2.21) |
| landing | worktree-strict | 25% (1/4) | 78.2 (×1.37) | 7.5 | 8.5 | 66 (×1.45) |
| props | with | 100% (3/3) | 34.0 (×1.29) | 3.0 | 2.7 | 29 (×1.10) |
| props | without | 100% (3/3) | 26.3 (×1.00) | 3.7 | — | 27 (×1.00) |
| props | worktree | 67% (2/3) | 43.0 (×1.63) | 2.0 | 2.0 | 60 (×2.27) |
| props | worktree-strict | 100% (4/4) | 46.8 (×1.78) | 5.2 | 1.8 | 31 (×1.18) |
| registry | with | 100% (3/3) | 80.3 (×1.41) | 24.0 | 17.0 | 52 (×1.18) |
| registry | without | 100% (3/3) | 57.0 (×1.00) | 21.3 | — | 44 (×1.00) |
| registry | worktree | 0% (0/3) | 55.0 (×0.96) | 11.3 | 14.0 | 38 (×0.88) |
| registry | worktree-strict | 0% (0/3) | 56.0 (×0.98) | 12.3 | 14.7 | 40 (×0.92) |

Hook calls as Claude Code timed them (hook_started to hook_response), all tasks pooled:

| Arm | Calls | p50 | p99 | Max | Over 10 ms | Over 50 ms | Over 200 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| with | 717 | 22 ms | 108 ms | 227 ms | 658 | 52 | 2 |
| worktree | 771 | 21 ms | 105 ms | 270 ms | 665 | 58 | 3 |
| worktree-strict | 850 | 21 ms | 107 ms | 149 ms | 761 | 80 | 0 |

Pass rates against without (two-sided):

- landing: with 2/4 vs without 4/4, Fisher's exact p = 0.429
- landing: worktree 1/4 vs without 4/4, Fisher's exact p = 0.143
- landing: worktree-strict 1/4 vs without 4/4, Fisher's exact p = 0.143
- props: with 3/3 vs without 3/3, Fisher's exact p = 1.000
- props: worktree 2/3 vs without 3/3, Fisher's exact p = 1.000
- props: worktree-strict 4/4 vs without 3/3, Fisher's exact p = 1.000
- registry: with 3/3 vs without 3/3, Fisher's exact p = 1.000
- registry: worktree 0/3 vs without 3/3, Fisher's exact p = 0.100
- registry: worktree-strict 0/3 vs without 3/3, Fisher's exact p = 0.100
