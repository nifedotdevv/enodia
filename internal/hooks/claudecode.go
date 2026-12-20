package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

const (
	// Deadline is how long a hook may take, counted from when its process
	// starts. Past it the hook prints nothing and exits 0.
	Deadline = 200 * time.Millisecond
	// MaxPayload is the most a hook reads from stdin. A Write carries the
	// whole file; a larger payload is dropped (fail open).
	MaxPayload = 16 << 20
)

// HarnessClaudeCode names Claude Code in check_edit requests.
const HarnessClaudeCode = "claude-code"

// claudeCodePayload is the part of a Claude Code hook payload Enodia keeps.
// Every other field, the file's contents included, is skipped.
type claudeCodePayload struct {
	SessionID     string `json:"session_id"`
	AgentID       string `json:"agent_id"`
	AgentType     string `json:"agent_type"`
	Cwd           string `json:"cwd"`
	HookEventName string `json:"hook_event_name"`
	Source        string `json:"source"` // SessionStart: startup, resume, clear or compact
	ToolName      string `json:"tool_name"`
	ToolUseID     string `json:"tool_use_id"`
	ToolInput     struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"` // NotebookEdit
		// Bash: read only to find the files it reads (BashReads); never sent.
		Command string `json:"command"`
		// Agent: the launch's description and the subagent's type.
		Description  string `json:"description"`
		SubagentType string `json:"subagent_type"`
	} `json:"tool_input"`
	ToolResponse struct {
		AgentID     string `json:"agentId"` // PostToolUse on Agent: the subagent launched
		Description string `json:"description"`
	} `json:"tool_response"`
}

// isAgentEvent reports whether Claude Code's event only tells the daemon
// what happened (agent_event) and decides nothing.
func isAgentEvent(event string) bool {
	return event == daemon.EventPostToolUse || event == daemon.EventSubagentStop || event == daemon.EventSessionEnd
}

// ParseClaudeCode reads a Claude Code hook payload into a check_edit
// request, paths as Claude Code sent them.
func ParseClaudeCode(data []byte) (daemon.CheckEditRequest, error) {
	var p claudeCodePayload
	if err := json.Unmarshal(data, &p); err != nil {
		return daemon.CheckEditRequest{}, fmt.Errorf("reading the hook payload: %w", err)
	}
	path := p.ToolInput.FilePath
	if path == "" {
		path = p.ToolInput.NotebookPath
	}
	req := daemon.CheckEditRequest{
		Harness:   HarnessClaudeCode,
		Event:     p.HookEventName,
		Source:    p.Source,
		Tool:      p.ToolName,
		ToolUseID: p.ToolUseID,
		SessionID: p.SessionID,
		AgentID:   p.AgentID,
		AgentType: p.AgentType,
		Cwd:       p.Cwd,
		Path:      path,
	}
	if p.ToolName == "Bash" && p.HookEventName == daemon.EventPreToolUse {
		req.Path = ""
		req.Reads = BashReads(p.ToolInput.Command)
	}
	return req, nil
}

// ParseClaudeCodeEvent reads a Claude Code hook payload into an
// agent_event request, paths as Claude Code sent them.
func ParseClaudeCodeEvent(data []byte) (daemon.AgentEventRequest, error) {
	var p claudeCodePayload
	if err := json.Unmarshal(data, &p); err != nil {
		return daemon.AgentEventRequest{}, fmt.Errorf("reading the hook payload: %w", err)
	}
	path := p.ToolInput.FilePath
	if path == "" {
		path = p.ToolInput.NotebookPath
	}
	req := daemon.AgentEventRequest{
		Harness:   HarnessClaudeCode,
		Event:     p.HookEventName,
		Tool:      p.ToolName,
		ToolUseID: p.ToolUseID,
		SessionID: p.SessionID,
		AgentID:   p.AgentID,
		AgentType: p.AgentType,
		Cwd:       p.Cwd,
		Path:      path,
	}
	if p.ToolName == "Agent" {
		req.Path = ""
		req.Subagent, req.SubagentType = p.ToolResponse.AgentID, p.ToolInput.SubagentType
		req.Description = p.ToolInput.Description
		if req.Description == "" {
			req.Description = p.ToolResponse.Description
		}
		if len(req.Description) > 1024 { // the daemon caps it shorter; never send a prompt-sized one
			req.Description = req.Description[:1024]
		}
	}
	return req, nil
}

