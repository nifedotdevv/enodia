// Real material from the Phase 1 gate demo, 13 Dec 2026: two headless
// Claude Code agents, agent/ctx and agent/rename, each in its own worktree
// of a sample Go project, while Enodia watched. Everything here was read
// from what that run left in ~/enodia-gate, not made up:
//
// - Status cards: lines of logs/status.jsonl (a recorder reading
//   `enodia status --json` every 50 ms), printed by cmd/enodia's own
//   printStatus at the time each was read. Only the repository path is
//   shortened, from /home/<user>/enodia-gate/shop.
// - Edit and flag times: logs/analysis-agents.txt (from the agents'
//   transcripts and the recorder) and logs/daemon.log.
// - Snapshot hashes: the commits Enodia wrote for its merge checks, which
//   have no ref; found with `git fsck --unreachable`, matched to the
//   daemon log by the files each one changes, and ordered by content.
//   Snapshots of the sandbox's 23 placeholder files (see the Phase 1
//   report's known limitations) are left out of the trails.
// - Commits: `git log` of the sample repository after the run.
// - merge-tree output: Enodia's own command (`git merge-tree --write-tree
//   --name-only`, without -z) re-run on a copy of the repository, on the
//   two snapshots of the first check.
// The summary numbers (0.59 s, 0.57 to 0.66 s, 0.97 s) are read from
// docs/phase-1-report.md at build time instead; see metrics.ts.

export const REPO_PATH = '~/enodia-gate/shop';

/** Status reads, oldest first; the last is the one shown in front. */
export const statusHistory = [
  {
    "at": "20:33:59.231",
    "note": "One agent has changed money.go.",
    "lines": [
      "~/enodia-gate/shop (base main)",
      "",
      "AGENT         BRANCH        CHANGED  LAST CHANGE",
      "agent/ctx     agent/ctx     0        -",
      "agent/rename  agent/rename  1        20:33:58 (just now)",
      "",
      "Overlaps: none",
      "",
      "Conflicts: none",
      "",
      "Daemon: pid 668128, up 51s, no merge checks yet"
    ]
  },
  {
    "at": "20:33:59.485",
    "note": "Both have: an overlap, not yet checked.",
    "lines": [
      "~/enodia-gate/shop (base main)",
      "",
      "AGENT         BRANCH        CHANGED  LAST CHANGE",
      "agent/ctx     agent/ctx     1        20:33:58 (just now)",
      "agent/rename  agent/rename  1        20:33:58 (just now)",
      "",
      "Overlaps (1)",
      "  money.go  agent/ctx, agent/rename",
      "",
      "Conflicts: not checked yet",
      "",
      "Daemon: pid 668128, up 52s, no merge checks yet"
    ]
  },
  {
    "at": "20:33:59.536",
    "note": "Checked: a conflict.",
    "lines": [
      "~/enodia-gate/shop (base main)",
      "",
      "AGENT         BRANCH        CHANGED  LAST CHANGE",
      "agent/ctx     agent/ctx     1        20:33:58 (just now)",
      "agent/rename  agent/rename  1        20:33:58 (just now)",
      "",
      "Overlaps (1)",
      "  money.go  agent/ctx, agent/rename",
      "",
      "Conflicts (1)",
      "  content  money.go  agent/ctx x agent/rename",
      "",
      "Daemon: pid 668128, up 52s, last check 20:33:59 (just now)"
    ]
  }
] as const;

/** Each agent's snapshots while it worked, oldest first: hash and the daemon log's time. */
export const snapshots = {
  'agent/rename': [
    { hash: '108da26', at: '20:33:59', files: 1 },
    { hash: 'b978f0d', at: '20:34:00', files: 3 },
    { hash: '3b96af4', at: '20:34:02', files: 5 },
  ],
  'agent/ctx': [
    { hash: '181f153', at: '20:33:59', files: 1 },
    { hash: '8d1f3e1', at: '20:34:00', files: 2 },
    { hash: '8899bc2', at: '20:34:03', files: 3 },
    { hash: 'bd8af7f', at: '20:34:04', files: 4 },
    { hash: '5f6b29f', at: '20:34:05', files: 5 },
    { hash: 'f44290f', at: '20:34:08', files: 5 },
    { hash: '4fa7c79', at: '20:34:09', files: 5 },
  ],
} as const;

/** `git log --oneline` of each branch after the run (agent/rename was fast-forwarded into main). */
export const branchLog = {
  main: ['82b43ea Rename FormatPrice to FormatAmount', 'e4b899b Sample shop project'],
  'agent/rename': ['82b43ea Rename FormatPrice to FormatAmount', 'e4b899b Sample shop project'],
  'agent/ctx': ['6ac5d4b Add a context parameter to FormatPrice', 'e4b899b Sample shop project'],
} as const;

export const BASE_COMMIT = 'e4b899b';
export const COMMITS = { 'agent/rename': '82b43ea', 'agent/ctx': '6ac5d4b' } as const;

/** The first conflict, as `enodia status --json` reported it (conflicts[0]). */
export const record = {
  at: '20:33:59.536',
  type: 'content',
  file: 'money.go',
  a: 'agent/ctx',
  b: 'agent/rename',
} as const;

/** The first check: Enodia's merge-tree command on the two snapshots, and what git printed. */
export const firstCheck = {
  a: { branch: 'agent/ctx', snapshot: '181f153' },
  b: { branch: 'agent/rename', snapshot: '108da26' },
  base: 'e4b899b',
  command: 'git merge-tree --write-tree --name-only 181f153 108da26',
  output: [
    '969b357ae8ff039f46dc7893e8c2994b3b6bfa55',
    'money.go',
    '',
    'Auto-merging money.go',
    'CONFLICT (content): Merge conflict in money.go',
  ],
  exit: 1,
  /** The conflicted hunk of money.go in the tree merge-tree wrote. */
  hunk: [
    '<<<<<<< 181f153',
    '// FormatPrice renders an amount in cents as dollars, e.g. 1999 -> "$19.99".',
    'func FormatPrice(ctx context.Context, cents int) string {',
    '=======',
    '// FormatAmount renders an amount in cents as dollars, e.g. 1999 -> "$19.99".',
    'func FormatAmount(cents int) string {',
    '>>>>>>> 108da26',
  ],
} as const;

/** Moments of the run for the timeline; t is seconds after agent/ctx's first edit to money.go. */
export const moments = {
  firstEdit: { at: '20:33:58.944', otherAt: '20:33:58.676' },
  flagged: { at: '20:33:59.536' },
  allFive: { at: '20:34:09.118' },
  onMain: { at: '20:39:43.407' },
} as const;

