# Research spike: Claude Code hooks (step 2.0)

Phase 2 puts Enodia's warnings into Claude Code through hooks. This spike answers seven questions about hooks, subagents, worktrees and MCP before any of that is built. Each answer starts with yes or no, then gives the evidence: a quote from the official docs, a captured payload, or a measurement.

**Setup.** Claude Code 2.1.346 on Linux (Ubuntu, kernel 7.0, 8 cores, 7.3 GB RAM), run headless (`claude -p`) in scratch repositories outside this one, with project-level settings only (`--setting-sources project,local`). Global settings were not touched. The docs were read on 13 and 14 December 2026 at code.claude.com: hooks reference and guide, subagents, settings, MCP, worktrees, sandboxing, tools and Code Mode. A logging hook (`scripts/spikes/loghook`) saved every hook payload, and a script polled `enodia status --json` every 50 ms to record what Enodia saw. Agent runs used Sonnet 5.5, timing runs Haiku 5.5. In the saved payloads below, the home folder is replaced with `/home/user`.

## Answers at a glance

| # | Question | Short answer |
| --- | --- | --- |
| 1 | Which hook events exist, and which fire for file edits? | 35 events. File edits go through three tools, Edit, Write and NotebookEdit, and `PreToolUse` and `PostToolUse` fire for each with the file's absolute path. MultiEdit no longer exists. Files changed by Bash commands or MCP tools carry no file path. |
| 2 | Do hooks fire inside subagents, and say which one? | **Yes.** Every payload from a subagent carries `agent_id` and `agent_type`; main-thread payloads have neither. Session, transcript, working folder and process are shared, so `agent_id` is the only way to tell parallel subagents apart. |
| 3 | Can `PreToolUse` add context, block, ask? | (a) **Yes, but only after the edit:** the context reaches the model next to the edit's result, once the edit has run. Context attached to the Read before an edit does arrive first. (b) **Yes:** JSON `deny` with a reason, or exit 2 with the reason on stderr. (c) **Yes, in interactive sessions.** In headless runs an `ask` becomes a denial, and the session is told every later approval will be denied too. |
| 4 | Worktree isolation: where, which branch, when cleaned up? Does Enodia see them? | `<repo>/.claude/worktrees/agent-<agent_id>` on branch `worktree-agent-<agent_id>`, from the default branch, locked while the subagent runs. Removed at once if clean, otherwise kept until someone removes it. **Yes**, Enodia lists each one about 0.3 s after it appears and flagged the test conflict 0.6 s after the second edit. |
| 5 | Timeout, and what a trivial Go hook costs | `timeout` per hook, in seconds (fractions work), default 600 s; a timed-out `PreToolUse` hook doesn't block. A trivial Go hook costs 13 ms per call at p50 and 29 to 45 ms at p99. Less than 1 ms of that is the hook's own work; the rest is starting a process. |
| 6 | How a project registers an MCP server; does it work in subagents? | `.mcp.json` at the project root, written by hand or by `claude mcp add --scope project`. Interactive sessions ask before using it; `-p` runs don't. **Yes**, subagents get its tools, worktree subagents included, unless their `tools:` list leaves them out. |
| 7 | The empty files the sandbox creates | Read-only (0444), empty files that bubblewrap creates as mount points at protected paths that don't exist yet. They appear when a sandboxed command starts and go when it ends. **Yes, a reliable rule:** ignore untracked, empty regular files with no write permission. |

The PRD's open question "Which harnesses' hooks can add context before an edit, and do they fire inside subagents with a subagent ID?" is answered for Claude Code: only through an earlier tool call such as the Read, and yes.

## 1. Hook events, and which fire for file edits

**35 events exist.** From the hooks reference's event table: `SessionStart`, `Setup`, `UserPromptSubmit`, `UserPromptExpansion`, `PreSkillShellCommand`, `PreToolUse`, `PermissionRequest`, `PermissionDenied`, `PostToolUse`, `PostToolUseFailure`, `PostToolBatch`, `Notification`, `MessageDisplay`, `SubagentStart`, `SubagentStop`, `TaskCreated`, `TaskCompleted`, `Stop`, `StopFailure`, `Interrupt`, `TeammateIdle`, `InstructionsLoaded`, `ConfigChange`, `CwdChanged`, `DirectoryAdded`, `FileChanged`, `WorktreeCreate`, `WorktreeRemove`, `PreCompact`, `PostCompact`, `PreModelSwitch`, `PostModelSwitch`, `Elicitation`, `ElicitationResult`, `SessionEnd`. The runs captured 11 of them: `PreToolUse` (161 times), `PostToolUse` (149), `PostToolBatch` (36), `UserPromptSubmit` (16), `Stop` (14), `SubagentStart` (11), `SubagentStop` (11), `InstructionsLoaded`, `SessionStart`, `SessionEnd` (8 each) and `PermissionRequest` (2).

