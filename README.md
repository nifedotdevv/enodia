# Enodia

Enodia is a coordination layer for parallel AI coding agents. It is a single Go binary that runs a local daemon beside agents such as Claude Code, Codex and Cursor. It watches each agent's git worktree, tracks who owns which files, test-merges branches in the background with `git merge-tree`, and warns agents through harness hooks before they edit, so parallel agents stop duplicating work and breaking each other's code.

> **Status:** early development. `enodia init`, `up`, `down`, `status`, `claim`, `install`, `uninstall`, `doctor` and `version` work. `enodia install claude-code` wires Enodia's hooks into Claude Code for every worktree of the repository; the hooks warn an agent about other agents' work on a file at the Read, block an edit into a confirmed conflict once, and give a roster when a session starts (`git config enodia.enforce off|once|strict`). Subagents of a session are agents of their own, in a shared folder or in their own worktrees: a subagent is told when a sibling changed or created a file it is about to read, edit or add to. Agents can also ask Enodia directly through its MCP server (`enodia mcp`): `claim`, `who_owns`, `peers` and `report_done`, answered with facts only.

## Dev quick start

Requires Go 1.24+ and git 2.38+.

```sh
make build            # builds bin/enodia
make test             # go test ./... (every unit and integration test)
make test-fast        # go test -short ./... (skips tests that wait in real time)
make e2e              # end-to-end: the real binary, a temp repo, scripted agents
make lint             # go vet, the end-to-end test included
make live             # opt-in: real Claude Code sessions (Haiku) in a temp repo; needs a signed-in claude
make gate             # opt-in: the gate demo, with and without Enodia, compared (Haiku; GATE_DIR keeps the runs)
./bin/enodia doctor   # checks git, Claude Code, the installed hooks and the daemon
./bin/enodia version
```

## Try it

Each agent works in its own git worktree. From inside the repository:

```sh
enodia init                   # check git and create the claims log (optional: the daemon creates it too)
enodia up                     # start the daemon in the background
enodia install claude-code    # add Enodia's hooks to Claude Code, for sessions in every worktree
enodia doctor                 # check the hooks are installed and reach the daemon from every worktree
enodia status                 # agents, overlaps, conflicts and claims
enodia status --json          # the same, for scripts
enodia status --check         # exit 1 if any conflicts exist
enodia claim src/api.go       # in an agent's worktree: claim a file for that agent
enodia claim --release src/api.go
enodia down                   # stop the daemon
enodia uninstall claude-code  # remove exactly the hooks install added
enodia install merge-driver   # opt in: git merge keeps both sides' additions (git 2.44+)
enodia uninstall merge-driver # remove exactly what that added
enodia up --foreground        # debug: run attached, print each result; Ctrl-C stops
```

Claims say who owns a file. The first agent to change a file owns it until that change is gone (undone, or merged into the base), then the claim passes to the next agent still changing it; `enodia claim` makes an explicit claim that lasts until released. Claims only inform: they never block an edit. They live in git, in the ref `refs/enodia/claims` (`git show refs/enodia/claims:claims.json`), so every worktree sees them and they survive a restart. That ref is the only thing Enodia writes outside git's object store; it shows up in `git log --all` and is pushed by `git push --mirror`.

`enodia install claude-code` merges seven hooks (`PreToolUse` on Read, Edit, Write and NotebookEdit, `PreToolUse` on Enodia's MCP tools, `SessionStart`, `SubagentStart`, `PostToolUse` on Agent, Edit, Write and NotebookEdit, `SubagentStop`, `SessionEnd`) into the main checkout's `.claude/settings.local.json`, which Claude Code reads for sessions in every worktree. Your other settings and hooks stay exactly as they are, byte for byte, and `uninstall` gives the file back as it was. If git doesn't ignore the file yet, install adds it to `.git/info/exclude`. In a bare repository, which has no main checkout, each worktree gets its own file; run install again after adding a worktree. Install also registers Enodia's MCP server in each worktree's `.mcp.json` (never a committed one, and kept out of git the same way); interactive sessions ask once to approve it. Hooks installed by an earlier version lack the newer ones: `enodia doctor` reports them as out of date, and running install again adds them.

Subagents count as agents too. A subagent that shares its session's folder is named by its type and the end of its ID (`general-purpose #74a6`), and the edits it makes with Edit, Write and NotebookEdit are its own: a sibling reading or editing one of those files, or creating a file beside the ones it created, is told so. In one folder nothing is ever blocked, since there is nothing to merge. A subagent with its own worktree (`isolation: worktree`) shows its name in place of `worktree-agent-<id>`. Claude Code's nested worktrees under `.claude/worktrees/` and its sandbox's empty read-only placeholder files never count as changes.

Conflicts are found between agents (`feat/a x feat/b`) and, once the base branch has moved on, between an agent and the base (`feat/b vs main`), for example after another agent's work has been merged.

### The merge driver

`enodia install merge-driver` is opt-in. When two sides of a `git merge` only added lines at the same spot of a file, it keeps both, ours first, and prints the file and the number of hunks so you can review them:

```
enodia: combined both sides' additions in PLUGINS.md (1 hunk); review it
```

It runs during your own merge, and also during rebase, cherry-pick and stash pop (a stash that combines cleanly is then dropped), with nothing to check the result, so it leaves everything else as a normal conflict: any change or deletion on either side, a file both sides created, binaries, lockfiles, generated files (`linguist-generated`, or a `Code generated ... DO NOT EDIT` or `@generated` mark; an unmarked generated file is not recognised) and files without a final newline. Keeping both is still not always right: two agents adding the same function under different bodies merge into code that does not build. Order is merge order, so a sorted list may come out unsorted.

With no pattern it applies to every file that has no `merge` attribute of its own (it sets `merge.default`, so your `.gitattributes` wins, and a `merge.default` you already have is not replaced). `enodia install merge-driver '*.md' '*.go'` limits it to those patterns, in `.git/info/attributes`. It writes only your repository's `.git`, never a committed file. If the `enodia` binary goes missing or fails, git's own merge runs instead. While it is installed, the daemon reports such conflicts as `additive`, warns about them and never blocks on them.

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
| `internal/mergedriver/` | The opt-in git merge driver: which conflicts may keep both sides, and building them |
| `internal/daemon/` | Long-lived process: runs the watcher, keeps the latest state in memory, serves it over a user-only Unix socket (JSON lines) |
| `internal/hooks/` | Per-harness hook adapters (Claude Code first); fail open |
| `internal/mcp/` | MCP server (`enodia mcp`): `claim`, `who_owns`, `peers`, `report_done`, answered by the daemon |
| `scripts/gate/` | The evaluation tasks (landing page, props, registry): four subagents with Enodia, without it, or in worktrees (`make gate`) |
| `docs/` | Product and research docs |
| `web/` | The landing page (Astro, static); see [web/README.md](web/README.md) |

## Docs

- [Docs index](docs/README.md)
- [Product requirements (PRD)](docs/PRD.md)
- [Phase 1 report](docs/phase-1-report.md)
- [Phase 2 report](docs/phase-2-report.md): the gate demo and a 120-run batch with and without Enodia; the gate partially met
- [Phase 3 plan](docs/phase-3-plan.md): a control arm, additive merges, less noise and faster hooks, then the evaluation again
- [Research review](docs/research-review.md)
- [Landing page](web/) ([spec](docs/landing-page-spec.md), [what changes when Phase 2 ships](web/TODO.md))

## Licence

[Apache 2.0](LICENSE).
