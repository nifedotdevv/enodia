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
		{"read-main-thread.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "Read", ToolUseID: "toolu_01Avjm5QgH3Bdjxdbt6F83qv",
			SessionID: "590d90c2-e71c-410a-9b12-569ab80ac354", Cwd: repo, Path: repo + "/notes/a.txt"}},
		{"session-start-startup.json", daemon.CheckEditRequest{Harness: "claude-code", Event: "SessionStart", Source: "startup",
			SessionID: "be953a12-4366-45db-acea-2362bb83f49d", Cwd: repo}},
		{"session-start-resume.json", daemon.CheckEditRequest{Harness: "claude-code", Event: "SessionStart", Source: "resume",
			SessionID: "be953a12-4366-45db-acea-2362bb83f49d", Cwd: repo}},
		{"session-start-compact.json", daemon.CheckEditRequest{Harness: "claude-code", Event: "SessionStart", Source: "compact",
			SessionID: "be953a12-4366-45db-acea-2362bb83f49d", Cwd: repo}},
		{"session-start-clear.json", daemon.CheckEditRequest{Harness: "claude-code", Event: "SessionStart", Source: "clear",
			SessionID: "a4293424-a8d1-4a14-a9da-e896f83bbf63", Cwd: repo}},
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
