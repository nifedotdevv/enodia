package main

import (
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

func TestCompare(t *testing.T) {
	zero := 0
	with := Summary{
		Run: RunInfo{Enodia: true, Seconds: 61, DaemonRSSKB: 14336}, Subagents: 4, Calls: 40,
		Check:    Check("testdata/landing"),
		Counters: &daemon.Counters{Warnings: 7, Blocks: 0, EditsAfterWarning: 1}, Messages: 7, Conflicts: &zero,
		Hooks:    &daemon.HookStats{Calls: 30, P50Ms: 0.1, P99Ms: 0.4},
		Warnings: []Warning{{ThenChanged: []string{"src/tokens.css"}, ReadFirst: []string{"src/tokens.css"}}},
		MCP:      map[string]int{"claim": 4, "report_done": 4},
	}
	without := Summary{Run: RunInfo{Seconds: 58}, Subagents: 4, Calls: 38, Check: Check(page(t, map[string]string{"src/sections/faq.js": "export default function faq() {}\nfunction Button() {}\n"})),
		Collisions: Collisions{SharedFiles: map[string][]string{"src/tokens.css": {"hero", "faq"}}, Overwrites: []string{"faq replaced src/tokens.css"}}}
	var b strings.Builder
	Compare(&b, with, without)
	for _, want := range []string{
		"| What | With Enodia | Without Enodia |",
		"| Warnings sent | 7 (7 reached the session as hook context) | — |",
		"| Warned files the agent then changed, and read first | 1 changed, 1 read first | — |",
		"| Files changed by more than one subagent | 0 | 1: `src/tokens.css` (hero, faq) |",
		"| Writes that replaced a sibling's change unread | 0 | 1: faq replaced src/tokens.css |",
		"| Exactly one shared Button | yes: 1 defined, 0 other button files, 0 sections without it, 0 with their own | **no**: 2 defined,",
		"| End state passes every check | **yes** | **no**: 2 files define a Button component",
		"| Enodia MCP tool calls | 2: claim 4; report_done 4 | — |",
		"| Daemon memory at the end | 14.0 MB | — |",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("table lacks %q:\n%s", want, b.String())
		}
	}
}

// TestCompareGoTask: a Go task's table has the build row and none of the
// landing page's.
func TestCompareGoTask(t *testing.T) {
	with := Summary{Run: RunInfo{Task: "registry", Enodia: true}, Check: Result{Task: "registry", Pass: true, Build: &BuildResult{Build: true, Vet: true}},
		Counters: &daemon.Counters{}, Conflicts: new(int)}
	without := Summary{Run: RunInfo{Task: "registry"}, Check: Result{Task: "registry", Build: &BuildResult{Vet: true}, Failures: []string{"go build ./... fails: x"}}}
	var b strings.Builder
	Compare(&b, with, without)
	if !strings.Contains(b.String(), "| go build and go vet | build yes, vet yes | build **no**, vet yes |") ||
		!strings.Contains(b.String(), "| End state passes every check | **yes** | **no**: go build ./... fails: x |") ||
		strings.Contains(b.String(), "Exactly one shared Button") {
		t.Errorf("table:\n%s", b.String())
	}
}
