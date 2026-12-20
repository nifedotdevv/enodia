package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gittest"
)

// client is a scripted MCP client: it writes requests to a running
// server, one per line, and reads its answers.
type client struct {
	t   *testing.T
	in  io.WriteCloser
	out *json.Decoder
	id  int
}

func newClient(t *testing.T, s *Server) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), inR, outW); outW.Close() }()
	t.Cleanup(func() {
		inW.Close()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return &client{t: t, in: inW, out: json.NewDecoder(outR)}
}

type answer struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func (c *client) send(line string) answer {
	c.t.Helper()
	if _, err := io.WriteString(c.in, line+"\n"); err != nil {
		c.t.Fatal(err)
	}
	var a answer
	if err := c.out.Decode(&a); err != nil {
		c.t.Fatal(err)
	}
	return a
}

func (c *client) request(method string, params any) answer {
	c.t.Helper()
	c.id++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	a := c.send(string(data))
	if a.ID != c.id {
		c.t.Fatalf("%s: answer id %d, want %d", method, a.ID, c.id)
	}
	return a
}

type callResult struct {
	Content []struct {
		Type, Text string
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

// call runs a tool with a tool use ID and decodes its structured content
// into v; it returns the result.
func (c *client) call(name string, args any, toolUseID string, v any) callResult {
	c.t.Helper()
	params := map[string]any{"name": name, "arguments": args}
	if toolUseID != "" {
		params["_meta"] = map[string]any{"claudecode/toolUseId": toolUseID, "progressToken": 1}
	}
	a := c.request("tools/call", params)
	if a.Error != nil {
		c.t.Fatalf("%s: JSON-RPC error %+v", name, a.Error)
	}
	var r callResult
	if err := json.Unmarshal(a.Result, &r); err != nil {
		c.t.Fatal(err)
	}
	if len(r.Content) != 1 || r.Content[0].Type != "text" {
		c.t.Fatalf("%s: content %+v", name, r.Content)
	}
	if v != nil && !r.IsError {
		// The text the model reads is the same facts as the structured content.
		if err := json.Unmarshal([]byte(r.Content[0].Text), v); err != nil {
			c.t.Fatalf("%s: text is not JSON: %v\n%s", name, err, r.Content[0].Text)
		}
		if !bytes.Equal(bytes.TrimSpace(r.StructuredContent), []byte(r.Content[0].Text)) {
			c.t.Errorf("%s: text and structured content differ:\n%s\n%s", name, r.Content[0].Text, r.StructuredContent)
		}
	}
	return r
}

// startDaemon runs a daemon for r with private paths until the test ends.
func startDaemon(t *testing.T, r *gittest.Repo) daemon.Paths {
	t.Helper()
	dir, err := os.MkdirTemp("", "em-") // short: socket paths have a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	paths := daemon.Paths{RuntimeDir: filepath.Join(dir, "run"), Socket: filepath.Join(dir, "run", "d.sock"),
		Lock: filepath.Join(dir, "run", "d.lock"), StateDir: filepath.Join(dir, "state"), Log: filepath.Join(dir, "state", "log")}
	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, daemon.Options{Dir: r.Dir, Git: r.Git(), Paths: &paths, Version: "test", Log: io.Discard,
			Ready: func(daemon.Ping) { close(ready) }})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("daemon: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("daemon not ready")
	}
	t.Cleanup(func() { cancel(); <-done })
	return paths
}

func dialer(paths daemon.Paths) func(string, time.Duration) (*daemon.Client, error) {
	return func(_ string, timeout time.Duration) (*daemon.Client, error) {
		return daemon.Dial(paths.Socket, timeout)
	}
}

func resolve(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestServer: the handshake, the four tools, and a call of each against a
// temp repository's daemon, from the server's own folder (a worktree
// agent's) and from a subagent the hook recorded.
func TestServer(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "calc.go", "package calc\n")
	r.Commit(r.Dir, "base")
	a := resolve(t, r.AddWorktree("agent-a", "feat/a"))
	b := resolve(t, r.AddWorktree("agent-b", "feat/b"))
	r.Write(b, "calc.go", "package calc // B\n")
	paths := startDaemon(t, r)
	dc, err := daemon.Dial(paths.Socket, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer dc.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := dc.Status()
		if err == nil && st.Ready && len(st.Agents) == 2 && st.Agents[1].ChangedFiles == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon never saw feat/b's change: %+v", st)
		}
	}

	c := newClient(t, &Server{Version: "test", Cwd: a, Dial: dialer(paths)})
	init := c.request("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "0"}})
	var ir struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct{ Name string } `json:"serverInfo"`
	}
	if err := json.Unmarshal(init.Result, &ir); err != nil || ir.ProtocolVersion != "2025-06-18" || ir.Capabilities.Tools == nil || ir.ServerInfo.Name != "enodia" {
		t.Fatalf("initialize: %s, %v", init.Result, err)
	}
	if _, err := io.WriteString(c.in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if p := c.request("ping", nil); p.Error != nil || string(p.Result) != "{}" {
		t.Errorf("ping: %+v", p)
	}
	var tl struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	json.Unmarshal(c.request("tools/list", map[string]any{}).Result, &tl)
	var names []string
	for _, tool := range tl.Tools {
		names = append(names, tool.Name)
		if tool.InputSchema["type"] != "object" {
			t.Errorf("%s: input schema %v", tool.Name, tool.InputSchema)
		}
	}
	if strings.Join(names, " ") != "claim who_owns peers report_done" {
		t.Errorf("tools = %v", names)
	}

	// From the server's folder, feat/a's worktree: feat/a calls.
	var cl daemon.Claim
	if res := c.call("claim", map[string]any{"paths": []string{"calc.go", "new.go"}}, "", &cl); res.IsError ||
		cl.Agent.Name != "feat/a" || cl.Results[0].Result != daemon.ClaimTaken || cl.Results[1].Result != daemon.ClaimClaimed {
		t.Errorf("claim: %+v %+v; want calc.go taken by feat/b's first change, new.go claimed", res, cl)
	}
	var wo daemon.WhoOwns
	if res := c.call("who_owns", map[string]any{"path": "calc.go"}, "", &wo); res.IsError || wo.Claim == nil ||
		wo.Claim.Agent.Name != "feat/b" || len(wo.Changes) != 1 || wo.Changes[0].Agent.Name != "feat/b" || wo.Caller.Name != "feat/a" {
		t.Errorf("who_owns calc.go: %+v", wo)
	}
	var ps daemon.Peers
	if res := c.call("peers", map[string]any{}, "", &ps); res.IsError || len(ps.Peers) != 1 || ps.Peers[0].Agent.Name != "feat/b" ||
		ps.Peers[0].Worktree != "../agent-b" || strings.Join(ps.Peers[0].Changed, ",") != "calc.go" || strings.Join(ps.Peers[0].Claims, ",") != "calc.go" {
		t.Errorf("peers: %+v", ps)
	}
	var rd daemon.ReportDone
	if res := c.call("report_done", nil, "", &rd); res.IsError || rd.Agent.Name != "feat/a" || strings.Join(rd.Released, ",") != "new.go" {
		t.Errorf("report_done: %+v", rd)
	}

	// A subagent in feat/b's folder, recorded by its PreToolUse hook: the
	// call is its own, though the server runs in feat/a's folder.
	if _, err := dc.CheckEdit(daemon.CheckEditRequest{Harness: "claude-code", Event: daemon.EventPreToolUse, Tool: "mcp__enodia__claim",
		ToolUseID: "toolu_sub", SessionID: "s", AgentID: "a1b2c3d4e5", AgentType: "Explore", Cwd: b}); err != nil {
		t.Fatal(err)
	}
	if res := c.call("claim", map[string]any{"paths": []string{"b-only.go"}}, "toolu_sub", &cl); res.IsError ||
		cl.Agent.Name != "feat/b" || cl.By == nil || cl.By.Name != "Explore #d4e5" || cl.Results[0].File != "b-only.go" {
		t.Errorf("the subagent's claim: %+v", cl)
	}

	// Bad calls: an unknown tool is a JSON-RPC error; bad arguments are a
	// tool error; an unknown method and broken JSON get their codes.
	if a := c.request("tools/call", map[string]any{"name": "nope"}); a.Error == nil || a.Error.Code != codeInvalidParams {
		t.Errorf("unknown tool: %+v", a)
	}
	if res := c.call("claim", map[string]any{"paths": []string{}}, "", nil); !res.IsError {
		t.Errorf("claim with no paths: %+v", res)
	}
	if res := c.call("who_owns", map[string]any{"path": "x", "extra": 1}, "", nil); !res.IsError {
		t.Errorf("who_owns with an unknown argument: %+v", res)
	}
	if a := c.request("resources/list", nil); a.Error == nil || a.Error.Code != codeMethodNotFound {
		t.Errorf("unknown method: %+v", a)
	}
	if a := c.send("{not json"); a.Error == nil || a.Error.Code != codeParse {
		t.Errorf("broken JSON: %+v", a)
	}
}

// TestServerNoDaemon: with no daemon, the handshake and tools/list work
// and every tool fails at once, with Enodia's own message.
func TestServerNoDaemon(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "a", "a\n")
	r.Commit(r.Dir, "base")
	run, err := os.MkdirTemp("", "em-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(run)
	c := newClient(t, &Server{Version: "test", Cwd: r.Dir, Dial: dialer(daemon.Paths{Socket: filepath.Join(run, "none.sock")})})
	if a := c.request("initialize", map[string]any{"protocolVersion": "1999-01-01"}); a.Error != nil || !strings.Contains(string(a.Result), latestProtocol) {
		t.Errorf("initialize with an unknown version: %+v", a)
	}
	for _, tc := range []struct {
		name string
		args any
	}{{"claim", map[string]any{"paths": []string{"a"}}}, {"who_owns", map[string]any{"path": "a"}}, {"peers", nil}, {"report_done", nil}} {
		start := time.Now()
		res := c.call(tc.name, tc.args, "", nil)
		if took := time.Since(start); !res.IsError || took > 200*time.Millisecond ||
			res.Content[0].Text != "Enodia: the daemon is not running for this repository (start it with enodia up)" {
			t.Errorf("%s with no daemon: %+v in %s", tc.name, res, took)
		}
	}
}
