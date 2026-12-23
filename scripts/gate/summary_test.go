package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const daemonLog = `2026/12/20 12:33:06 enodia: watching /r (base main, enodia.enforce once), pid 1, socket /s
12:33:41 updated site: 2 changed | overlaps: none | conflicts: none
2026/12/20 12:33:44 enodia: hook: s1/a2 (agent "site") PreToolUse Write "src/components/Button.js": created "general-purpose #2536" A "src/components/Button.js": current -> warn (enforce once)
2026/12/20 12:33:45 enodia: hook: s1/a1 (agent "site") PreToolUse Read "src/components/Button.js": created "x #1" A "src/components/Button.js": current; changing "y \"2\"" M "src/tokens.css": current -> warn (enforce once)
2026/12/20 12:33:46 enodia: hook: s1/a1 (agent "site") SubagentStart -> nothing (enforce once)
2026/12/20 12:33:47 enodia: hook: s1/a2 (agent "site") PreToolUse Edit "src/tokens.css": conflict "feat/b" content "src/tokens.css": stale -> nothing (enforce once)
`

func TestParseWarnings(t *testing.T) {
	ws := parseWarnings(strings.NewReader(daemonLog))
	if len(ws) != 2 {
		t.Fatalf("warnings: %+v", ws)
	}
	if w := ws[0]; w.Agent != "a2" || w.Event != "PreToolUse" || w.Tool != "Write" || w.File != "src/components/Button.js" ||
		w.Decision != "warn" || !slices.Equal(w.Files, []string{"src/components/Button.js"}) {
		t.Errorf("first: %+v", w)
	}
	if w := ws[1]; w.Tool != "Read" || !slices.Equal(w.Files, []string{"src/components/Button.js", "src/tokens.css"}) {
		t.Errorf("second: %+v", w)
	}

	// Joined with the transcript: pricing (a2) was warned at its Write of
	// Button.js, which it went on to make without reading it; hero (a1)
	// was warned at its Read of Button.js, then changed it.
	tr, _ := ReadTranscript(strings.NewReader(stream), "/r", Sections)
	follow(ws, tr)
	if ws[0].Agent != "pricing" || len(ws[0].ThenChanged) != 0 {
		t.Errorf("pricing: %+v (the warned Write is the change itself, not a later one)", ws[0])
	}
	if ws[1].Agent != "hero" || !slices.Equal(ws[1].ThenChanged, []string{"src/components/Button.js"}) || !slices.Equal(ws[1].ReadFirst, ws[1].ThenChanged) {
		t.Errorf("hero: %+v", ws[1])
	}
}

// TestSummarize: a run folder named by a relative path (as on the
// command line) still matches the transcript's absolute paths.
func TestSummarize(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("run.json", `{"enodia":true,"seconds":12}`)
	write("check.json", `{"pass":true}`)
	write("transcript.jsonl", strings.ReplaceAll(stream, `"/r/`, `"`+repo+`/`))
	write("status-final.json", `{"daemon":{"counters":{"warnings":2}},"conflicts":[]}`)
	write("daemon.log", daemonLog)
	wd, _ := os.Getwd()
	rel, err := filepath.Rel(wd, dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Summarize(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Collisions.SharedFiles["src/components/Button.js"]; !ok || len(s.Warnings) != 2 ||
		!slices.Equal(s.Warnings[1].ThenChanged, []string{"src/components/Button.js"}) {
		t.Errorf("summary: shared %v, warnings %+v", s.Collisions.SharedFiles, s.Warnings)
	}
	if s.Counters == nil || s.Counters.Warnings != 2 || s.Conflicts == nil || *s.Conflicts != 0 || s.Messages != 2 || s.Denies != 1 {
		t.Errorf("summary: counters %+v, conflicts %v, messages %d, denies %d", s.Counters, s.Conflicts, s.Messages, s.Denies)
	}
	reads := 0
	for _, c := range tr(t).Calls {
		if c.Tool == "Read" {
			reads++
		}
	}
	if o := s.Overhead; o == nil || o.ToolCalls != s.Calls || o.Reads != reads || reads == 0 || o.WarningsDelivered != s.Messages-s.Denies || o.WallSeconds != 12 {
		t.Errorf("overhead %+v, want %d calls, %d reads, %d warnings, 12 s", o, s.Calls, reads, s.Messages-s.Denies)
	}
	if _, err := os.Stat(filepath.Join(dir, "summary.json")); err != nil {
		t.Error(err)
	}
}

// tr is the test stream's transcript.
func tr(t *testing.T) *Transcript {
	t.Helper()
	tr, err := ReadTranscript(strings.NewReader(stream), "/r", Sections)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}
