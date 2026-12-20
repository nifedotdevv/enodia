package daemon

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// mcpHook is the PreToolUse the hook sends for one of Enodia's MCP tools.
func mcpHook(t *testing.T, d *testDaemon, session, sub, tool, toolUse, dir string) {
	t.Helper()
	if ans := hookCall(t, d, session, sub, MCPToolPrefix+tool, toolUse, dir, ""); ans.Decision != "" {
		t.Fatalf("PreToolUse %s: %+v, want nothing decided", tool, ans)
	}
}

// TestMCPCallsAttributed: the MCP server runs in the main checkout (here
// on the base branch, no agent), and its requests carry only the tool use
// ID. A call the hook recorded is the subagent's: its claims are held by
// the folder's agent but made by it, who_owns names it, report_done
// releases only its own claims and marks it done, and peers leaves it
// out. A call the hook never saw is the server folder's, which is no
// agent's.
func TestMCPCallsAttributed(t *testing.T) {
	r := daemonRepo(t)
	dir := realPath(t, r.AddWorktree("shared", "feat/shared"))
	other := realPath(t, r.AddWorktree("other", "feat/other"))
	server := realPath(t, r.Dir)
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })
	c := d.client()
	defer c.Close()
	const s, a1, a2 = "sess", "a00f06ba2da9374a6", "af9cd429d4e31b938"
	first := "general-purpose #74a6"

	if _, err := c.Claim(ClaimRequest{Cwd: server, Paths: []string{filepath.Join(dir, "x.go")}, ToolUseID: "toolu_unknown"}); !isCode(err, CodeNotAgent) {
		t.Errorf("a call the hook never saw, from the main checkout: %v, want not_agent", err)
	}

	mcpHook(t, d, s, a1, "claim", "toolu_1", dir)
	cl, err := c.Claim(ClaimRequest{Cwd: server, Paths: []string{"x.go", "y.go"}, ToolUseID: "toolu_1"})
	if err != nil || cl.Agent.Name != "feat/shared" || cl.By == nil || cl.By.Name != first ||
		cl.Results[0].Result != ClaimClaimed || cl.Results[0].File != "x.go" {
		t.Fatalf("the first subagent claims x.go and y.go (relative to its folder): %+v, %v", cl, err)
	}
	mcpHook(t, d, s, a2, "claim", "toolu_2", dir)
	if cl, err = c.Claim(ClaimRequest{Cwd: server, Paths: []string{"z.go"}, ToolUseID: "toolu_2"}); err != nil || cl.By.Subagent != a2 {
		t.Fatalf("the second subagent claims z.go: %+v, %v", cl, err)
	}

	mcpHook(t, d, s, a2, "who_owns", "toolu_3", dir)
	wo, err := c.WhoOwns(WhoOwnsRequest{Cwd: server, Path: "x.go", ToolUseID: "toolu_3"})
	if err != nil || wo.Caller == nil || wo.Caller.Subagent != a2 || wo.File != "x.go" || wo.Claim == nil ||
		wo.Claim.Kind != ClaimExplicit || wo.Claim.Agent.Name != "feat/shared" || wo.ClaimedBy == nil || wo.ClaimedBy.Name != first {
		t.Errorf("the second asks who owns x.go: %+v, %v", wo, err)
	}

	mcpHook(t, d, s, a1, "report_done", "toolu_4", dir)
	rd, err := c.ReportDone(ReportDoneRequest{Cwd: server, ToolUseID: "toolu_4"})
	if err != nil || rd.Agent.Name != first || !slices.Equal(rd.Released, []string{"x.go", "y.go"}) {
		t.Fatalf("the first reports done: %+v, %v; want x.go and y.go released, not z.go", rd, err)
	}
	st := d.waitStatus(time.Second, "status", func(Status) bool { return true })
	if f := findAgent(st, first); f == nil || f.Done == nil {
		t.Errorf("the first is not done in status: %+v", f)
	}
	if len(st.Claims) != 1 || st.Claims[0].File != "z.go" {
		t.Errorf("claims after the first is done: %+v, want z.go only", st.Claims)
	}

	r.Write(other, "o.go", "package o\n")
	d.waitStatus(5*time.Second, "feat/other's change", func(st Status) bool {
		a := findAgent(st, "feat/other")
		return a != nil && a.ChangedFiles == 1
	})
	mcpHook(t, d, s, a2, "peers", "toolu_5", dir)
	ps, err := c.Peers(PeersRequest{Cwd: server, ToolUseID: "toolu_5"})
	if err != nil || ps.Caller == nil || ps.Caller.Subagent != a2 {
		t.Fatalf("peers from the second: %+v, %v", ps, err)
	}
	byName := map[string]Peer{}
	for _, p := range ps.Peers {
		byName[p.Agent.Name] = p
	}
	if _, ok := byName["general-purpose #b938"]; ok {
		t.Errorf("peers lists the caller itself: %+v", ps.Peers)
	}
	if p, ok := byName[first]; !ok || p.Done == nil || p.Worktree != "" {
		t.Errorf("peers: the first = %+v, want it done, in the caller's folder", p)
	}
	if p, ok := byName["feat/other"]; !ok || !slices.Equal(p.Created, []string{"o.go"}) || p.Worktree != "../other" || p.Branch != "feat/other" {
		t.Errorf("peers: feat/other = %+v", p)
	}
	if p, ok := byName["feat/shared"]; !ok || !slices.Equal(p.Claims, []string{"z.go"}) {
		t.Errorf("peers: the shared folder's agent = %+v, want its claim on z.go", p)
	}

	// The main thread of a session in a worktree is that worktree's agent:
	// report_done releases all its explicit claims.
	mcpHook(t, d, "s2", "", "claim", "toolu_6", other)
	if _, err := c.Claim(ClaimRequest{Cwd: server, Paths: []string{"o.go"}, ToolUseID: "toolu_6"}); err != nil {
		t.Fatal(err)
	}
	mcpHook(t, d, "s2", "", "report_done", "toolu_7", other)
	if rd, err = c.ReportDone(ReportDoneRequest{Cwd: server, ToolUseID: "toolu_7"}); err != nil || rd.Agent.Name != "feat/other" ||
		!slices.Equal(rd.Released, []string{"o.go"}) {
		t.Errorf("feat/other's main thread reports done: %+v, %v", rd, err)
	}
	st = d.waitStatus(time.Second, "status", func(Status) bool { return true })
	if f := findAgent(st, "feat/other"); f == nil || f.Done == nil {
		t.Errorf("feat/other is not done in status: %+v", f)
	}
}

func isCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// TestSiblingClaims: two subagents share a folder, so their claims are
// held by its agent. A claim one made is taken to the other, naming who
// made it, never "already" its own, and the other cannot release it; the
// maker still can. The main thread acts for the folder's agent, as the
// CLI does, and may release it.
func TestSiblingClaims(t *testing.T) {
	r := daemonRepo(t)
	dir := realPath(t, r.AddWorktree("shared", "feat/shared"))
	d := startDaemon(t, r, testPaths(t), nil)
	d.waitStatus(5*time.Second, "ready", func(st Status) bool { return st.Ready })
	c := d.client()
	defer c.Close()
	const s, hero, pricing = "sess", "a00000000000b0b1", "a00000000000c0c2"
	call := func(sub, tool, toolUse string, release bool, paths ...string) Claim {
		t.Helper()
		mcpHook(t, d, s, sub, tool, toolUse, dir)
		cl, err := c.Claim(ClaimRequest{Cwd: dir, Paths: paths, Release: release, ToolUseID: toolUse})
		if err != nil {
			t.Fatal(err)
		}
		return cl
	}

	if cl := call(hero, "claim", "t1", false, "Button.js"); cl.Results[0].Result != ClaimClaimed {
		t.Fatalf("hero claims Button.js: %+v", cl)
	}
	cl := call(pricing, "claim", "t2", false, "Button.js", "pricing.js")
	if r := cl.Results[0]; r.Result != ClaimTaken || r.ClaimedBy == nil || r.ClaimedBy.Subagent != hero ||
		r.Claim == nil || r.Claim.Agent.Name != "feat/shared" {
		t.Errorf("pricing claims Button.js: %+v, want taken, claimed by hero", r)
	}
	if r := cl.Results[1]; r.Result != ClaimClaimed || r.ClaimedBy != nil {
		t.Errorf("pricing claims pricing.js: %+v", r)
	}
	if r := call(pricing, "claim", "t3", true, "Button.js").Results[0]; r.Result != ClaimTaken || r.ClaimedBy == nil {
		t.Errorf("pricing releases hero's Button.js: %+v, want taken", r)
	}
	if r := call(hero, "claim", "t4", false, "Button.js").Results[0]; r.Result != ClaimAlready {
		t.Errorf("hero claims Button.js again: %+v, want already", r)
	}
	mcpHook(t, d, s, "", "claim", "t5", dir) // the main thread
	if cl, err := c.Claim(ClaimRequest{Cwd: dir, Paths: []string{"pricing.js"}, Release: true, ToolUseID: "t5"}); err != nil ||
		cl.Results[0].Result != ClaimReleased {
		t.Errorf("the main thread releases pricing's claim: %+v, %v", cl, err)
	}
	if r := call(hero, "claim", "t6", true, "Button.js").Results[0]; r.Result != ClaimReleased {
		t.Errorf("hero releases Button.js: %+v", r)
	}
	if r := call(pricing, "claim", "t7", false, "Button.js").Results[0]; r.Result != ClaimClaimed {
		t.Errorf("pricing claims Button.js once hero released it: %+v", r)
	}
}
