package hooks

import (
	"context"
	"encoding/json"
	"errors"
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
	ToolName      string `json:"tool_name"`
	ToolUseID     string `json:"tool_use_id"`
	ToolInput     struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"` // NotebookEdit
	} `json:"tool_input"`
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
	return daemon.CheckEditRequest{
		Harness:   HarnessClaudeCode,
		Event:     p.HookEventName,
		Tool:      p.ToolName,
		ToolUseID: p.ToolUseID,
		SessionID: p.SessionID,
		AgentID:   p.AgentID,
		AgentType: p.AgentType,
		Cwd:       p.Cwd,
		Path:      path,
	}, nil
}

// ClaudeCode handles one Claude Code hook call: it reads the payload from
// in, finds the repository's daemon without running git, and asks it one
// check_edit question. It returns what the hook prints: nothing yet (what
// to say is step 2.3). The caller enforces ctx's deadline, prints nothing
// on any error, and always exits 0: the hook fails open.
func ClaudeCode(ctx context.Context, in io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(in, MaxPayload+1))
	if err != nil {
		return nil, fmt.Errorf("reading stdin: %w", err)
	}
	if len(data) > MaxPayload {
		return nil, fmt.Errorf("payload over %d bytes", MaxPayload)
	}
	req, err := ParseClaudeCode(data)
	if err != nil {
		return nil, err
	}
	if _, err := Ask(ctx, req); err != nil {
		return nil, err
	}
	return nil, nil
}

// Ask resolves req's paths, finds the daemon for req.Cwd's repository
// without git, and sends req, all within ctx's deadline.
func Ask(ctx context.Context, req daemon.CheckEditRequest) (daemon.CheckEdit, error) {
	cwd, err := resolveCwd(req.Cwd)
	if err != nil {
		return daemon.CheckEdit{}, err
	}
	req.Cwd = cwd
	if req.Path != "" {
		if !filepath.IsAbs(req.Path) {
			req.Path = filepath.Join(cwd, req.Path)
		}
		req.Path = resolvePath(req.Path)
	}
	repo, err := daemon.FindRepoNoGit(cwd)
	if err != nil {
		return daemon.CheckEdit{}, err
	}
	paths, err := daemon.DefaultPaths(repo)
	if err != nil {
		return daemon.CheckEdit{}, err
	}
	// Only a socket in this user's private folder can be the daemon's.
	if err := daemon.CheckPrivateDir(paths.RuntimeDir); err != nil {
		return daemon.CheckEdit{}, err
	}
	timeout := Deadline
	if deadline, ok := ctx.Deadline(); ok {
		timeout = time.Until(deadline)
	}
	if timeout <= 0 {
		return daemon.CheckEdit{}, context.DeadlineExceeded
	}
	c, err := daemon.Dial(paths.Socket, timeout)
	if err != nil {
		return daemon.CheckEdit{}, err
	}
	defer c.Close()
	return c.CheckEdit(req)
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

// resolvePath resolves symlinks in path as far as it exists: a Write may
// create the file, or even its folder.
func resolvePath(path string) string {
	path = filepath.Clean(path)
	var rest []string
	for dir := path; ; dir = filepath.Dir(dir) {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				r = filepath.Join(r, rest[i])
			}
			return r
		} else if !errors.Is(err, os.ErrNotExist) {
			return path
		}
		if filepath.Dir(dir) == dir {
			return path
		}
		rest = append(rest, filepath.Base(dir))
	}
}
