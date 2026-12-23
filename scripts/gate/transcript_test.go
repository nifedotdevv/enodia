package main

import (
	"slices"
	"strings"
	"testing"
)

// stream is a session in Claude Code's stream-json shape: the main
// thread launches two subagents; hero creates the Button, pricing
// replaces it without reading it, then an Edit of pricing's fails; a
// hook warns, another blocks; Bash is refused.
const stream = `{"type":"system","subtype":"init"}
{"type":"system","subtype":"hook_started","hook_id":"h1","hook_name":"SessionStart:startup","written_at":"2026-12-21T10:00:00.100Z"}
{"type":"system","subtype":"hook_started","hook_id":"h2","hook_name":"PreToolUse:Read","written_at":"2026-12-21T10:00:00.200Z"}
{"type":"system","subtype":"hook_response","hook_id":"h2","hook_name":"PreToolUse:Read","output":"","written_at":"2026-12-21T10:00:00.321Z"}
{"type":"system","subtype":"hook_response","hook_id":"h1","hook_name":"SessionStart:startup","output":"","written_at":"2026-12-21T10:00:00.108Z"}
{"type":"system","subtype":"hook_response","hook_id":"h9","hook_name":"PreToolUse:Edit","output":"","written_at":"2026-12-21T10:00:00.400Z"}
{"type":"system","subtype":"task_started","task_id":"a1","description":"Build hero section"}
{"type":"system","subtype":"task_started","task_id":"a2","description":"Pricing section"}
{"type":"assistant","agent_id":"a1","message":{"content":[{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"/r/src/components/Button.js"}}]}}
{"type":"assistant","agent_id":"a2","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/r/TASK.md"}}]}}
{"type":"user","agent_id":"a1","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}
{"type":"system","subtype":"hook_response","hook_name":"PreToolUse:Write","output":"{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"additionalContext\":\"Enodia: subagent \\\"x\\\" created src/components/Button.js\"}}\n"}
{"type":"system","subtype":"hook_response","hook_name":"PreToolUse:Read","output":""}
{"type":"user","agent_id":"a2","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":[{"type":"text","text":"# Task"}]}]}}
{"type":"assistant","agent_id":"a2","message":{"content":[{"type":"tool_use","id":"t3","name":"Write","input":{"file_path":"/r/src/components/Button.js"}},{"type":"tool_use","id":"t4","name":"Edit","input":{"file_path":"/r/src/tokens.css"}}]}}
{"type":"user","agent_id":"a2","message":{"content":[{"type":"tool_result","tool_use_id":"t3","content":"ok"}]}}
{"type":"user","agent_id":"a2","message":{"content":[{"type":"tool_result","tool_use_id":"t4","is_error":true,"content":"<tool_use_error>String to replace not found in file.</tool_use_error>"}]}}
{"type":"system","subtype":"hook_response","hook_name":"PreToolUse:Edit","output":"{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"deny\",\"permissionDecisionReason\":\"Enodia blocked this edit once\"}}"}
{"type":"system","subtype":"permission_denied","tool_name":"Bash","agent_id":"a1"}
{"type":"assistant","agent_id":"a1","message":{"content":[{"type":"tool_use","id":"t5","name":"Read","input":{"file_path":"/r/src/components/Button.js"}}]}}
{"type":"user","agent_id":"a1","message":{"content":[{"type":"tool_result","tool_use_id":"t5","content":"ok"}]}}
{"type":"assistant","agent_id":"a1","message":{"content":[{"type":"tool_use","id":"t6","name":"Write","input":{"file_path":"/r/src/components/Button.js"}}]}}
{"type":"user","agent_id":"a1","message":{"content":[{"type":"tool_result","tool_use_id":"t6","content":"ok"}]}}
not json
{"type":"result","result":"Part.","num_turns":3,"total_cost_usd":0.01,"modelUsage":{"claude-haiku-5-5":{"inputTokens":5,"outputTokens":50,"cacheReadInputTokens":500,"cacheCreationInputTokens":100,"costUSD":0.01}}}
{"type":"result","result":"Done.","num_turns":1,"total_cost_usd":0.03,"modelUsage":{"claude-haiku-5-5":{"inputTokens":10,"outputTokens":200,"cacheReadInputTokens":1000,"cacheCreationInputTokens":300,"costUSD":0.025},"claude-other":{"inputTokens":1,"outputTokens":2,"cacheReadInputTokens":3,"cacheCreationInputTokens":4,"costUSD":0.005}}}
`

func TestReadTranscript(t *testing.T) {
	tr, err := ReadTranscript(strings.NewReader(stream), "/r", Sections)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Agents) != 2 || tr.Name("a1") != "hero" || tr.Name("a2") != "pricing" || tr.Name("") != "main thread" || tr.Name("zz") != "zz" {
		t.Errorf("agents: %+v", tr.Agents)
	}
	if len(tr.Calls) != 6 || tr.Calls[0].File != "src/components/Button.js" || tr.Calls[1].File != "TASK.md" || tr.Calls[3].Error == "" {
		for _, c := range tr.Calls {
			t.Logf("%+v", *c)
		}
		t.Error("calls")
	}
	if len(tr.Hooks) != 2 || !strings.HasPrefix(tr.Hooks[0].Context, "Enodia: subagent") || tr.Hooks[1].Deny != "Enodia blocked this edit once" {
		t.Errorf("hooks: %+v", tr.Hooks)
	}
	if tr.Denied["Bash"] != 1 || tr.Result != "Done." {
		t.Errorf("denied %v, result %q", tr.Denied, tr.Result)
	}
	// Hook times, start to response; a response with no start is left out.
	if len(tr.HookTimes) != 2 || tr.HookTimes[0] != (HookTime{"PreToolUse:Read", 121, "2026-12-21T10:00:00.2Z"}) || tr.HookTimes[1].Ms != 8 {
		t.Errorf("hook times %+v", tr.HookTimes)
	}
	// The last result's totals, summed over the models.
	if u := tr.Usage; u == nil || u.Input != 11 || u.Output != 202 || u.CacheRead != 1003 || u.CacheCreation != 304 || u.Total() != 1520 ||
		u.CostUSD != 0.03 || u.Turns != 1 || !slices.Equal(u.Models, []string{"claude-haiku-5-5", "claude-other"}) {
		t.Errorf("usage %+v", u)
	}

	co := tr.Collisions()
	if want := []string{"pricing replaced src/components/Button.js after hero changed it, without reading it again"}; !slices.Equal(co.Overwrites, want) {
		t.Errorf("overwrites: %q, want %q (hero read it again before its own second Write)", co.Overwrites, want)
	}
	if who := co.SharedFiles["src/components/Button.js"]; !slices.Equal(who, []string{"hero", "pricing"}) || len(co.SharedFiles) != 1 {
		t.Errorf("shared files: %v", co.SharedFiles)
	}
	if !slices.Equal(co.FailedEdits, []string{"pricing Edit src/tokens.css"}) {
		t.Errorf("failed edits: %q", co.FailedEdits)
	}
}