**File edits fire `PreToolUse` and `PostToolUse` on three tools: Edit, Write and NotebookEdit.** All three were captured (see [sample payloads](#sample-payloads)). Edit and Write carry `tool_input.file_path`, NotebookEdit carries `tool_input.notebook_path`, always absolute. MultiEdit is gone: it is missing from the tools reference, and the permissions page names it only as a legacy rule ("**`Write`, `NotebookEdit`, or legacy `MultiEdit`**: use `Edit(docs/**)` in place of `Write(docs/**)`"). A hook for all file edits uses the matcher `Edit|Write|NotebookEdit`.

Other ways files change, which these hooks don't see as edits:

- **Bash and PowerShell commands** (`sed -i`, `>`, formatters, `git checkout`): `PreToolUse` fires with tool name `Bash` and only the command string.
- **MCP tools that write files** fire under their own names, `mcp__<server>__<tool>`, with an `mcp_server` field.
- **Code Mode** still runs hooks under each tool's usual name: "write `deny` and `ask` permission rules and `PreToolUse` hooks under the tool's usual name, such as `Bash` or an MCP tool's name".
- **`FileChanged`** fires "when a watched file changes on disk. The `matcher` field specifies which filenames to watch", with no decision control.

So hooks can't be Enodia's only record of changes: the file watcher stays. One more detail from the debug log: Edit writes atomically, through a temp file and a rename (`Writing to temp file: …/h-slow.txt.tmp.865855.81443cd7d333`, then `Renaming …`, then `File … written atomically`). The watcher's debounce already hides the temp file.

## 2. Hooks inside subagents

**Yes, and the payload says which subagent.** The hooks reference: "Hooks from settings files, managed policy settings, and plugins also run inside subagents. When a subagent calls a tool, tool events such as `PreToolUse` and `PostToolUse` fire the same configured hooks as in the main conversation, and the input carries the `agent_id` and `agent_type` common input fields that identify the subagent."

Captured in run B (three background subagents in one folder) and run C (three subagents in worktrees):

- **Each subagent's tool calls carry `agent_id`** (such as `a3ae9d3148873591e`, unique per subagent run) **and `agent_type`** (the agent's name, such as `spike-writer` or `general-purpose`). Calls from the main thread have neither field.
- **Everything else is shared.** All subagents of a session have the same `session_id`, the same `transcript_path` (the main session's), the same `cwd` in a shared folder, and the same parent process for the hook. The hook's environment has no per-agent variable: the `CLAUDE_*` names were `CLAUDE_PROJECT_DIR`, `CLAUDE_CODE_CHILD_NOTES_DIR`, `CLAUDE_CODE_CHILD_SESSION`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_MESSAGING_SOCKET`, `CLAUDE_CODE_MESSAGING_TOKEN`, `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS`, `CLAUDE_EFFORT` and `CLAUDE_PID`, for the main thread and subagents alike.
- **`SubagentStart` and `SubagentStop` bracket each subagent.** `SubagentStop` adds `agent_transcript_path` (`…/<session>/subagents/agent-<agent_id>.jsonl`) and `last_assistant_message`.
- **`PostToolUse` on the Agent tool links the launch to the new subagent:** its `tool_response` has the new `agentId`, the `description` the main thread gave it (such as "Agent 1 edit line 4") and `isAsync: true`. Subagents run in the background by default, at the same time as the main thread.
- **MCP calls can be attributed too.** The `PreToolUse` payload for an MCP tool carries `agent_id` and `tool_use_id`. The MCP server gets the same ID in `_meta["claudecode/toolUseId"]`, but no agent ID. Joining the two on the tool-use ID tells an MCP server which subagent called it.
- **Hooks in a project subagent's own frontmatter don't run in `-p` sessions.** The subagents page: "Until you trust the folder, the subagent still runs, but Claude Code skips its frontmatter hooks … a `-p` session doesn't count as trusted." The spike's two agent files had frontmatter hooks; they never fired, while the settings-file hooks did.

**How Enodia tells parallel subagents apart in one folder:** key every hook event by `(session_id, agent_id)`, using `main` when `agent_id` is missing. The folder, the transcript and the process can't separate them. A readable name comes from `agent_type` at `SubagentStart` and the launch `description`.

Two subagents editing one file (run B): writer 1 and writer 2 edited different lines of `shared/both.txt` 0.4 s apart, and both edits applied. Writer 2's result said: "(note: the file had been modified on disk since you last read it — the edit applied cleanly, but the file contains other changes not in your context. Read it before edits that depend on surrounding content.)" Edit applies only while its `old_string` still matches exactly, so two edits to the same lines can't silently overwrite each other; the second one fails and the model reads again.

## 3. PreToolUse: add context, block, ask

| Goal | Hook output (exit 0 unless shown) | What happened | Runs |
| --- | --- | --- | --- |
| Add context | `{"hookSpecificOutput": {"hookEventName": "PreToolUse", "additionalContext": "…"}}` | The edit ran; the text reached the model next to the edit's result | A, H2 |
| Block, with a reason | `"permissionDecision": "deny"`, `"permissionDecisionReason": "…"` | Tool error `PreToolUse:Edit hook error: <reason>`; file unchanged | A, G, H2 |
| Block, by exit code | exit 2, reason on stderr | Tool error `PreToolUse:Edit hook error: [<the hook's full command line>]: <reason>`; file unchanged | A |
| Ask the user | `"permissionDecision": "ask"`, `"permissionDecisionReason": "…"` | Headless: denied, with a warning about the rest of the session (below) | A, A2 |
| Nothing | no output | The edit ran as usual | all |

The rules, from the hooks reference:

- **Exit codes:** "Success: your hook exits 0. Claude Code applies any JSON output fields your hook printed … Blocking error: your hook exits 2 … Non-blocking error: your hook exits with any other code, or fails in some other way … The action proceeds unless the hook is one whose failure blocks the action". And: "A hook that blocks by exiting 2 routes the same way as `"deny"`: Claude sees the stderr message as the denial reason."
- **Decisions:** "`"allow"` skips the permission prompt … `"deny"` prevents the tool call. `"ask"` prompts the user to confirm. `"defer"` ends the turn so the tool can be resumed later, and requires non-interactive mode". When several hooks disagree, "precedence is `deny` > `defer` > `ask` > `allow`".
- **The reason:** "For `"ask"`, shown to the user in the permission prompt. When Claude Code denies the call in a `-p` run where no one can answer that prompt, Claude reads the reason in the tool result instead. For `"deny"`, shown to Claude."
- **Size:** `additionalContext` and `systemMessage` are "capped at 10,000 characters".
- **After a block:** a blocked edit fired no `PostToolUse` and no `PostToolUseFailure` (both were configured), so a `PostToolUse` on an edit means the edit ran.

**(a) Add context: yes, but it arrives after the edit.** The reference lists where context lands: "`PreToolUse`, `PostToolUse`, `PostToolUseFailure`, and `PostToolBatch`: next to the tool result". In run A the transcript shows the order Edit call, then hook context, then the result "has been updated successfully": the edit had already run. In run H2 a worktree subagent reported it the same way: "After the Edit, a PreToolUse:Edit hook (Enodia, mcp_tool) added this context … The edit went through anyway."

What does reach the model before an edit is context on the Read that comes first. In run G the transcript order was Read call, `hook_additional_context`, Read result, and only then the Edit call. The model wrote: "After the Read, a hook warned that the agent feat-b (worktree `../feat-b`) had uncommitted changes to lines 1-2 of this file … The warning didn't block anything, so I made the edit." (It had been asked to make the edit.) The read isn't guaranteed, though: the tools reference says newer models "can edit an unread file when reading it wouldn't need a permission prompt", and viewing a file with `cat` or `grep` in Bash also counts as reading it. In every run here the models read first.

The docs also advise how to word context: "Write the text as factual statements rather than imperative system instructions … Text framed as out-of-band system commands can trigger Claude's prompt-injection defenses". That matches Enodia's facts-only rule.

**(b) Block with a reason: yes.** JSON `deny` is the better choice: with exit 2 the model also sees the hook's whole command line. Blocking once and allowing the retry works (run G): after the deny, the model wrote "The hook said it warns once per file and would allow a retry, so I retried the identical edit and it succeeded", then told the user the two branches would probably conflict. A subagent told to try once (run H2) stopped and reported the block word for word.

**(c) Ask the user: yes in interactive sessions, but not in headless runs.** With no one to answer (run A, `--permission-prompts none`), the edit was denied and the model got: "Permission for this tool use was denied. It requires approval, and this session has no approval surface … do not retry it: this action, and anything else that requires approval, will be denied the same way for the rest of this session. … What required approval: Enodia: q3-ask.txt is also being changed by agent feat/b (lines 1-2, last change 10:42:05). Edit anyway?" With a host answering through `--permission-prompt-tool` (run A2), the host received the tool name, its input and the tool-use ID, but not the hook's reason; it allowed, and the edit ran. The interactive prompt itself was not tested, because trusting a folder writes to the global `~/.claude.json`; the docs say it shows the reason with a `[settings]` label.

**Never answer `allow`.** It "skips the permission prompt", so Enodia would approve edits the user meant to review.

## 4. Worktree isolation

**Where:** `<repo>/.claude/worktrees/agent-<agent_id>`, where `agent_id` is the same ID the hooks carry. **Branch:** `worktree-agent-<agent_id>`. **Base:** "Subagent worktrees use the same base branch as `--worktree`, so they branch from your repository's default branch unless `worktree.baseRef` is set to `"head"`." The spike repository had no remote, and the branches started at local `main`.

**Cleanup:** Claude Code locks each worktree (`git worktree lock`) while its subagent runs, and when the subagent finishes: "**Changed files, untracked files, or new commits**: the worktree stays until it qualifies for the periodic sweep. **A clean `git status` and no new commits**: Claude Code can remove the worktree right away." The sweep removes worktrees older than `cleanupPeriodDays` (default 30), but "leaves a worktree in place" while it "still holds work: changed or untracked files, or unpushed commits". So a subagent worktree with changes stays until someone removes it. The subagents here didn't commit: their work stayed as uncommitted changes, and the branches stayed at the base commit.

Run C (three subagents with `isolation: worktree`; two change line 4 of `shared.txt` differently, one only reads), in seconds after launch:

| Time | `git worktree list` (polled every 100 ms) | `enodia status` (polled every 50 ms) |
| --- | --- | --- |
| 3.30 | worktree 1 created, locked | |
| 3.60 | | agent 1 listed |
| 4.05 | worktree 2 created, locked | |
| 4.41 | | agent 2 listed |
| 4.82 | worktree 3 (the reader) created, locked | |
| 5.11 | | agent 3 listed |
| 7.23, 7.63 | agents 2 and 1 finish their edits | |
| 7.78, 8.18 | | each agent shows `shared.txt` changed; then an overlap |
| 8.23 | | conflict on `shared.txt` (content) between agents 1 and 2 |
| 9.06 to 9.83 | each worktree unlocked as its subagent ends; the reader's clean worktree removed at 9.61 | |
| 9.89 | | agent 3 gone |
| after | the two edited worktrees stay | the conflict stays listed |

**Enodia sees them: yes.** Each worktree was listed about 0.3 s after it appeared, the conflict came 0.6 s after the second edit, and the removed worktree was dropped 0.3 s later. Enodia names them by branch, `worktree-agent-<agent_id>`, so hook events map straight to them. Hook payloads from these subagents have `cwd` set to the worktree and absolute file paths inside it, while `CLAUDE_PROJECT_DIR` stays the main checkout.

**One problem found.** The worktrees sit inside the main checkout. The docs say: "Add `.claude/worktrees/` to your `.gitignore` so worktree contents don't appear as untracked files in your main checkout." Where that line is missing and the main checkout is itself an agent (on a branch other than the base), Enodia's snapshot (`git add -A` into a temp index) records each nested worktree as an added gitlink. A test showed `A .claude/worktrees/agent-x` among that agent's changes: a change no agent made.

## 5. Hook timeout and cost

**The timeout:** each hook's `timeout` field, "Seconds before canceling". "By default, a `command`, `http`, or `mcp_tool` hook can run for 600 seconds". Fractions work: a hook running `sleep 3` with `"timeout": 0.5` gave `Hooks: PreToolUse:Edit [sh -c sleep 3] timed out after 500ms (678ms)` in the debug log, and the edit went ahead. A timeout fails open: "On `PreToolUse`, a timed-out `command`, `http`, or `mcp_tool` hook doesn't block the tool call, except for hooks whose failure blocks the action" (`"onFailure": "block"`). **One exception:** in Code Mode, "expect a refused tool call when a `PreToolUse` hook doesn't finish", unless the hook sets `"onFailure": "continue"`.

**The cost.** Each timing session had Haiku make 50 edits (changing `value = 0` to `value = 1` in 50 files) with a `PreToolUse` and a `PostToolUse` hook on Edit, so 100 hook calls per session. Claude Code's own timing comes from its debug log (`Hooks: PreToolUse:Edit […] finished with status 0 (12ms)`).

Per hook call, as Claude Code timed it (n = 100 each):

| Hook | p50 | p90 | p99 | max |
| --- | --- | --- | --- | --- |
| Go binary, exec form (`command` + `args`) | 13 ms | 16 ms | 45 ms | 46 ms |
| Same binary, shell form (`sh -c`) | 13 ms | 20 ms | 29 ms | 45 ms |
| The hook's own work, timed inside the process | 0.3 to 0.5 ms | 0.5 to 0.7 ms | 0.8 to 0.9 ms | 2.3 ms |

Whole edit, from tool call to tool result in the stream, with two hooks per edit (n = 50 each):

| Hooks | p50 | p90 | p99 |
| --- | --- | --- | --- |
| None | 41 ms | 49 ms | 85 ms |
| Command, exec form | 77 ms | 100 ms | 123 ms |
| Command, shell form | 66 ms | 105 ms | 155 ms |
| `mcp_tool` (calls a tool on a running MCP server) | 56 ms | 76 ms | 154 ms |

Starting the programs directly, outside Claude Code (n = 300 each): `/bin/true` 1.6 to 3.0 ms at p50 and 4.2 to 5.2 ms at p99; loghook 7.4 to 9.3 ms and 11 to 14 ms; the real `enodia` binary (6.6 MB, running `enodia help`) 5.0 ms and 9.4 ms. For `mcp_tool` hooks, the request reached the server 3.1 ms (p50) after Claude Code logged the call.

So a trivial Go hook adds about 13 ms per call, almost all of it starting a process; an edit with one `PreToolUse` hook gets about 13 to 18 ms slower at p50. The exec and shell forms differ only within noise. `mcp_tool` hooks skip the process start and cost the least. This machine was under memory pressure (1.3 to 1.5 GB available, swap in use, load average about 3.3), so these numbers are on the slow side; p99 still reached 45 ms, close to the PRD's 50 ms budget.

## 6. MCP: registering a server, and subagents

**Three ways, by scope.** From the MCP page:

| Scope | Loads in | Shared with team | Stored in |
| --- | --- | --- | --- |
| Local (the default for `claude mcp add`) | Current project only | No | `~/.claude.json` |
| Project | Current project only | Yes, via version control | `.mcp.json` in project root |
| User | All your projects | No | `~/.claude.json` |

`claude mcp add --scope project enodia-demo -- /usr/local/bin/enodia mcp`, run in a scratch folder, printed `Added stdio MCP server enodia-demo with command: /usr/local/bin/enodia mcp to project config` and wrote `.mcp.json` (`{"mcpServers": {"enodia-demo": {"type": "stdio", "command": "/usr/local/bin/enodia", "args": ["mcp"], "env": {}}}}`); `~/.claude.json` gained no project entry.

**Approval:** "Claude Code prompts for approval in interactive sessions before using project-scoped servers from `.mcp.json` files." "In `claude -p` runs … it loads project-scoped servers without asking." Settings can pre-approve (`enableAllProjectMcpServers`, `enabledMcpjsonServers`), but not from a committed `.claude/settings.json` in an untrusted folder. In run D the server came up as `{"name": "spike", "status": "connected", "source": "project"}` with no prompt.

**Subagents: yes.** "Subagents inherit the built-in tools and MCP tools available in the main conversation", narrowed by a short list of removed tools and by a `tools:` allowlist. In run D the main thread, a general-purpose subagent and a general-purpose subagent in a worktree all called the project server's tool and reached the same server process (pid 851826). Claude Code starts that process once per session, in the project root, even for the worktree subagent. A custom subagent with `tools: Read, Edit, Write, Glob, Grep` didn't get the tool; its `tools:` list must name it. A subagent's frontmatter can also add servers (`mcpServers`).

**MCP tools as hooks work in subagents too** (run H2). An `mcp_tool` hook on Edit fired in a shared-folder subagent and in a worktree subagent, with `${tool_input.file_path}`, `${agent_id}`, `${cwd}` and `${session_id}` filled in. A `deny` it returned blocked the edit, its context was delivered, and it needed no `--allowedTools` entry. One limit: "`SessionStart` at launch … and every `Setup` event fire before the session's MCP servers are available to hooks."

## 7. Sandbox placeholder files

**They are mount points.** On Linux the sandbox runs each command in bubblewrap and hides protected paths by mounting `/dev/null` over them, read-only. The captured bubblewrap arguments (run F) included `--ro-bind /dev/null <worktree>/.bashrc` and the same for 21 more paths. When such a path doesn't exist, bubblewrap first creates an empty file there to mount over, on the real disk, because the worktree itself is mounted writable. The sandbox troubleshooting page: "On Linux and WSL2, while a sandboxed command runs, you can see 0-byte read-only placeholder files at denied paths where no file existed yet".

**Observed (run F, a sandboxed `sleep 6` in a worktree):** 22 empty files, mode 0444, appeared 0.5 to 0.7 s after the Bash call and were gone 6.8 s after it, when the command ended. All were regular files, even names that are usually folders: `.bash_profile`, `.bashrc`, `.gitconfig`, `.gitmodules`, `.idea`, `.mcp.json`, `.profile`, `.ripgreprc`, `.vscode`, `.zprofile`, `.zshrc`, and under `.claude/`: `agents`, `commands`, `hooks`, `launch.json`, `loop.md`, `output-styles`, `routines`, `scheduled_tasks.json`, `settings.local.json`, `skills`, `workflows`. A path that already exists is mounted read-only instead and gets no placeholder; that is why the Phase 1 gate demo also saw `.claude/settings.json`. Enodia showed the agent with 22 changed files for the length of the command, then none. Also seen:

- An empty folder `.claude/.cc-writes` (mode 0700) is created and stays. Git ignores empty folders.
- **`.git/config.lock` in the shared `.git` folder**, empty and read-only, exists for as long as any sandboxed command runs (run F2). Meanwhile `git config` writes fail in every worktree of the repository, for example `git push -u` or `git branch --set-upstream-to` in another agent's session: with that file in place, `git branch --set-upstream-to=main` in another worktree failed with `could not lock config file …/.git/config: File exists`, while reads still worked. Enodia only reads config, so it isn't affected.
- Placeholders can be left behind: "A placeholder can stay behind, such as when you move the session to the background while a sandboxed background command is still running."

**The rule: ignore a path that is untracked (in neither `HEAD` nor the index), a regular file, empty, and without any write permission bit.** It matches the docs' description and every placeholder seen here, and it doesn't depend on a list of names that changes between Claude Code versions (the gate demo's list had the same names plus `.claude/settings.json`). A real file is rarely empty, untracked and read-only all at once, and a wrong guess hides only a file with no content.

**The sandbox doesn't stand between hooks and Enodia's socket.** "Command hooks and local MCP servers run outside the sandbox, with the same access you have." So Enodia needs no sandbox setting. The setting that would allow one socket path, `sandbox.network.allowUnixSockets`, works only on macOS: "Claude Code ignores this list on Linux and WSL2, where the seccomp filter can't inspect socket paths; use `allowAllUnixSockets` there instead."

## What this means for Enodia

### Changes to the plan

1. **"A warning lands before the edit" (the Phase 2 gate, and feature 5's acceptance test) needs a different route.** Context from a `PreToolUse` hook on Edit arrives after the edit has run. Before the edit, context only arrives through an earlier tool call, in practice the Read of that file, which current models usually but not always make. The other way to be certain is to block the first edit. **Your decision for step 2.3:** keep the PRD's "Blocking is opt-in" and deliver at the Read (most warnings arrive before the edit, which the PRD's timeliness metric allows), or make "block once, allow the retry" the default. This document recommends the first, with block-once as an option, and measuring the share of warnings that arrive before the edit.
2. **Hooks never answer `allow` or `ask`.** `allow` would approve edits the user hasn't seen, and `ask` in a headless session denies every later approval in that session.
3. **Subagent mode is driven by hooks, not the watcher.** In one shared folder the watcher sees one worktree, usually the main checkout on the base branch, which isn't even an agent today unless `enodia.includeBaseWorktree` is set. `agent_id` is the only key.
4. **Install into the main checkout's `.claude/settings.local.json`.** It is the one file that reaches every session in every worktree of the repository and every subagent, and it is never committed (details under 2.4).
5. **Worktree subagents are already team mode.** Enodia discovers them now; they only need readable names, and the nested worktrees must stay out of the main checkout's snapshot.
6. **The engine ignores sandbox placeholders** by the rule in section 7 (already on Phase 1's "What Phase 2 needs" list).

### Step 2.1: the fast hook path

- **One subcommand of the same binary**, run in exec form (no shell): `{"type": "command", "command": "/abs/path/to/enodia", "args": ["hook", "claude-code"], "timeout": 1, "onFailure": "continue"}`. Set `onFailure` explicitly so Code Mode fails open too.
- **Read the payload from stdin** and keep only `session_id`, `agent_id`, `agent_type`, `cwd`, `hook_event_name`, `tool_name`, `tool_use_id` and the file path (`file_path` or `notebook_path`).
- **Find the daemon without git:** walk up from `cwd` to `.git`; if it is a file, follow its `gitdir:` line and that folder's `commondir`; hash the shared `.git` folder into the socket path the way the daemon does.
- **One request** (`check_edit`), answered from memory. The hook gives up 200 ms after it starts: on any error or timeout it prints nothing and exits 0.
- **Measure two numbers:** the hook's own time, from start to answer printed (target: p99 under 5 ms), and Claude Code's per-call time from the debug log (target: p99 under 50 ms on a quiet machine). Starting the process dominates the second number, and Enodia can't control it.
- **Plan B if the budget is missed:** `mcp_tool` hooks into Enodia's MCP server. They skip the process start (3 ms transport here), but the server has to be connected and approved, they don't run at `SessionStart`, and every call fails while the server is down.

### Step 2.3: warning delivery

- **Default (warns, never blocks):** one `PreToolUse` hook on `Read|Edit|Write|NotebookEdit`.
  - On a **Read** of a file another agent is changing or conflicts on, add one to three lines of facts as `additionalContext`. They arrive with the file's contents, before the model writes its edit.
  - On an **Edit or Write**, add only what the agent hasn't been told yet: a conflict that appeared after its Read, or a file it never read. It lands right after the edit, while the agent can still change course before committing.
  - **Never repeat** a fact: remember what each `(session_id, agent_id)` has been told, per file.
- **Option: block once.** For a real conflict (merge-tree says so) the agent hasn't been told about, deny the first Edit or Write with the facts as the reason and a note that a retry goes ahead, then allow the retry. Run G showed this works.
- **Format:** JSON on stdout with exit 0, never exit 2 (it shows the command line); facts, not orders; far under the 10,000-character cap. For example: `Enodia: agent feat/payments (worktree ../payments) changed lines 40-52 of api/invoice.go 2 min ago, uncommitted; your branch conflicts with it there.`
- **Optional:** a short list of other agents' active files at `SessionStart` and `SubagentStart`, whose context arrives "before the first prompt", to head off duplicated work.

### Step 2.4: `enodia install claude-code`

- **Where:** the main checkout's `.claude/settings.local.json` (found with `git rev-parse --git-common-dir`; the install command may run git, unlike the hook). The settings page: "In a worktree, it uses the file at the main checkout's root." Run I confirmed it: hooks in that file fired in a session started in a sibling worktree, with `cwd` and `CLAUDE_PROJECT_DIR` set to the worktree. `.claude/settings.json` is the wrong place: it is read from each worktree's own checkout ("Claude Code reads the shared `.claude/settings.json` from the session's primary working directory"), so it would have to be committed, and older branches would lack it. `~/.claude` stays untouched.
- **What:** merge Enodia's entries into the file without disturbing the rest; mark them so `enodia uninstall claude-code` removes exactly those; running it twice changes nothing. Entries: the `PreToolUse` hook from 2.3; for subagent mode, `SubagentStart`, `SubagentStop`, `PostToolUse` on `Agent` (names) and `PostToolUse` on `Edit|Write|NotebookEdit` (confirmed edits). The binary's absolute path, `timeout: 1`, `onFailure: "continue"`.
- **Keep it out of git.** Claude Code ignores the file only when it creates it itself ("Claude Code keeps it out of git when it creates the file; if you create it by hand, add it to `.gitignore` yourself"). If `git check-ignore` says it isn't ignored, add `/.claude/settings.local.json` to `.git/info/exclude` (local to this repository, shared by its worktrees, never committed) and say so.
- **`enodia doctor`** checks that the hooks are in place, the binary path still exists, the file is ignored and the daemon answers.

### Step 2.5: subagent mode

- **An agent is `(session_id, agent_id)`**, and the main thread is `(session_id, main)`. Name it from `agent_type` (`SubagentStart`) and the launch `description` (`PostToolUse` on Agent, which gives `agentId`).
- **Shared folder:** a `PreToolUse` on Edit, Write or NotebookEdit claims `(agent, file)` before the write, and the matching `PostToolUse` confirms it ran. Two live agents of one session on one file are an overlap; warn through the same path as 2.3. Keep the claim after `SubagentStop`, because the subagent's changes stay in the folder, and drop it at `SessionEnd` or when the file is committed.
- **Edits made by Bash** in a shared folder show up in the watcher with no author. Report them as "a subagent of session X", or match them to that session's recent `PreToolUse:Bash` events as a best guess.
- **Worktree subagents** are already team-mode agents named `worktree-agent-<agent_id>`; show their `agent_type` and description instead, and leave nested worktrees under `.claude/worktrees/` out of the main checkout's snapshot.
- **MCP calls** (claims from step 2.2) carry no agent ID; join the hook's `tool_use_id` with the request's `_meta["claudecode/toolUseId"]`.

## Risks and unknowns

- **Process start under memory pressure.** A trivial hook already reached 45 ms at p99 on this machine. Fail-open is built into Claude Code (a timed-out hook doesn't block), but every hook call still costs that time.
- **Paths that fail closed:** Code Mode when a hook doesn't finish without `onFailure: "continue"`, and an `mcp_tool` hook whose answer is too large ("On `PreToolUse`, Claude Code refuses the tool call the hook was checking").
- **Read-time warnings aren't guaranteed to come first:** newer models can edit an unread file, or read it with Bash. Measure it.
- **`.git/config.lock` during sandboxed commands** can break other agents' `git config` writes. Worth an `enodia doctor` note.
- **Not tested:** the interactive `ask` prompt; a Write over a file another subagent changed since the read; whether `agent_id` survives a resumed subagent; agent teams (in-process teammates also carry `agent_id`); plugins as a way to ship the hooks; how local-scope MCP servers are keyed for worktrees.
- **Claude Code changes quickly.** Several behaviors above need a minimum version (for example `onFailure` needs v2.1.295). `enodia doctor` should check the version, and the loghook can re-run these checks after upgrades.

## How the experiments ran

All runs used scratch repositories under `~/enodia-spike` with a project `.claude/settings.json` that runs `scripts/spikes/loghook` in exec form on 20 events (`PreToolUse`, `PostToolUse` and `PostToolUseFailure` with matcher `*`, and 17 other events with no matcher), and a few `if`-filtered `PreToolUse` hooks that answered with a decision. Git config was isolated (an empty `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_NOSYSTEM=1`), and the environment was cleared of `CLAUDE*`, `ANTHROPIC*`, `GIT_*` and agent variables.

| Run | What it did | Answers |
| --- | --- | --- |
| A | Main thread edits files with Edit, Write and NotebookEdit; four files trigger context, deny (JSON), exit 2 and ask | 1, 3 |
| A2 | The ask case with `--permission-prompt-tool` pointing at a test MCP server | 3 |
| B | Three background subagents in one folder, two editing the same file | 2 |
| C | Three subagents with `isolation: worktree`, two making conflicting edits, with Enodia running | 2, 4 |
| D | A project MCP server called by the main thread, a subagent, a worktree subagent and a custom subagent | 6 |
| E | 50 edits each with exec-form, shell-form, `mcp_tool` and no hooks | 5 |
| F, F2 | A sandboxed `sleep 6` in a worktree, watching the worktree and the shared `.git` folder | 7 |
| G | Context on a Read, then block once and allow the retry | 3 |
| H1, H2 | A 0.5 s timeout on a slow hook; `mcp_tool` hooks in two kinds of subagents | 5, 6 |
| I | A session in a sibling worktree, with hooks only in the main checkout's `settings.local.json` | 2.4 |

The test for nested worktrees (section 4) used a throwaway repository and Enodia alone, without Claude Code.

## Sample payloads

Real payloads, with the home folder replaced and long strings cut (`…`).

`PreToolUse` for Edit in the main thread (run A). There is no `agent_id`:

```json
{
  "session_id": "590d90c2-e71c-410a-9b12-569ab80ac354",
  "transcript_path": "/home/user/.claude/projects/-home-user-enodia-spike-repo/590d90c2-e71c-410a-9b12-569ab80ac354.jsonl",
  "cwd": "/home/user/enodia-spike/repo",
  "prompt_id": "d35b4eea-c9e6-482e-9455-ebea6c2e050c",
  "permission_mode": "acceptEdits",
  "effort": {"level": "medium"},
  "model": "claude-sonnet-5-5",
  "context_window": {"context_window_size": 1000000},
  "hook_event_name": "PreToolUse",
  "tool_name": "Edit",
  "tool_input": {
    "file_path": "/home/user/enodia-spike/repo/notes/a.txt",
    "old_string": "alpha",
    "new_string": "alpha edited",
    "replace_all": false
  },
  "tool_use_id": "toolu_01MXmPHejvoUG4pjRUqd3kq3"
}
```

The `tool_input` of Write and NotebookEdit (run A):

```json
{"file_path": "/home/user/enodia-spike/repo/notes/b.txt", "content": "bravo\n"}
{"notebook_path": "/home/user/enodia-spike/repo/notes/n.ipynb", "cell_id": "c1", "new_source": "print(\"edited\")"}
```

`PreToolUse` for Edit inside a background subagent, in the shared folder (run B). The same session, transcript and `cwd` as the main thread, plus `agent_id` and `agent_type`:

```json
{
  "session_id": "c56bd543-eec5-4d50-afbf-32da5486b6a9",
  "transcript_path": "/home/user/.claude/projects/-home-user-enodia-spike-repo/c56bd543-eec5-4d50-afbf-32da5486b6a9.jsonl",
  "cwd": "/home/user/enodia-spike/repo",
  "prompt_id": "a35cb0b7-68e1-4690-9788-d42183f78201",
  "permission_mode": "acceptEdits",
  "agent_id": "a3ae9d3148873591e",
  "agent_type": "spike-writer",
  "effort": {"level": "medium"},
  "model": "claude-sonnet-5-5",
  "context_window": {"context_window_size": 1000000},
  "hook_event_name": "PreToolUse",
  "tool_name": "Edit",
  "tool_input": {
    "file_path": "/home/user/enodia-spike/repo/shared/one.txt",
    "old_string": "one",
    "new_string": "one by writer 1",
    "replace_all": false
  },
  "tool_use_id": "toolu_01LK2pvAD3fCkcQZjjEyWh5T"
}
```

`SubagentStart` and `PreToolUse` for Edit in a worktree subagent (run C; common fields left out of the second). `cwd` is the worktree:

```json
{
  "session_id": "0f88d8cf-d706-4813-a8d0-db5fc8974814",
  "transcript_path": "/home/user/.claude/projects/-home-user-enodia-spike-repo/0f88d8cf-d706-4813-a8d0-db5fc8974814.jsonl",
  "cwd": "/home/user/enodia-spike/repo/.claude/worktrees/agent-afed1de0951a9b0d7",
  "prompt_id": "0efa7e93-ff1c-44f3-a706-85feb8e6eaca",
  "agent_id": "afed1de0951a9b0d7",
  "agent_type": "spike-isolated",
  "hook_event_name": "SubagentStart"
}
{
  "cwd": "/home/user/enodia-spike/repo/.claude/worktrees/agent-a63d0f083f7c624f3",
  "agent_id": "a63d0f083f7c624f3",
  "agent_type": "spike-isolated",
  "hook_event_name": "PreToolUse",
  "tool_name": "Edit",
  "tool_input": {
    "file_path": "/home/user/enodia-spike/repo/.claude/worktrees/agent-a63d0f083f7c624f3/shared.txt",
    "old_string": "line 4",
    "new_string": "line 4 by agent 2",
    "replace_all": false
  },
  "tool_use_id": "toolu_01QPispsLn7gfrwDDGeH1vrm"
}
```

`PostToolUse` for the Agent tool in the main thread (run C; common fields left out). It links the launch to the new `agentId`:

```json
{
  "hook_event_name": "PostToolUse",
  "tool_name": "Agent",
  "tool_input": {
    "description": "Agent 1 edit line 4",
    "prompt": "Use the relative path shared.txt (not an absolute path). Read shared.t…",
    "subagent_type": "spike-isolated"
  },
  "tool_response": {
    "isAsync": true,
    "status": "async_launched",
    "agentId": "afed1de0951a9b0d7",
    "description": "Agent 1 edit line 4",
    "resolvedModel": "claude-sonnet-5-5",
    "prompt": "Use the relative path shared.txt (not an absolute path). Read shared.t…",
    "outputFile": "/tmp/claude-1000/-home-user-enodia-spike-repo/0f88d8cf-d706-4813-a8d0-db5fc8974814/tasks/afed1de0951a9b0d7.output",
    "canReadOutputFile": true,
    "canContinueAgent": false
  },
  "tool_use_id": "toolu_01Ro2r4PmUHUkTcZrzhvNMPx",
  "duration_ms": 254
}
```

`SubagentStop` (run B; common fields left out, `background_tasks` cut to one entry):

```json
{
  "agent_id": "a3ae9d3148873591e",
  "agent_type": "spike-writer",
  "hook_event_name": "SubagentStop",
  "stop_hook_active": false,
  "agent_transcript_path": "/home/user/.claude/projects/-home-user-enodia-spike-repo/c56bd543-eec5-4d50-afbf-32da5486b6a9/subagents/agent-a3ae9d3148873591e.jsonl",
  "last_assistant_message": "I made both edits, and neither one hit an error.\n\n1. `/home/user/enodi…",
  "background_tasks": [
    {"id": "a3ae9d3148873591e", "type": "subagent", "status": "running", "description": "Writer 1 edits", "agent_type": "spike-writer"}
  ],
  "session_crons": []
}
```

`PreToolUse` for an MCP tool inside a subagent (run D; common fields left out), and what the MCP server received for that call:

```json
{
  "agent_id": "a35f220b9cc324283",
  "agent_type": "general-purpose",
  "hook_event_name": "PreToolUse",
  "tool_name": "mcp__spike__ping",
  "tool_input": {"text": "general-purpose subagent"},
  "tool_use_id": "toolu_012Jwn87S1FqBghp2cnXY8BY",
  "mcp_server": {"name": "spike", "source": "project"}
}
{"name": "ping", "arguments": {"text": "general-purpose subagent"}, "_meta": {"claudecode/toolUseId": "toolu_012Jwn87S1FqBghp2cnXY8BY", "progressToken": 3}}
```

What a `--permission-prompt-tool` host received when a hook answered `ask` (run A2). The hook's reason isn't in it:

```json
{"name": "approve", "arguments": {"tool_name": "Edit", "input": {"file_path": "/home/user/enodia-spike/repo/q3-ask.txt", "old_string": "one", "new_string": "one edited", "replace_all": false}, "tool_use_id": "toolu_01U87eszDzDvyRkgQNdW3aeR"}, "_meta": {"claudecode/toolUseId": "toolu_01U87eszDzDvyRkgQNdW3aeR", "progressToken": 2}}
```

The tool results the model saw (run A):

```text
deny (JSON):  PreToolUse:Edit hook error: Enodia: q3-deny.txt is also being changed by agent feat/b (lines 1-2, last change 10:42:05). This edit would conflict with it.
exit 2:       PreToolUse:Edit hook error: [/home/user/enodia-spike/bin/loghook -log /home/user/enodia-spike/logs/hooks-repo.jsonl -tag q3-exit2 -stderr Enodia: q3-exit2.txt is also being changed by agent feat/b (lines 1-2, last change 10:42:05). This edit would conflict with it. -exit 2]: Enodia: q3-exit2.txt is also being changed by agent feat/b (lines 1-2, last change 10:42:05). This edit would conflict with it.
context:      The file /home/user/enodia-spike/repo/q3-context.txt has been updated successfully. (file state is current in your context — no need to Read it back)
              (the hook's text follows as a separate system reminder, "PreToolUse:Edit hook additional context: Enodia: …")
```
