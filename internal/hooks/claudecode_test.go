package hooks

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

// TestParseClaudeCode reads the payloads Claude Code sent in the hooks
// spike.
func TestParseClaudeCode(t *testing.T) {
	const repo = "/home/user/enodia-spike/repo"
	tests := []struct {
		fixture string
		want    daemon.CheckEditRequest
	}{
		{"edit-main-thread.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "Edit", ToolUseID: "toolu_01MXmPHejvoUG4pjRUqd3kq3",
			SessionID: "590d90c2-e71c-410a-9b12-569ab80ac354", Cwd: repo, Path: repo + "/notes/a.txt"}},
		{"write-main-thread.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "Write", ToolUseID: "toolu_01MXmPHejvoUG4pjRUqd3kq3",
			SessionID: "590d90c2-e71c-410a-9b12-569ab80ac354", Cwd: repo, Path: repo + "/notes/b.txt"}},
		{"notebookedit-main-thread.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "NotebookEdit", ToolUseID: "toolu_01MXmPHejvoUG4pjRUqd3kq3",
			SessionID: "590d90c2-e71c-410a-9b12-569ab80ac354", Cwd: repo, Path: repo + "/notes/n.ipynb"}},
		{"edit-shared-folder-subagent.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "Edit", ToolUseID: "toolu_01LK2pvAD3fCkcQZjjEyWh5T",
			SessionID: "c56bd543-eec5-4d50-afbf-32da5486b6a9", AgentID: "a3ae9d3148873591e", AgentType: "spike-writer",
			Cwd: repo, Path: repo + "/shared/one.txt"}},
		{"edit-worktree-subagent.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "Edit", ToolUseID: "toolu_01QPispsLn7gfrwDDGeH1vrm",
			SessionID: "0f88d8cf-d706-4813-a8d0-db5fc8974814", AgentID: "a63d0f083f7c624f3", AgentType: "spike-isolated",
			Cwd:  repo + "/.claude/worktrees/agent-a63d0f083f7c624f3",
			Path: repo + "/.claude/worktrees/agent-a63d0f083f7c624f3/shared.txt"}},
		{"subagent-start.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "SubagentStart",
			SessionID: "0f88d8cf-d706-4813-a8d0-db5fc8974814", AgentID: "afed1de0951a9b0d7", AgentType: "spike-isolated",
			Cwd: repo + "/.claude/worktrees/agent-afed1de0951a9b0d7"}},
	}
	for _, tt := range tests {
		data, err := os.ReadFile(filepath.Join("testdata", "claude-code", tt.fixture))
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseClaudeCode(data)
		if err != nil {
			t.Errorf("%s: %v", tt.fixture, err)
			continue
		}
		if got != tt.want {
			t.Errorf("%s:\n got  %+v\n want %+v", tt.fixture, got, tt.want)
		}
	}
}

func TestParseClaudeCodeMalformed(t *testing.T) {
	for _, in := range []string{
		"", "not json", "[]", `{"cwd": 5}`, `{"tool_input": "x"}`, `{"tool_input": {"file_path": ["a"]}}`, `{"cwd": "/r"`,
	} {
		if req, err := ParseClaudeCode([]byte(in)); err == nil {
			t.Errorf("ParseClaudeCode(%q) = %+v, want an error", in, req)
		}
	}
	// Unknown fields and tools without a file are fine.
	req, err := ParseClaudeCode([]byte(`{"cwd":"/r","tool_name":"Bash","tool_input":{"command":"ls"},"new_field":{"x":1}}`))
	if err != nil || req.Cwd != "/r" || req.Tool != "Bash" || req.Path != "" {
		t.Errorf("Bash payload: %+v, %v", req, err)
	}
}

// TestResolvePath: symlinks resolve as far as the path exists, so a Write
// of a new file in a new folder still maps into the real worktree.
func TestResolvePath(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		filepath.Join(link, "sub"):                      filepath.Join(real, "sub"),
		filepath.Join(link, "sub", "new.go"):            filepath.Join(real, "sub", "new.go"),
		filepath.Join(link, "newdir", "deeper", "a.go"): filepath.Join(real, "newdir", "deeper", "a.go"),
		filepath.Join(link, "sub", "..", "x.go"):        filepath.Join(real, "x.go"),
		filepath.Join(root, "nowhere", "a.go"):          filepath.Join(root, "nowhere", "a.go"),
	}
	for in, want := range tests {
		if got := resolvePath(in); got != want {
			t.Errorf("resolvePath(%s) = %s, want %s", in, got, want)
		}
	}
}