// ClaudeCode handles one Claude Code hook call: it reads the payload from
// in, finds the repository's daemon without running git, and asks it one
// check_edit question, or for PostToolUse, SubagentStop and SessionEnd
// tells it one agent_event. It returns what the hook prints: Claude
// Code's JSON for a warning (additionalContext) or a block
// (permissionDecision deny), or nothing (always for an agent_event). The caller enforces ctx's deadline, prints nothing on any
// error, and always exits 0: the hook fails open.
func ClaudeCode(ctx context.Context, in io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(in, MaxPayload+1))
	if err != nil {
		return nil, fmt.Errorf("reading stdin: %w", err)
	}
	if len(data) > MaxPayload {
		return nil, fmt.Errorf("payload over %d bytes", MaxPayload)
	}
	if probe, err := ParseClaudeCode(data); err == nil && isAgentEvent(probe.Event) {
		ev, err := ParseClaudeCodeEvent(data)
		if err != nil {
			return nil, err
		}
		return nil, Tell(ctx, ev)
	}
	req, err := ParseClaudeCode(data)
	if err != nil {
		return nil, err
	}
	ans, err := Ask(ctx, req)
	if err != nil {
		return nil, err
	}
	return Output(req.Event, ans, time.Now()), nil
}

// Ask resolves req's paths, finds the daemon for req.Cwd's repository
// without git, and sends req, all within ctx's deadline.
func Ask(ctx context.Context, req daemon.CheckEditRequest) (daemon.CheckEdit, error) {
	c, cwd, path, err := dial(ctx, req.Cwd, req.Path)
	if err != nil {
		return daemon.CheckEdit{}, err
	}
	defer c.Close()
	req.Cwd, req.Path = cwd, path
	reads := make([]string, 0, len(req.Reads))
	for _, r := range req.Reads {
		if !filepath.IsAbs(r) {
			r = filepath.Join(cwd, r)
		}
		reads = append(reads, daemon.ResolvePath(r))
	}
	req.Reads = reads
	return c.CheckEdit(req)
}

// Tell resolves req's paths, finds the daemon for req.Cwd's repository
// without git, and sends req, all within ctx's deadline.
func Tell(ctx context.Context, req daemon.AgentEventRequest) error {
	c, cwd, path, err := dial(ctx, req.Cwd, req.Path)
	if err != nil {
		return err
	}
	defer c.Close()
	req.Cwd, req.Path = cwd, path
	_, err = c.AgentEvent(req)
	return err
}

// dial resolves the hook's cwd and file path (symlinks resolved), finds
// the daemon for cwd's repository without git, and connects to it within
// ctx's deadline.
func dial(ctx context.Context, cwd, path string) (*daemon.Client, string, string, error) {
	cwd, err := resolveCwd(cwd)
	if err != nil {
		return nil, "", "", err
	}
	if path != "" {
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		path = daemon.ResolvePath(path)
	}
	repo, err := daemon.FindRepoNoGit(cwd)
	if err != nil {
		return nil, "", "", err
	}
	paths, err := daemon.DefaultPaths(repo)
	if err != nil {
		return nil, "", "", err
	}
	// Only a socket in this user's private folder can be the daemon's.
	if err := daemon.CheckPrivateDir(paths.RuntimeDir); err != nil {
		return nil, "", "", err
	}
	timeout := Deadline
	if deadline, ok := ctx.Deadline(); ok {
		timeout = time.Until(deadline)
	}
	if timeout <= 0 {
		return nil, "", "", context.DeadlineExceeded
	}
	c, err := daemon.Dial(paths.Socket, timeout)
	if err != nil {
		return nil, "", "", err
	}
	return c, cwd, path, nil
}

// resolveCwd returns the hook's working folder, absolute and with
// symlinks resolved: the payload's cwd, or the process's own.
func resolveCwd(cwd string) (string, error) {
	if cwd == "" || !filepath.IsAbs(cwd) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		cwd = filepath.Join(wd, cwd)
	}
	r, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", fmt.Errorf("hook cwd: %w", err)
	}
	return r, nil
}
