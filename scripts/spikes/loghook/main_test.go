package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogsAndStaysQuiet(t *testing.T) {
	log := filepath.Join(t.TempDir(), "hooks.jsonl")
	env := []string{"CLAUDE_PROJECT_DIR=/p", "CLAUDE_CODE_SESSION_TOKEN=secret", "HOME=/h"}
	for _, in := range []string{`{"hook_event_name":"PreToolUse","tool_name":"Edit"}`, "not json"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-log", log, "-tag", "t"}, strings.NewReader(in), &stdout, &stderr, env); code != 0 {
			t.Fatalf("exit %d, stderr %q", code, stderr.String())
		}
		if stdout.Len() != 0 || stderr.Len() != 0 {
			t.Errorf("printed %q / %q; a logging hook must print nothing", stdout.String(), stderr.String())
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2:\n%s", len(lines), data)
	}
	var first, second record
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatal(err)
	}
	if first.Tag != "t" || !strings.Contains(string(first.Payload), `"tool_name":"Edit"`) {
		t.Errorf("first line = %s", lines[0])
	}
	if second.Payload != nil || second.BadInput != "not json" {
		t.Errorf("second line = %s", lines[1])
	}
	if first.Env["CLAUDE_PROJECT_DIR"] != "/p" || first.Env["names"] != "CLAUDE_CODE_SESSION_TOKEN" || strings.Contains(lines[0], "secret") {
		t.Errorf("env = %v; want the project dir and only the names of other CLAUDE_ variables", first.Env)
	}
}

func TestReplies(t *testing.T) {
	dir := t.TempDir()
	reply := filepath.Join(dir, "deny.json")
	if err := os.WriteFile(reply, []byte(`{"decision":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"-log", filepath.Join(dir, "l"), "-reply", reply, "-stderr", "blocked", "-exit", "2"},
		strings.NewReader("{}"), &stdout, &stderr, nil)
	if code != 2 || stdout.String() != `{"decision":"x"}` || stderr.String() != "blocked\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if code := run(nil, strings.NewReader("{}"), &stdout, &stderr, nil); code != 1 {
		t.Errorf("no -log: exit %d, want 1 (a non-blocking error)", code)
	}
}
