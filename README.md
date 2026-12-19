# Enodia

Enodia is a coordination layer for parallel AI coding agents. It is a single Go binary that runs a local daemon beside agents such as Claude Code, Codex and Cursor. It watches each agent's git worktree, tracks who owns which files, test-merges branches in the background with `git merge-tree`, and warns agents through harness hooks before they edit, so parallel agents stop duplicating work and breaking each other's code.

> **Status:** early development. `enodia init`, `up`, `down`, `status`, `claim`, `doctor` and `version` work, and `enodia hook claude-code` answers Claude Code's hooks: it warns an agent about other agents' work on a file at the Read, blocks an edit into a confirmed conflict once, and gives a roster when a session starts (`git config enodia.enforce off|once|strict`); `install` prints "not implemented yet".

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
enodia init                   # check git and create the claims log (optional: the daemon creates it too)
enodia up                     # start the daemon in the background
enodia status                 # agents, overlaps, conflicts and claims
enodia status --json          # the same, for scripts
enodia status --check         # exit 1 if any conflicts exist
enodia claim src/api.go       # in an agent's worktree: claim a file for that agent
enodia claim --release src/api.go
enodia down                   # stop the daemon
enodia up --foreground        # debug: run attached, print each result; Ctrl-C stops
```

Claims say who owns a file. The first agent to change a file owns it until that change is gone (undone, or merged into the base), then the claim passes to the next agent still changing it; `enodia claim` makes an explicit claim that lasts until released. Claims only inform: they never block an edit. They live in git, in the ref `refs/enodia/claims` (`git show refs/enodia/claims:claims.json`), so every worktree sees them and they survive a restart. That ref is the only thing Enodia writes outside git's object store; it shows up in `git log --all` and is pushed by `git push --mirror`.

Conflicts are found between agents (`feat/a x feat/b`) and, once the base branch has moved on, between an agent and the base (`feat/b vs main`), for example after another agent's work has been merged.

There is one daemon per repository; every worktree of the repository reaches it. Its socket lives in `$XDG_RUNTIME_DIR/enodia/` (or a private folder in the system temp folder) and its log in `$XDG_STATE_HOME/enodia/` (or `~/.local/state/enodia/`).

Settings come from git config: `git config enodia.base develop` changes the branch agents start from (default `main`), and `git config enodia.includeBaseWorktree true` counts a worktree on that branch as an agent too.

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/enodia/` | CLI entry point (`init`, `up`, `down`, `status`, `claim`, `install`, `doctor`, `version`, `help`) |
| `internal/gitx/` | The only place git runs: subcommand allowlist, timeouts, clean environment, no hooks |
| `internal/gittest/` | Test-only helpers that build throwaway repos with isolated git config |
| `internal/watcher/` | Detects changes in each agent's worktree using file events, no polling; worktree discovery and change snapshots |
| `internal/overlap/` | In-memory index of which agents are changing which files; safe for concurrent use |
| `internal/claims/` | Who owns which file: the claim rules, and the append-only log in `refs/enodia/claims` |
| `internal/merge/` | Background test merges via `git merge-tree --write-tree` |
| `internal/daemon/` | Long-lived process: runs the watcher, keeps the latest state in memory, serves it over a user-only Unix socket (JSON lines) |
| `internal/hooks/` | Per-harness hook adapters (Claude Code first); fail open |
| `internal/mcp/` | MCP server: `claim`, `who_owns`, `peers`, `report_done` (planned, step 2.6) |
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
