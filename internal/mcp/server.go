// Package mcp is Enodia's MCP server (enodia mcp): a stdio bridge from
// Claude Code to the daemon's socket. It speaks the small part of MCP it
// needs, newline-delimited JSON-RPC 2.0 with initialize, ping, tools/list
// and tools/call, and offers four tools: claim, who_owns, peers and
// report_done. Every answer is the daemon's structured facts as JSON;
// no agent's free text ever goes into one.
//
// The server holds no state about agents. It sends each call's tool use
// ID (_meta["claudecode/toolUseId"]) with its own folder, and the daemon
// joins the ID with what the PreToolUse hook recorded to tell which
// session's agent is calling.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

const (
	// maxMessage bounds one message from the client.
	maxMessage = 4 << 20
	// DialTimeout bounds reaching the daemon: with none running, a tool
	// fails at once (the socket is missing or refuses).
	DialTimeout = time.Second
	// maxPaths caps one claim call.
	maxPaths = 100
	// latestProtocol is answered to a client asking for a version this
	// server does not know.
	latestProtocol = "2025-06-18"
)

// protocols are the MCP versions this server answers with as asked.
var protocols = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// Server answers one MCP client.
type Server struct {
	Version string // Enodia's version, in serverInfo
	Cwd     string // the server's folder, symlinks resolved: the caller when the hook did not record the call
	// Dial connects to the daemon of Cwd's repository.
	Dial func(cwd string, timeout time.Duration) (*daemon.Client, error)
}

// JSON-RPC error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve reads requests from in and writes answers to out, one per line,
// until in ends or ctx is done.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	r := bufio.NewReaderSize(in, 64<<10)
	w := bufio.NewWriter(out)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := readLine(r)
		if len(bytes.TrimSpace(line)) > 0 {
			if resp := s.handle(ctx, line); resp != nil {
				data, merr := json.Marshal(resp)
				if merr != nil {
					return merr
				}
				w.Write(data)
				w.WriteByte('\n')
				if ferr := w.Flush(); ferr != nil {
					return ferr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// readLine reads one line; a line over maxMessage is read to its end and
// returned as invalid JSON, so it gets a parse error.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) <= maxMessage {
			line = append(line, chunk...)
		} else {
			line = []byte("\x00too long")
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, err
	}
}

// handle answers one message; nil for a notification.
func (s *Server) handle(ctx context.Context, line []byte) *response {
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		return &response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeParse, "parse error"}}
	}
	if len(m.ID) == 0 || string(m.ID) == "null" {
		return nil // a notification (initialized, cancelled): nothing to answer
	}
	resp := &response{JSONRPC: "2.0", ID: m.ID}
	if m.JSONRPC != "2.0" || m.Method == "" {
		resp.Error = &rpcError{codeInvalidRequest, "invalid request"}
		return resp
	}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(m.Params, &p)
		version := latestProtocol
		if slices.Contains(protocols, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "enodia", "version": s.Version},
			"instructions": "Enodia coordinates parallel agents in this git repository. Before starting work on files, " +
				"call who_owns or peers to see who else is changing them; claim the files you will own, and call " +
				"report_done when you finish. Answers are facts from Enodia's daemon.",
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Meta      struct {
				ToolUseID string `json:"claudecode/toolUseId"`
			} `json:"_meta"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			resp.Error = &rpcError{codeInvalidParams, "invalid params"}
			return resp
		}
		if !slices.ContainsFunc(tools, func(t tool) bool { return t.Name == p.Name }) {
			resp.Error = &rpcError{codeInvalidParams, fmt.Sprintf("unknown tool %q", p.Name)}
			return resp
		}
		resp.Result = s.call(p.Name, p.Arguments, p.Meta.ToolUseID)
	default:
		resp.Error = &rpcError{codeMethodNotFound, fmt.Sprintf("method %q not found", m.Method)}
	}
	return resp
}
