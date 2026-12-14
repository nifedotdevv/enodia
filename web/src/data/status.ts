// Two consecutive `enodia status` reads from the Phase 1 gate demo
// (2026-12-13, 20:33:59, 51 ms apart): agent/ctx and agent/rename have
// both edited money.go, then the merge check finds a content conflict.
// The text is the exact layout printStatus in cmd/enodia/status.go
// produces for those reads; only the repository path is shortened
// (it was an absolute path in the home folder).

export const statusHead = [
  '~/shop (base main)',
  '',
  'AGENT         BRANCH        CHANGED  LAST CHANGE',
  'agent/ctx     agent/ctx     1        20:33:58 (just now)',
  'agent/rename  agent/rename  1        20:33:58 (just now)',
  '',
  'Overlaps (1)',
  '  money.go  agent/ctx, agent/rename',
  '',
];

/** The first read: both agents touched money.go, no merge check yet. */
export const statusBefore = [
  'Conflicts: not checked yet',
  '',
  'Daemon: pid 668128, up 52s, no merge checks yet',
];

/** The next read, 51 ms later: the merge check found the conflict. */
export const statusAfter = {
  heading: 'Conflicts (1)',
  line: { type: 'content', file: 'money.go', pair: 'agent/ctx x agent/rename' },
  tail: ['', 'Daemon: pid 668128, up 52s, last check 20:33:59 (just now)'],
};
