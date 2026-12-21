package main

import (
	"strings"
	"testing"
)

// TestPrompt: the prompt names every part and the shared files, launches
// the given subagent type, and says where the others work.
func TestPrompt(t *testing.T) {
	p := Landing.Prompt("general-purpose", false)
	for _, want := range []string{
		"Build the landing page that TASK.md describes",
		"launch four general-purpose subagents at once",
		"one per section: hero, features, pricing and faq.",
		"the other three are working on their sections in this same folder at the same time",
		"src/tokens.css and index.html are shared by all four",
		"Wait for all four to finish.",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	w := Landing.Prompt("part-worker", true)
	if !strings.Contains(w, "launch four part-worker subagents") || !strings.Contains(w, "each in its own git worktree") ||
		strings.Contains(w, "this same folder") {
		t.Errorf("worktree prompt:\n%s", w)
	}
}

// TestTaskFlag: -task picks the task, and an unknown one is a usage error.
func TestTaskFlag(t *testing.T) {
	var out, errOut strings.Builder
	if code := run([]string{"check", "-task", "nope", "testdata/landing"}, &out, &errOut); code != 2 ||
		!strings.Contains(errOut.String(), `unknown task "nope"`) {
		t.Errorf("unknown task: exit %d, %q", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"check", "-task", "landing", "-json", "testdata/landing"}, &out, &errOut); code != 0 ||
		!strings.Contains(out.String(), `"task": "landing"`) {
		t.Errorf("check -task landing -json: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if code := run([]string{"setup", "-task", "landing"}, &out, &errOut); code != 2 {
		t.Errorf("setup with no folder: exit %d", code)
	}
}
