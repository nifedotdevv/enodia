# Enodia: Product Requirements Document

Dec 13, 2026 · @Olanihun Daniel Oluwanifemi

## Summary

Enodia is a coordination layer that lets several AI coding agents work on one codebase at once without duplicating work or breaking each other's code. It installs as a single command-line tool and runs in the background beside the agents a developer already uses: Claude Code, Codex, Cursor and similar tools, as separate sessions or as subagents in one session.

It watches every agent's branch, tracks who is changing what, spots conflicts and breaking changes before they happen, and puts warnings into the agent's context just before it edits. Developers get one view of all their agents and every conflict as it forms.

## Problem

Agents that work in parallel cannot see each other, so they duplicate work, overwrite files and make changes that clash at merge time. The developer ends up coordinating by hand, which cancels much of the speed gain from running agents in parallel.

Research from 2026 measures the cost:

- **Pairs do worse than one agent.** In CooperBench, two agents given separate features on one repository succeeded about 30% less often than one agent doing both, and success fell from 68.6% with two agents to 30.0% with four ([Khatua 2026](https://doi.org/10.48550/arXiv.2601.13295)).
- **Integration is where it breaks.** In ParallACT, Claude Opus 4.8 solved 62% of conflicting task pairs alone but 16% as two unaware parallel agents. Most failures were patches that each passed their own tests but failed together ([Mediratta 2026](https://doi.org/10.48550/arXiv.2611.00314)).
- **Chat does not fix it.** Only about a fifth of agent messages were read before the recipient's first edit, and about a third were never read ([Mediratta 2026](https://doi.org/10.48550/arXiv.2611.00314)). Removing the message tool in CooperBench did not significantly change success ([Khatua 2026](https://doi.org/10.48550/arXiv.2601.13295)).
- **Structure does.** Shared ownership records, observing peers' commits, planning scopes before work, and typed contracts all improved integration ([Sarkar 2026](https://doi.org/10.48550/arXiv.2606.19616); [Özaytürk 2026](https://doi.org/10.4230/LIPIcs.ESEM.2026.18); [Muku 2026](https://doi.org/10.48550/arXiv.2610.07261); [Xue 2026](https://doi.org/10.48550/arXiv.2610.06481)).

Enodia packages those structural fixes as a tool any developer can install.

## Target users

The first user is a solo developer running two to five agents on one repository; teams and fleets follow.

| Persona | Situation | Pain | Priority |
| --- | --- | --- | --- |
| Solo multi-agent developer | Splits a feature across several harness sessions or worktrees | Merge conflicts and duplicated work erase the speed gain | 1 (launch user) |
| Subagent power user | Fans out parallel subagents inside one harness session | Siblings overwrite each other's files in the shared folder | 2 |
| Small engineering team | Each developer runs their own agents on a shared repository | Agents from different people collide and nobody knows until review | 3 |
| Company running agent fleets | Many background agents open pull requests at scale | No visibility or control over what all the agents are changing | Later |

## Goals and non-goals

**Goals**

- Cut duplicated and conflicting work between parallel agents, measured against CooperBench and ParallACT baselines.
- Warn an agent before it edits, not after a teammate's change lands.
- Work with the harnesses developers already use, with no change to how they prompt.
- Install and run in under five minutes on one machine, with no server, and never slow the developer or their agents down.

**Non-goals**

- Enodia is not a coding agent or a harness. It writes no code.
- It does not split tasks or assign work in v1; the planner comes later.
- It is not a code reviewer, test generator or general guardrail product.
- It does not replace git or pull requests; it works inside them.
- No hosted service in v1; everything runs locally.

## Core features (v1)

V1 ships six features that together stop two to five local agents from colliding.

| # | Feature | What it does | Acceptance criteria |
| --- | --- | --- | --- |
| 1 | Agent activity tracking | Watches every agent's worktree or branch and records which files and functions it is changing | A change shows up in Enodia within 2 seconds, with no action by the agent |
| 2 | Work claiming | Marks a file or function as owned by the agent that first changes it; agents can also claim explicitly | Claims sync across worktrees through git refs; a second agent touching a claimed file is flagged |
| 3 | Early conflict detection | Test-merges every pair of live branches, and each branch against the base branch once the base has moved on, in the background with `git merge-tree` | Overlapping hunks and textual conflicts are reported before either branch is merged, including conflicts with work already merged into the base |
| 4 | Breaking change alerts | Detects changes to exported functions and types and finds callers on other branches | An agent whose code calls a changed signature is warned within one check cycle |
| 5 | In-context warnings | Delivers each warning into the agent's context through harness hooks, when it reads a file and before it edits it | In Claude Code, a warning reaches the agent's context with its Read of the file, before it edits; an edit into a confirmed conflict it hasn't been told about is blocked once |
| 6 | Status view | `enodia status` lists agents, branches, claims and open conflicts, updating live | One command shows the full picture for up to 5 agents |

Agents can also reach Enodia directly through an MCP server with tools such as `claim`, `who_owns`, `peers` and `report_done`.

## Later features (v2 and beyond)

| Feature | What it adds | Why it matters |
| --- | --- | --- |
| Speculative build and test | Builds and tests the merged branches together in the background | Catches semantic conflicts that merge cleanly as text but break at runtime |
| Planner | Splits a task into non-overlapping scopes and suggests a merge order before agents start | Planning ahead beat after-the-fact warnings in NP-Bench ([Muku 2026](https://doi.org/10.48550/arXiv.2610.07261)) |
| Automatic scope inference | Predicts each agent's write set from its live diff and the dependency graph | Removes the hand-written scopes that current planners need |
| Hard enforcement (opt-in) | Hooks block writes to files another agent has claimed | Claims are only advisory in every system studied so far |
| Decision log | A shared record of design decisions agents can read | Stops agents from redoing or contradicting each other's choices |
| Team dashboard (paid) | Cross-machine view, conflict analytics and organization policies | The business model, and the path to teams and fleets |

## Modes

One daemon serves two modes; only how it watches changes differs. Team mode ships first because git makes changes easy to attribute.

|  | Team mode | Subagent mode |
| --- | --- | --- |
| Setup | Separate harness sessions, each on its own branch or worktree | One harness session fanning out parallel subagents |
| Where agents edit | Separate worktrees | Usually one shared folder, unless the harness isolates each subagent |
| When collisions happen | At merge time | Live, as one subagent overwrites another's file |
| How Enodia sees changes | Git diffs per worktree | Hook events carrying the subagent's ID |
| Main protection | Background merge checks and breaking change alerts | File claims checked before every edit, plus sibling notices |
| Main risk | Merge checks across many branch pairs get expensive | The harness may not say which subagent made a change |

## User flows

**Install and start (target: under five minutes)**

1. Install the binary with Homebrew, `go install` or a curl script.
2. Run `enodia init` in the repository to set up storage in git refs.
3. Run `enodia install claude-code` (or another harness) to add hooks and MCP config.
4. Run `enodia up` to start the daemon.
5. Start agents as usual, then run `enodia status` to watch them.

**A conflict caught before it happens**

1. Agent A, on `feat/payments`, changes the signature of `CreateInvoice()`.
2. The daemon sees the diff, records A's claim and finds that `feat/billing-ui` calls `CreateInvoice()`.
3. Agent B, on `feat/billing-ui`, is about to edit a file that calls it.
4. B's pre-edit hook asks the daemon and receives: "Agent A on `feat/payments` changed `CreateInvoice()` two minutes ago; the new signature is …".
5. B adapts its code, and `enodia status` shows the conflict as resolved before either branch is merged.

## Architecture and delivery

Enodia ships as one Go binary that runs a local daemon beside the developer's agents, with no server and no account.

```mermaid
flowchart TB
    subgraph agents["Your agents, in any harness"]
        A["Agent A · Claude Code<br/>worktree feat/payments"]
        B["Agent B · Codex<br/>worktree feat/billing-ui"]
        S["Subagents<br/>share one folder"]
    end
    subgraph daemon["Enodia daemon, one Go binary"]
        W["Watcher<br/>events, no polling"] --> C["Claim log<br/>stored in git refs"] --> M["Merge checker<br/>git merge-tree"] --> R["Router<br/>who must hear it"]
    end
    agents -- "diffs, read from git" --> daemon
    agents -- "MCP: claim, who_owns" --> daemon
    R == "warnings via hooks" ==> agents
    daemon --> ST["enodia status<br/>the developer's live view"]
```

The daemon reads each agent's changes from git, so agents need no setup to be watched. Warnings go back to agents through harness hooks, and agents can call the daemon directly through MCP.

- **Binary and CLI:** `enodia init`, `up`, `status`, `claim`, `install <harness>`, `doctor`. Installed with Homebrew, `go install` or a curl script.
- **Daemon:** a long-running, event-driven process that sits idle when nothing changes; the CLI, hooks and MCP server reach it over a local Unix socket.
- **Storage:** an append-only event log under a custom git ref, so claims sync with normal fetch and push and survive restarts.
- **MCP server:** built into the daemon, so any MCP-capable harness can connect with one config entry.
- **Hook adapters:** one small adapter per harness, starting with Claude Code. Where a harness has no hooks, MCP plus an instruction file such as `AGENTS.md` is the fallback.
- **Business model:** open-source core; a paid team layer later with a cross-machine dashboard, conflict analytics and policies.

### Performance: invisible by design

Enodia stays off the critical path. Hooks answer from memory, heavy work runs in the background at low priority, and if anything fails the agent carries on as if Enodia were not there.

| Design choice | What it means | Why |
| --- | --- | --- |
| Event-driven watching | OS file events (`fsnotify`) plus git hooks, debounced for about half a second; no polling of `git status` | Near-zero CPU while agents are idle |
| Overlap index | An in-memory map from each file to the agents touching it | Merge checks run only for branch pairs that share files, not every pair |
| Incremental checks | Re-check only what a new diff touches | Cost grows with changes, not with repository size |
| Hot path in memory | Pre-edit hooks read precomputed state over the Unix socket | A hook adds milliseconds, not seconds, to an edit |
| Fail open with a timeout | If the daemon is slow or down, the hook returns nothing after a short timeout | The agent never waits on Enodia |
| Low priority and caps | Background work runs at low CPU and I/O priority, one merge check at a time | Builds, tests and editors keep their speed |
| Lean warnings | One to three lines, only about the file being edited, never repeated | Protects the agent's context window and token cost |
| Batched writes | Claims are flushed to git refs in batches | Few disk writes and no git lock contention |

**Performance budget (v1 targets)**

| Measure | Target |
| --- | --- |
| Idle CPU | About 0% |
| Memory for 5 agents | Under 50 MB |
| Hook latency (p99) | Under 50 ms |
| Change detected to warning ready | Under 2 s |
| Hook timeout before failing open | 200 ms |

### Safety

- **Read-only toward your code.** The daemon never edits files, switches branches, commits or pushes. Its only writes go to its own ref namespace, `refs/enodia/`.
- **Merge checks touch no working folder.** `git merge-tree --write-tree` (Git 2.38 or later) computes merges inside git's object store; leftover objects are cleared by normal `git gc`.
- **Local only.** The socket is readable only by the user's account. There is no network listener and no telemetry by default.
- **Facts, not free text, between agents.** Enodia builds every warning from structured data (agent, branch, file, symbol, time). It never pastes one agent's messages or commit text into another agent's context, which closes a prompt-injection path. In one study, free-form agent chat let planted malicious messages reach 19 of 20 benign workers ([Xue 2026](https://doi.org/10.48550/arXiv.2610.06481)).
- **Blocking is a one-time safety net.** By default Enodia blocks at most one edit per confirmed conflict (merge-tree reports it and a re-check shows it is current), and only when the agent hasn't been told about it; an overlap that merges cleanly is never blocked. `git config enodia.enforce off` turns blocking off. Blocking writes to claimed files is an opt-in later feature.
- **Optional signed events.** Claim records can be signed, so the log shows which agent wrote what.

## How tools like this work

Coordination tools for agents are built from about nine ordinary building blocks; none of them is AI. Learning them in this order gives you everything v1 needs.

| # | Building block | What it is | How Enodia uses it | How to learn it |
| --- | --- | --- | --- | --- |
| 1 | Git worktrees | Several checked-out branches of one repository, each in its own folder | Each agent works in a worktree; Enodia watches each one | Run `git worktree add` for two branches and edit both |
| 2 | Git internals: refs and objects | Git stores data as objects, and refs are named pointers to them | Claims and events live under a custom ref such as `refs/enodia/`, so they sync with fetch and push | Read the "Git Internals" chapter of the Pro Git book |
| 3 | `git merge-tree` | Computes a merge result without touching any working folder | The background test merge between every pair of branches | Run `git merge-tree --write-tree` on two branches with a deliberate conflict |
| 4 | File watching | The operating system notifies a program when files change | Detects agent edits as they happen | Build a small Go watcher with the `fsnotify` package |
| 5 | Daemons and local IPC | A long-running background process that other programs talk to over a Unix socket | `enodia up` starts the daemon; the CLI, hooks and MCP server query it | Write a Go server on a Unix socket and a CLI client for it |
| 6 | Append-only logs and CRDTs | Data structures where many writers' updates merge to the same state in any order | Claim records from several agents never overwrite each other | Read the grite paper ([Sarkar 2026](https://doi.org/10.48550/arXiv.2606.19616)) and a CRDT introduction |
| 7 | Model Context Protocol (MCP) | A standard way for an agent to call tools exposed by another program | Agents call `claim`, `who_owns` and `peers` | Build a two-tool MCP server and connect it to your harness |
| 8 | Harness hooks | Scripts a harness runs before or after the agent uses a tool | Pre-edit checks that put warnings into the agent's context | Read your harness's hooks documentation and log every hook event |
| 9 | Tree-sitter | A parser that turns source code into a syntax tree for many languages | Finds functions and signatures to detect breaking changes | Parse a Go file and list its exported functions |

The hard part is not any one block but timing: getting the right fact to the right agent before it acts. That is what the research shows separates tools that help from tools that do not ([Mediratta 2026](https://doi.org/10.48550/arXiv.2611.00314); [Muku 2026](https://doi.org/10.48550/arXiv.2610.07261)).

## Success metrics

The headline metric is how much of the coordination gap Enodia recovers on public benchmarks, compared with the same agents running without it.

| Metric | How it is measured | Target for v1 |
| --- | --- | --- |
| Coordination gap recovered | Task success on CooperBench ([Khatua 2026](https://doi.org/10.48550/arXiv.2601.13295)) and ParallACT ([Mediratta 2026](https://doi.org/10.48550/arXiv.2611.00314)), with and without Enodia | To be set after the first baseline run |
| Merge conflicts per run | Conflicts at final merge, with and without Enodia | Fewer than the no-tool baseline |
| Duplicated work | Share of work that redoes a teammate's task | Fewer than the no-tool baseline |
| Warning timeliness | Share of warnings delivered before the conflicting edit | Most warnings arrive before the edit |
| Overhead | Extra tokens and latency per agent | Small enough that users keep it on |
| Time to first value | Minutes from install to the first warning shown | Under 5 minutes |
| Adoption (after launch) | GitHub stars, weekly active installs, harness adapters requested | Tracked from launch |

## Competitive landscape

Most existing tools are dashboards, session managers or message buses for agents. None found so far combines pre-edit warnings with background merge checks across live branches, which is Enodia's edge.

| Tool | What it does | Gap Enodia fills |
| --- | --- | --- |
| [argus (MunifTanjim)](https://pkg.go.dev/github.com/MunifTanjim/argus) | One view of agents across tmux panes and machines: working, stuck or finished | Shows status only; no conflict detection |
| [ArgusDev](https://github.com/Helmi/argusdev) | Control plane for running multiple agent sessions across projects and worktrees | Manages sessions, not collisions between them |
| [Hecate](https://github.com/hecatehq) | Local AI gateway and console that supervises coding agents | Routing and supervision, not agent-to-agent conflicts |
| [Coral](https://github.com/subgentic/coral/wiki) | Control plane for the coding agents a developer already has | Visibility and access, not merge-level coordination |
| [SYNAPSE CHANNEL](https://dev.to/anulum/ai-coding-agents-are-getting-faster-coordination-is-the-missing-infrastructure-33aj) | Local-first coordination bus for fleets of coding agents | A message bus; research shows messages alone recover little |
| [Marcus](https://github.com/painted-porch/marcus) | Orchestration server where agents coordinate through a shared board | Task board, not code-level conflict detection |
| [Phylax](https://aiweekly.co/alerts/phylax-ships-open-source-guardrail-for-ai-agent-file-access) | Intercepts agents' filesystem operations before they run | Safety guardrail, not coordination between agents |
| grite (research) | Git-native, append-only claim log for agents ([Sarkar 2026](https://doi.org/10.48550/arXiv.2606.19616)) | Tested with scripted agents only; no merge checks or hooks |
| Nerveplane (research) | Daemon that senses worktree changes and plans scopes over MCP ([Muku 2026](https://doi.org/10.48550/arXiv.2610.07261)) | Closest design; scopes are hand-written and it is a research prototype |

As of this document's date, the space is filling quickly, which argues for shipping v1 soon.

## Milestones and roadmap

Each phase ends with a demo that must work before the next phase starts; dates are not set yet.

```mermaid
flowchart LR
    P1["1 · Watch<br/>Branch watcher<br/>Overlap detection<br/>enodia status<br/>2 local agents"]
    P2["2 · Coordinate<br/>Claims in git refs<br/>MCP server<br/>Claude Code hooks<br/>In-context warnings<br/>Subagent mode"]
    P3["3 · Prove<br/>Control arm<br/>Additive merges<br/>Breaking changes<br/>Gate-task benchmarks"]
    P4["4 · Grow<br/>Planner<br/>Opt-in enforcement<br/>More harnesses<br/>Team dashboard"]
    P1 -- "Gate: conflict flagged before merge" --> P2
    P2 -- "Gate: subagents act on warnings" --> P3
    P3 -- "Gate: worktrees with Enodia beat worktrees without" --> P4
```

Phase 1 alone is a launchable demo: two agents, one about to break the other's work, and Enodia flagging it before the merge.

Phase 3 changed after Phase 2's evaluation, which showed fewer overwrites and no add/add conflicts but no better pass rate ([Phase 3 plan](phase-3-plan.md)). Its gate is now the gate demo's own tasks: in worktrees, with Enodia, passing more often than in worktrees without it. Public benchmarks move after that, once the gate's tasks show a pass-rate benefit. Their results, not Phase 3's, are then the launch post and the core of the paper.

## Risks and open questions

**Risks**

| Risk | Why it matters | Mitigation |
| --- | --- | --- |
| Hook support differs by harness | In-context warnings depend on hooks that can add context before an edit | Start with Claude Code; fall back to MCP plus an instruction file elsewhere |
| Agents ignore warnings | Research shows agents often fail to act on what they are told | Make warnings short and specific; block a confirmed conflict once; count edits made after a warning |
| Scaling past a few agents | Every study saw results drop beyond two to four agents | Design for 2 to 5 agents first; measure before promising more |
| Cost of pairwise merge checks | Checks grow with the square of the number of branches | Check only branches whose changed files overlap |
| Harness vendors build it in | A harness could add native coordination | Stay harness-neutral; coordinate across different harnesses |
| Crowded market | Several agent control planes already exist | Lead with pre-edit warnings and benchmark results |

**Open questions**

- [x] Which harnesses' hooks can add context before an edit, and do they fire inside subagents with a subagent ID? Claude Code: only through an earlier tool call such as the Read, and yes ([hooks spike](research/claude-code-hooks.md)).
- [ ] How often should the daemon check, and what latency feels instant to an agent?
- [ ] Function-level or file-level claims in v1?
- [ ] Which languages does tree-sitter support at launch (Go, TypeScript, Python)?
- [ ] Open-source licence for the core (MIT or Apache 2.0)?
- [ ] Are the names `enodia` on GitHub, Homebrew, the Go module path and the domain available?
