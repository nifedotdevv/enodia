package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// fakeClaude puts a claude on PATH that prints version.
func fakeClaude(t *testing.T, dir, version string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "claude"), "#!/bin/sh\necho '"+version+" (Claude Code)'\n")
	if err := os.Chmod(filepath.Join(dir, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestDoctor: doctor reports each thing that stops the hooks working, in
// a temp repo built to have it, and all ✓ once install and up are done:
// it runs the installed hook from every worktree and sees the daemon
// count each call.
func TestDoctor(t *testing.T) {
	gittest.Slow(t) // runs the hook binary and a daemon
	isolate(t)
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "main.go", "package main\n")
	r.Commit(r.Dir, "base")
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	bin := t.TempDir()
	fakeClaude(t, bin, "2.1.353")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ENODIA_TEST_MAIN", "1") // the installed hook is this test binary, acting as enodia
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	doctor := func(dir string) (int, string) {
		t.Helper()
		c, out, errOut := testCLI(r)
		c.dir, c.exe = dir, self
		code := c.doctor(nil)
		return code, out.String() + errOut.String()
	}
	expect := func(what string, code int, out string, wantCode int, want ...string) {
		t.Helper()
		if code != wantCode {
			t.Errorf("%s: exit %d, want %d:\n%s", what, code, wantCode, out)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: output lacks %q:\n%s", what, w, out)
			}
		}
	}
	settings := filepath.Join(r.Dir, settingsRel)

	code, out := doctor(a)
	expect("nothing installed, no daemon", code, out, 1,
		"✓ Claude Code 2.1.353 (need 2.1.295+)",
		"✗ Claude Code hooks are not installed in "+settings+": run enodia install claude-code",
		"✓ the hook finds the daemon's socket from every worktree (3)",
		"✗ no daemon is running for this repository: run enodia up",
		"✗ Enodia's MCP server is not registered for "+r.Dir+" (no entry in "+filepath.Join(r.Dir, ".mcp.json")+"): run enodia install claude-code")

	c, iout, ierr := testCLI(r)
	c.exe = self
	if code := c.install([]string{"claude-code"}); code != 0 {
		t.Fatalf("install: %s%s", iout, ierr)
	}
	liveDaemon(t, r)
	before := daemonStatus(t, r.Dir).Daemon.Hooks
	code, out = doctor(b)
	expect("installed and up", code, out, 0,
		"✓ Claude Code hooks installed in "+settings,
		"✓ .claude/settings.local.json is ignored by git and reaches sessions in every worktree",
		"✓ the daemon answers (pid ",
		"✓ the installed hook reaches the daemon from every worktree (3)",
		"✓ Enodia's MCP server is registered and answers in every worktree (3): claim, who_owns, peers, report_done")
	if strings.Contains(out, "✗") {
		t.Errorf("installed and up: a failure:\n%s", out)
	}
	if after := daemonStatus(t, r.Dir).Daemon.Hooks; after == nil || before != nil && after.Calls-before.Calls != 3 || before == nil && after.Calls != 3 {
		t.Errorf("hook calls before %+v, after %+v; want 3 more", before, after)
	}

	// Claude Code's sandbox placeholder: worth knowing, not a failure.
	lock := filepath.Join(r.Dir, ".git", "config.lock")
	writeFile(t, lock, "")
	os.Chmod(lock, 0o444)
	code, out = doctor(a)
	expect("config.lock placeholder", code, out, 0, "! "+lock+" is an empty read-only file: Claude Code's sandbox")
	os.Remove(lock)

	// Old Claude Code.
	fakeClaude(t, bin, "2.1.200")
	code, out = doctor(a)
	expect("old Claude Code", code, out, 1, "✗ Claude Code 2.1.200 is too old for the hooks; need 2.1.295 or newer")
	fakeClaude(t, bin, "2.1.353")

	// The settings file no longer ignored.
	exclude := filepath.Join(r.Dir, ".git", "info", "exclude")
	saved := readFile(t, exclude)
	writeFile(t, exclude, strings.Replace(saved, excludeLines, "", 1))
	code, out = doctor(a)
	expect("not ignored", code, out, 1, "✗ "+settings+" is not ignored by git, so it could be committed")
	writeFile(t, exclude, saved)

	// A worktree whose .git file leads the hook somewhere else.
	dotGit := filepath.Join(b, ".git")
	savedGit := readFile(t, dotGit)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	os.MkdirAll(elsewhere, 0o755)
	writeFile(t, filepath.Join(elsewhere, "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, dotGit, "gitdir: "+elsewhere+"\n")
	code, out = doctor(a)
	expect("worktree leads elsewhere", code, out, 1, "✗ from "+b+" the hook cannot find the daemon: it would dial ",
		"✗ the installed hook ran in "+b+" but never reached the daemon")
	writeFile(t, dotGit, savedGit)

	// The binary the hooks name is gone.
	gone := filepath.Join(t.TempDir(), "enodia")
	writeFile(t, gone, "#!/bin/sh\n")
	os.Chmod(gone, 0o755)
	c, _, _ = testCLI(r)
	c.exe = self // the test binary is not named enodia: take its hooks out first
	c.uninstall([]string{"claude-code"})
	c, iout, ierr = testCLI(r)
	c.exe = gone
	if code := c.install([]string{"claude-code"}); code != 0 {
		t.Fatalf("install: %s%s", iout, ierr)
	}
	os.Remove(gone)
	code, out = doctor(a)
	expect("binary gone", code, out, 1, "✗ the hooks run "+gone+", which is missing or not executable")

	// Out of date: one hook removed by hand.
	c, iout, _ = testCLI(r)
	c.exe = self
	c.uninstall([]string{"claude-code"})
	c.install([]string{"claude-code"})
	data := readFile(t, settings)
	i := strings.Index(data, `"SubagentStart"`)
	writeFile(t, settings, strings.TrimRight(data[:i], " \n,")+"\n  }\n}\n")
	code, out = doctor(a)
	expect("incomplete", code, out, 1, "✗ the hooks in "+settings+" are incomplete or out of date (SubagentStart, PostToolUse, SubagentStop, SessionEnd, 3 found)")
	_ = iout
}
