# Enodia

Enodia is a coordination layer for parallel AI coding agents. It is a single Go binary that runs a local daemon beside agents such as Claude Code, Codex and Cursor. It watches each agent's git worktree, tracks who owns which files, test-merges branches in the background with `git merge-tree`, and warns agents through harness hooks before they edit, so parallel agents stop duplicating work and breaking each other's code.

> **Status:** early development. `enodia version`, `enodia doctor` and the temporary `enodia watch` debug command work; every other command prints "not implemented yet".

## Dev quick start

Requires Go 1.24+ and git 2.38+.

```sh
make build            # builds bin/enodia
make test             # go test ./... (everything)
make test-fast        # go test -short ./... (skips tests that wait in real time)
make lint             # go vet ./...
./bin/enodia doctor   # checks git version and that you're in a git repo
./bin/enodia version
./bin/enodia watch    # debug: watch agent worktrees, print each result; Ctrl-C stops
```

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/enodia/` | CLI entry point (`init`, `up`, `status`, `claim`, `install`, `doctor`, `version`, `help`) |
| `internal/gitx/` | The only place git runs: subcommand allowlist, timeouts, clean environment |
| `internal/gittest/` | Test-only helpers that build throwaway repos with isolated git config |
| `internal/watcher/` | Detects changes in each agent's worktree using file events, no polling; worktree discovery and change snapshots |
| `internal/overlap/` | In-memory index of which agents are changing which files; safe for concurrent use |
| `internal/claims/` | Who owns what; append-only log under `refs/enodia/` |
| `internal/merge/` | Background test merges via `git merge-tree --write-tree` |
| `internal/daemon/` | Long-lived process; in-memory state; local Unix socket |
| `internal/hooks/` | Per-harness hook adapters (Claude Code first); fail open |
| `internal/mcp/` | MCP server: `claim`, `who_owns`, `peers`, `report_done` |
| `docs/` | Product and research docs |

## Docs

- [Docs index](docs/README.md)
- [Product requirements (PRD)](docs/PRD.md)
- [Research review](docs/research-review.md)
