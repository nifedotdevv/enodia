package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// MCPFile is Claude Code's project MCP file. Claude Code reads it from a
// session's checkout, walking up, so the main checkout's covers subagent
// worktrees nested under .claude/worktrees/, but a linked worktree reads
// only its own (Claude Code 2.1.353; see the plan, step 2.6). Unlike
// settings.local.json it is meant to be committed, so install writes it
// only where it is untracked, and keeps it out of git.
const MCPFile = ".mcp.json"

// MCPServerName is Enodia's server in .mcp.json: its tools are
// mcp__enodia__<tool> in Claude Code.
const MCPServerName = "enodia"

// MCPArgs are the arguments the server runs the binary with.
var MCPArgs = []string{"mcp"}

// mcpEntry is the server entry install writes.
func mcpEntry(exe string) obj {
	return obj{{"type", "stdio"}, {"command", exe}, {"args", []any{MCPArgs[0]}}}
}

// MCPState is what a .mcp.json holds of Enodia's server.
type MCPState struct {
	Found   bool   // an "enodia" server running a binary named enodia with args ["mcp"]
	Command string // its command
	Current bool   // exactly what install writes for the binary given
	Other   bool   // an "enodia" server that is not Enodia's
}

// FindMCP reads a .mcp.json for Enodia's server.
func FindMCP(data []byte, exe string) (MCPState, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return MCPState{}, nil
	}
	root, _, err := parseSettings(data)
	if err != nil {
		return MCPState{}, err
	}
	si := root.member("mcpServers")
	if si < 0 {
		return MCPState{}, nil
	}
	servers := root.kids[si]
	if servers.kind != '{' {
		return MCPState{}, errors.New(`"mcpServers" is not an object`)
	}
	ei := servers.member(MCPServerName)
	if ei < 0 {
		return MCPState{}, nil
	}
	n := servers.kids[ei]
	var v struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Args    []any  `json:"args"`
	}
	if err := json.Unmarshal(data[n.start:n.end], &v); err != nil || len(v.Args) != 1 || v.Args[0] != MCPArgs[0] ||
		!isEnodiaBinary(v.Command, exe) {
		return MCPState{Other: true}, nil
	}
	// Keys someone added (env, say) stay: only the binary makes it current.
	cur := v.Command == exe && (v.Type == "stdio" || v.Type == "")
	return MCPState{Found: true, Command: v.Command, Current: cur}, nil
}

// isEnodiaBinary reports whether command runs exe or a binary named enodia.
func isEnodiaBinary(command, exe string) bool {
	return IsEnodiaHook("command", command, HookArgs, exe)
}

// InstallMCP returns the .mcp.json with Enodia's server, running exe,
// added; empty data is a new file. A file holding exactly that comes back
// unchanged; an Enodia server for another binary is replaced. A server
// named enodia that is not Enodia's is refused.
func InstallMCP(data []byte, exe string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte(render(obj{{"mcpServers", obj{{MCPServerName, mcpEntry(exe)}}}}, 0, defaultStyle) + "\n"), nil
	}
	state, err := FindMCP(data, exe)
	switch {
	case err != nil:
		return nil, err
	case state.Other:
		return nil, fmt.Errorf("it already has an MCP server named %q that is not Enodia's", MCPServerName)
	case state.Current:
		return data, nil
	case state.Found:
		if data, _, err = UninstallMCP(data, exe); err != nil {
			return nil, err
		}
	}
	root, st, err := parseSettings(data)
	if err != nil {
		return nil, err
	}
	si := root.member("mcpServers")
	if si < 0 {
		return st.apply(data, st.insertMember(data, root, 0, "mcpServers", obj{{MCPServerName, mcpEntry(exe)}})), nil
	}
	return st.apply(data, st.insertMember(data, root.kids[si], 1, MCPServerName, mcpEntry(exe))), nil
}

// UninstallMCP returns the .mcp.json without Enodia's server, and whether
// it held one. An "mcpServers" object it emptied goes too, so install
// then uninstall gives back the same bytes; a file that held nothing
// else comes back as "{}" (see IsEmptyObject).
func UninstallMCP(data []byte, exe string) ([]byte, bool, error) {
	state, err := FindMCP(data, exe)
	if err != nil || !state.Found {
		return data, false, err
	}
	root, st, err := parseSettings(data)
	if err != nil {
		return nil, false, err
	}
	si := root.member("mcpServers")
	servers := root.kids[si]
	if len(servers.kids) == 1 {
		return st.apply(data, removeChild(root, si)), true, nil
	}
	return st.apply(data, removeChild(servers, servers.member(MCPServerName))), true, nil
}
