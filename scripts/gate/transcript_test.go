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
{"type":"result","result":"Done."}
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
