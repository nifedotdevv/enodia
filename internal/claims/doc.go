// Package claims records which agent owns which files and functions. Claims
// are kept in an append-only log stored under the refs/enodia/ git ref
// namespace, so they sync across worktrees and survive restarts.
package claims
