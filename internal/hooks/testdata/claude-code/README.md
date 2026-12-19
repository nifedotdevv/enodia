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
