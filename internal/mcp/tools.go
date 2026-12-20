package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var readOnly = map[string]any{"readOnlyHint": true, "openWorldHint": false}

// tools are the four tools, in tools/list.
var tools = []tool{
	{
		Name:  "claim",
		Title: "Claim files",
		Description: "Claim files you are going to own, so other agents are told; or release your claims with release: true. " +
			"Claims inform other agents and never block an edit. Paths are absolute or relative to your folder. " +
			"Answers, per path: claimed, already (yours), taken (with the holder, and claimed_by when a subagent sharing your folder made the claim), released, not_claimed, while_change or outside.",
		InputSchema: object(map[string]any{
			"paths":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "maxItems": maxPaths},
			"release": map[string]any{"type": "boolean", "description": "release your explicit claims on the paths instead"},
		}, "paths"),
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	},
	{
		Name:        "who_owns",
		Title:       "Who owns a file",
		Description: "A file's claim (who holds it, which kind, since when), every agent changing it, and its merge conflicts.",
		InputSchema: object(map[string]any{
			"path": map[string]any{"type": "string", "description": "absolute, or relative to your folder"},
		}, "path"),
		Annotations: readOnly,
	},
	{
		Name:  "peers",
		Title: "Other agents",
		Description: "Every other agent working in this repository: its branch or session, the files it changed, created " +
			"and claimed, its last change, and whether it reported done.",
		InputSchema: object(map[string]any{}),
		Annotations: readOnly,
	},
	{
		Name:  "report_done",
		Title: "Report done",
		Description: "Say you have finished: releases the explicit claims you made and marks you done in enodia status, " +
			"until you claim or edit again.",
		InputSchema: object(map[string]any{}),
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	},
}

// result is a tools/call result.
type result struct {
	Content           []content `json:"content"`
	StructuredContent any       `json:"structuredContent,omitempty"`
	IsError           bool      `json:"isError,omitempty"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// failure is a tool error, in Enodia's own words.
func failure(format string, a ...any) result {
	return result{Content: []content{{Type: "text", Text: "Enodia: " + fmt.Sprintf(format, a...)}}, IsError: true}
}

// facts is a tool's answer: the daemon's structured facts, as JSON both
// in the text (which the model reads) and as structured content.
func facts(v any) result {
	data, err := json.Marshal(v)
	if err != nil {
		return failure("could not encode the answer")
	}
	return result{Content: []content{{Type: "text", Text: string(data)}}, StructuredContent: v}
}

// call runs one tool against the daemon.
func (s *Server) call(name string, args json.RawMessage, toolUseID string) result {
	if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
		args = json.RawMessage("{}")
	}
	var in struct {
		Paths   []string `json:"paths"`
		Release bool     `json:"release"`
		Path    string   `json:"path"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return failure("invalid arguments for %s: %v", name, err)
	}
	switch {
	case name == "claim" && (len(in.Paths) == 0 || len(in.Paths) > maxPaths):
		return failure("claim needs 1 to %d paths", maxPaths)
	case name == "who_owns" && in.Path == "":
		return failure("who_owns needs a path")
	}

	c, err := s.Dial(s.Cwd, DialTimeout)
	if err != nil {
		return failure("the daemon is not running for this repository (start it with enodia up)")
	}
	defer c.Close()
	var ans any
	switch name {
	case "claim":
		ans, err = c.Claim(daemon.ClaimRequest{Cwd: s.Cwd, Paths: in.Paths, Release: in.Release, ToolUseID: toolUseID})
	case "who_owns":
		ans, err = c.WhoOwns(daemon.WhoOwnsRequest{Cwd: s.Cwd, Path: in.Path, ToolUseID: toolUseID})
	case "peers":
		ans, err = c.Peers(daemon.PeersRequest{Cwd: s.Cwd, ToolUseID: toolUseID})
	case "report_done":
		ans, err = c.ReportDone(daemon.ReportDoneRequest{Cwd: s.Cwd, ToolUseID: toolUseID})
	}
	var de *daemon.Error
	switch {
	case errors.As(err, &de) && de.Code == daemon.CodeNotAgent:
		return failure("this folder is in no agent's worktree, so there is no agent to %s for", name)
	case err != nil:
		return failure("the daemon did not answer %s", name)
	}
	return facts(ans)
}

// DialFrom connects to the daemon of cwd's repository, found as the hook
// finds it (no git), after checking its socket folder is this user's
// private folder.
func DialFrom(cwd string, timeout time.Duration) (*daemon.Client, error) {
	repo, err := daemon.FindRepoNoGit(cwd)
	if err != nil {
		return nil, err
	}
	paths, err := daemon.DefaultPaths(repo)
	if err != nil {
		return nil, err
	}
	if err := daemon.CheckPrivateDir(paths.RuntimeDir); err != nil {
		return nil, err
	}
	return daemon.Dial(paths.Socket, timeout)
}

// WorkingDir is the process's folder with symlinks resolved.
func WorkingDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(wd)
}
