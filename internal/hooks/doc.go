// Package hooks provides per-harness hook adapters, starting with Claude
// Code, that deliver warnings into an agent's context before it edits. Hooks
// fail open: if the daemon is slow or unavailable, the agent carries on.
package hooks
