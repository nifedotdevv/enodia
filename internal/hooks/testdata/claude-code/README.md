Hook payloads Claude Code sent in the hooks research spike
(docs/research/claude-code-hooks.md, "Sample payloads"), with the home
folder replaced. The Write and NotebookEdit payloads are the main-thread
Edit payload with the spike's recorded `tool_input` for those tools.
Tests replace the `/home/user/enodia-spike/repo` prefix with a temp repository.
