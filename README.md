# Enodia

Enodia is a coordination layer for parallel AI coding agents. It is a single Go binary that runs a local daemon beside agents such as Claude Code, Codex and Cursor. It watches each agent's git worktree, tracks who owns which files, test-merges branches in the background with `git merge-tree`, and warns agents through harness hooks before they edit, so parallel agents stop duplicating work and breaking each other's code.

> **Status:** early development. `enodia up`, `down`, `status`, `doctor` and `version` work; `init`, `claim` and `install` print "not implemented yet".

## Dev quick start

Requires Go 1.24+ and git 2.38+.

```sh
make build            # builds bin/enodia
make test             # go test ./... (every unit and integration test)
make test-fast        # go test -short ./... (skips tests that wait in real time)
make e2e              # end-to-end: the real binary, a temp repo, scripted agents
make lint             # go vet, the end-to-end test included
./bin/enodia doctor   # checks git version and that you're in a git repo
./bin/enodia version
```

## Try it

Each agent works in its own git worktree. From inside the repository:

```sh
enodia up                     # start the daemon in the background
enodia status                 # agents, overlaps and conflicts
enodia status --json          # the same, for scripts
enodia status --check         # exit 1 if any conflicts exist
enodia down                   # stop the daemon
enodia up --foreground        # debug: run attached, print each result; Ctrl-C stops
```

Conflicts are found between agents (`feat/a x feat/b`) and, once the base branch has moved on, between an agent and the base (`feat/b vs main`), for example after another agent's work has been merged.

There is one daemon per repository; every worktree of the repository reaches it. Its socket lives in `$XDG_RUNTIME_DIR/enodia/` (or a private folder in the system temp folder) and its log in `$XDG_STATE_HOME/enodia/` (or `~/.local/state/enodia/`).

Settings come from git config: `git config enodia.base develop` changes the branch agents start from (default `main`), and `git config enodia.includeBaseWorktree true` counts a worktree on that branch as an agent too.

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/enodia/` | CLI entry point (`init`, `up`, `down`, `status`, `claim`, `install`, `doctor`, `version`, `help`) |
| `internal/gitx/` | The only place git runs: subcommand allowlist, timeouts, clean environment |
| `internal/gittest/` | Test-only helpers that build throwaway repos with isolated git config |
| `internal/watcher/` | Detects changes in each agent's worktree using file events, no polling; worktree discovery and change snapshots |
| `internal/overlap/` | In-memory index of which agents are changing which files; safe for concurrent use |
| `internal/claims/` | Who owns what; append-only log under `refs/enodia/` |
| `internal/merge/` | Background test merges via `git merge-tree --write-tree` |
| `internal/daemon/` | Long-lived process: runs the watcher, keeps the latest state in memory, serves it over a user-only Unix socket (JSON lines) |
| `internal/hooks/` | Per-harness hook adapters (Claude Code first); fail open |
| `internal/mcp/` | MCP server: `claim`, `who_owns`, `peers`, `report_done` |
| `docs/` | Product and research docs |
| `web/` | The landing page (Astro, static); see [web/README.md](web/README.md) |

## Docs

- [Docs index](docs/README.md)
- [Product requirements (PRD)](docs/PRD.md)
- [Phase 1 report](docs/phase-1-report.md)
- [Research review](docs/research-review.md)
- [Landing page](web/) ([spec](docs/landing-page-spec.md), [what changes when Phase 2 ships](web/TODO.md))

## Licence

[Apache 2.0](LICENSE).
