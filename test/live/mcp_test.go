//go:build live

package live

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gittest"
)

// mcpUse is one call of an Enodia MCP tool in the session, with the
// result Claude Code gave the model.
type mcpUse struct {
	tool, result string
	subagent     bool // made inside a subagent
	isError      bool
}

// mcpUses pairs each mcp__enodia__* tool_use in a stream-json session
// with its tool_result.
func mcpUses(lines []string) []mcpUse {
	type block struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		ToolUseID string          `json:"tool_use_id"`
		Content   json.RawMessage `json:"content"`
		IsError   bool            `json:"is_error"`
	}
	var msg struct {
		Type    string  `json:"type"`
		Parent  *string `json:"parent_tool_use_id"`
		Message struct {
			Content []block `json:"content"`
		} `json:"message"`
	}
	names, inSub := map[string]string{}, map[string]bool{}
	var uses []mcpUse
	for _, line := range lines {
		msg.Parent, msg.Message.Content = nil, nil
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		for _, b := range msg.Message.Content {
			switch {
			case b.Type == "tool_use" && strings.HasPrefix(b.Name, daemon.MCPToolPrefix):
				names[b.ID], inSub[b.ID] = strings.TrimPrefix(b.Name, daemon.MCPToolPrefix), msg.Parent != nil
			case b.Type == "tool_result" && names[b.ToolUseID] != "":
				text := string(b.Content)
				var s string
				var parts []struct{ Text string }
				if json.Unmarshal(b.Content, &s) == nil {
					text = s
				} else if json.Unmarshal(b.Content, &parts) == nil && len(parts) > 0 {
					text = parts[0].Text
				}
				uses = append(uses, mcpUse{tool: names[b.ToolUseID], result: text, subagent: inSub[b.ToolUseID], isError: b.IsError})
			}
		}
	}
	return uses
}

// TestMCPTools: after `enodia install claude-code` (which writes the
// untracked .mcp.json) and `enodia up`, one headless session in a
// worktree that is an agent uses all four tools, and so does a subagent
// it launches. Every tool result, read from Claude Code's own stream, is
// a JSON object of Enodia's facts; the subagent's calls are attributed to
// it, not to the main thread.
func TestMCPTools(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "calc.go", shared)
	r.Commit(r.Dir, "base")
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	r.Write(b, "calc.go", calcB) // feat/b is changing calc.go
	a = realDir(t, a)
	l := newLive(t, r, r.Dir)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		st := l.status()
		if st.Ready && len(st.Agents) == 2 && st.Agents[1].ChangedFiles == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("feat/b's change never showed")
		}
	}

	var mu sync.Mutex
	subDone, sawSubRow := false, ""
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(150 * time.Millisecond):
			}
			for _, ag := range l.status().Agents {
				if ag.Subagent != "" && ag.Done != nil {
					mu.Lock()
					subDone, sawSubRow = true, ag.Name
					mu.Unlock()
				}
			}
		}
	}()
	res, lines := l.claudeStream(a, 5*time.Minute,
		"Use Enodia's MCP tools, in this order, and quote every tool result word for word.\n"+
			"1. Call mcp__enodia__peers.\n"+
			"2. Call mcp__enodia__claim with paths [\"notes.txt\"].\n"+
			"3. Launch ONE general-purpose subagent (Agent tool) and wait for it. Its task: call mcp__enodia__who_owns with "+
			"path \"notes.txt\", then mcp__enodia__claim with paths [\"sub.txt\"], then mcp__enodia__peers, then "+
			"mcp__enodia__report_done, and quote each result word for word.\n"+
			"4. Call mcp__enodia__who_owns with path \"calc.go\", then mcp__enodia__report_done.\n"+
			"Do not use any other tool. Do not change any file.",
		"Agent", "mcp__enodia__claim", "mcp__enodia__who_owns", "mcp__enodia__peers", "mcp__enodia__report_done")
	close(stop)
	<-done
	if !strings.Contains(res, `"released"`) {
		t.Logf("the session's reply does not quote report_done (the stream above has every result)")
	}

	uses := mcpUses(lines)
	count := map[string]int{}
	for _, u := range uses {
		who := "main"
		if u.subagent {
			who = "subagent"
		}
		t.Logf("%s %s -> %s", who, u.tool, u.result)
		count[who+" "+u.tool]++
		var obj map[string]any
		switch {
		case u.isError:
			t.Errorf("%s %s failed: %s", who, u.tool, u.result)
		case json.Unmarshal([]byte(u.result), &obj) != nil:
			t.Errorf("%s %s: the result is not a JSON object of facts: %s", who, u.tool, u.result)
		case strings.Contains(u.result, `"description"`) || strings.Contains(u.result, `"prompt"`):
			t.Errorf("%s %s: the result carries free text: %s", who, u.tool, u.result)
		}
		if u.subagent {
			if (u.tool == "claim" && !strings.Contains(u.result, `"by":{`)) ||
				(u.tool == "report_done" && !strings.Contains(u.result, `"subagent":"a`)) ||
				((u.tool == "who_owns" || u.tool == "peers") && !strings.Contains(u.result, `"caller":{"id":"session:`)) {
				t.Errorf("the subagent's %s is not attributed to it: %s", u.tool, u.result)
			}
		}
	}
	for _, want := range []string{"main peers", "main claim", "main who_owns", "main report_done",
		"subagent who_owns", "subagent claim", "subagent peers", "subagent report_done"} {
		if count[want] == 0 {
			t.Errorf("no %s call in the session (calls: %v)", want, count)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !subDone {
		t.Errorf("status never showed the subagent done")
	} else {
		t.Logf("status showed %s done", sawSubRow)
	}
	st := l.status()
	if ag := findRow(st, "feat/a"); ag == nil || ag.Done == nil {
		t.Errorf("feat/a (the main thread's worktree) is not done after its report_done: %+v", ag)
	}
	for _, c := range st.Claims {
		if c.Kind == daemon.ClaimExplicit {
			t.Errorf("an explicit claim is left after both reported done: %+v", c)
		}
	}
}

func findRow(st daemon.Status, name string) *daemon.AgentStatus {
	for i := range st.Agents {
		if st.Agents[i].Name == name {
			return &st.Agents[i]
		}
	}
	return nil
}
