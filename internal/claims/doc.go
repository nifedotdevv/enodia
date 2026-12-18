// Package claims records which agent owns which files.
//
// A claim is a fact for warnings and status: it never blocks an edit.
// There are two kinds. The first agent whose work changes a file owns it
// until that change is gone (undone, or merged into the base) or the agent
// is removed; the claim then passes to the next agent still changing the
// file. An agent can also claim a file explicitly, and keeps it until it
// releases it or is removed.
//
// Tracker applies those rules in memory and returns each change as an
// Event. Log stores the claims in git: the ref refs/enodia/claims points
// at an append-only chain of commits, each holding every live claim
// (claims.json) and the events since the commit before (events.jsonl).
// All worktrees of a repository share its refs, so every agent on the
// machine sees one log, and a restarted daemon reads it back from one
// commit.
package claims
