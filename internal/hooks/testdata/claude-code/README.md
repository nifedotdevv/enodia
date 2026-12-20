Hook payloads Claude Code sent in the hooks research spike
(docs/research/claude-code-hooks.md, "Sample payloads"), with the home
folder replaced. The Write and NotebookEdit payloads are the main-thread
Edit payload with the spike's recorded `tool_input` for those tools.
Tests replace the `/home/user/enodia-spike/repo` prefix with a temp repository.

`read-main-thread.json` is the Read from the same spike run. The
`session-start-*.json` payloads (one per `source`: startup, resume,
compact, clear) come from a check made for step 2.3: a headless Claude
Code session in a temp repository, with only project-level settings
(`--setting-sources project,local`) whose hooks logged their payloads,
then resumed with `/compact` and `/clear`. Its temp folder is replaced
by the same `/home/user/enodia-spike/repo` prefix.

`bash-cat.json` and `bash-cd-head-grep.json` are the `PreToolUse`
payloads of two Bash calls (`cat notes.txt`, and `cd src && head -n 1
a.js | grep export`) from a check made for step 2.8 with Claude Code
2.1.353: a headless Haiku session in a temp repository, project-level
settings only, whose `PreToolUse` hook on Bash logged its payloads. The
second command was refused by the permission rules after the hook ran:
the hook sees a Bash call before Claude Code decides whether it runs.
