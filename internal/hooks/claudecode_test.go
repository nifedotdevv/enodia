package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
		{"bash-cat.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "Bash", ToolUseID: "toolu_01P1e7fvuu7sHGgrk8RsNDe7",
			SessionID: "cd4faee0-2740-40a6-b47d-7b039b749cba", Cwd: repo, Reads: []string{"notes.txt"}}},
		{"bash-cd-head-grep.json", daemon.CheckEditRequest{
			Harness: "claude-code", Event: "PreToolUse", Tool: "Bash", ToolUseID: "toolu_015EeKvADXzcvDqV2JK9Kn8X",
			SessionID: "cd4faee0-2740-40a6-b47d-7b039b749cba", Cwd: repo, Reads: []string{"src/a.js"}}},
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
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s:\n got  %+v\n want %+v", tt.fixture, got, tt.want)
		}
	}
}

// TestParseClaudeCodeEvent: the payloads of a session whose two subagents
// worked in one folder (recorded with Claude Code 2.1.353) become
// agent_event requests; the launch's prompt, the subagent's last message
// and the file contents are never kept.
func TestParseClaudeCodeEvent(t *testing.T) {
	const repo, session = "/home/user/enodia-spike/repo", "f1b52393-df2c-4c88-a0c4-f134ae46cade"
	const a1 = "a00f06ba2da9374a6"
	tests := []struct {
		fixture string
		want    daemon.AgentEventRequest
	}{
		{"post-write-shared-subagent-1.json", daemon.AgentEventRequest{Harness: "claude-code", Event: "PostToolUse", Tool: "Write",
			ToolUseID: "toolu_01MYi58UZ9cC2wgkJH4ncDtA", SessionID: session, AgentID: a1, AgentType: "general-purpose",
			Cwd: repo, Path: repo + "/src/button.js"}},
		{"post-edit-shared-subagent-1.json", daemon.AgentEventRequest{Harness: "claude-code", Event: "PostToolUse", Tool: "Edit",
			ToolUseID: "toolu_01DEXBhqvXBkgyTku4UnCZfA", SessionID: session, AgentID: a1, AgentType: "general-purpose",
			Cwd: repo, Path: repo + "/notes.txt"}},
		{"post-agent-shared-1.json", daemon.AgentEventRequest{Harness: "claude-code", Event: "PostToolUse", Tool: "Agent",
			ToolUseID: "toolu_018LcHJwBZQv6YiRx1wcCbLj", SessionID: session, Cwd: repo,
			Subagent: a1, SubagentType: "general-purpose", Description: "Create button.js and edit notes"}},
		{"subagent-stop-shared-1.json", daemon.AgentEventRequest{Harness: "claude-code", Event: "SubagentStop",
			SessionID: session, AgentID: a1, AgentType: "general-purpose", Cwd: repo}},
		{"session-end.json", daemon.AgentEventRequest{Harness: "claude-code", Event: "SessionEnd", SessionID: session, Cwd: repo}},
	}
	for _, tt := range tests {
		data, err := os.ReadFile(filepath.Join("testdata", "claude-code", tt.fixture))
		if err != nil {
			t.Fatal(err)
		}
		if !isAgentEvent(tt.want.Event) {
			t.Errorf("%s: %s is not sent as an agent_event", tt.fixture, tt.want.Event)
		}
		got, err := ParseClaudeCodeEvent(data)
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

// TestBashCommandNeverSent: of a Bash call, only the paths it reads go to
// the daemon: never the command or the model's description of it.
func TestBashCommandNeverSent(t *testing.T) {
	for _, fixture := range []string{"bash-cat.json", "bash-cd-head-grep.json"} {
		data, err := os.ReadFile(filepath.Join("testdata", "claude-code", fixture))
		if err != nil {
			t.Fatal(err)
		}
		req, err := ParseClaudeCode(data)
		if err != nil {
			t.Fatal(err)
		}
		sent, _ := json.Marshal(req)
		for _, secret := range []string{"cat notes", "head -n", "grep", "Print contents", "Filter first line", "description", "command"} {
			if strings.Contains(string(sent), secret) {
				t.Errorf("%s: the request carries %q: %s", fixture, secret, sent)
			}
		}
	}
}
