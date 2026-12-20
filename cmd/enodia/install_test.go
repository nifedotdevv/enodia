package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/hooks"
)

// userSettings is a local settings file with the user's own permissions
// and hooks, as Claude Code writes it.
const userSettings = `{
  "permissions": {
    "allow": [
      "Bash(make test:*)"
    ]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/bin/audit-bash"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "notify-send done"
          }
        ]
      }
    ]
  }
}
`

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tracked is what git tracks, for checking no committed file changes.
func tracked(r *gittest.Repo, dir string) string {
	return r.Run(dir, "rev-parse", "HEAD") + "\n" + r.Run(dir, "status", "--porcelain=v1", "--untracked-files=no")
}

// TestInstallClaudeCode: install merges Enodia's hooks into the main
// checkout's settings.local.json, which already has the user's own hooks,
// keeping them; the file ends up ignored by git, through info/exclude,
// from every worktree, with no committed file changed. A second install
// changes nothing; uninstall gives back the user's file and the exclude
// file byte for byte.
func TestInstallClaudeCode(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "main.go", "package main\n")
	r.Commit(r.Dir, "base")
	a := r.AddWorktree("agent-a", "feat/a")
	settings := filepath.Join(r.Dir, settingsRel)
	writeFile(t, settings, userSettings)
	exclude := filepath.Join(r.Dir, ".git", "info", "exclude")
	excludeBefore := readFile(t, exclude)
	trackedBefore, trackedA := tracked(r, r.Dir), tracked(r, a)
	const exe = "/opt/enodia/bin/enodia"

	c, out, errOut := testCLI(r)
	c.exe = exe
	if code := c.install([]string{"claude-code"}); code != 0 {
		t.Fatalf("install: exit %d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"installed Claude Code hooks in " + settings,
		"PreToolUse (Read|Edit|Write|NotebookEdit), SessionStart, SubagentStart",
		"run:      /opt/enodia/bin/enodia hook claude-code",
		"sessions in every worktree of this repository read this file",
		"added /.claude/settings.local.json to " + exclude,
		"Start the daemon with enodia up",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("install output lacks %q:\n%s", want, out)
		}
	}
	installed := readFile(t, settings)
	found, err := hooks.FindInstalled([]byte(installed), exe)
	if err != nil || len(found) != len(hooks.Entries) || !found[0].Current || found[0].Command != exe {
		t.Errorf("installed hooks: %+v, %v\n%s", found, err, installed)
	}
	if !strings.Contains(installed, `"command": "/home/user/bin/audit-bash"`) || !strings.Contains(installed, `"Bash(make test:*)"`) {
		t.Errorf("the user's settings are gone:\n%s", installed)
	}
	for _, dir := range []string{r.Dir, a} {
		if ignored, err := c.isIgnored(t.Context(), dir, settingsRel); err != nil || !ignored {
			t.Errorf("%s: settings.local.json ignored = %v, %v", dir, ignored, err)
		}
	}
	if got := readFile(t, exclude); got != excludeBefore+excludeLines {
		t.Errorf("exclude file:\n%q\nwant:\n%q", got, excludeBefore+excludeLines)
	}
	if tracked(r, r.Dir) != trackedBefore || tracked(r, a) != trackedA {
		t.Error("install changed a committed file")
	}
	if _, err := os.Stat(filepath.Join(a, ".claude")); !os.IsNotExist(err) {
		t.Errorf("install wrote into the linked worktree: %v", err)
	}

	c, out, errOut = testCLI(r)
	c.exe = exe
	if code := c.install([]string{"claude-code"}); code != 0 || !strings.Contains(out.String(), "already installed") ||
		strings.Contains(out.String(), "added /.claude") {
		t.Errorf("second install: exit %d\n%s%s", code, out, errOut)
	}
	if readFile(t, settings) != installed || readFile(t, exclude) != excludeBefore+excludeLines {
		t.Error("second install changed a file")
	}

	c, out, errOut = testCLI(r)
	if code := c.uninstall([]string{"claude-code"}); code != 0 {
		t.Fatalf("uninstall: exit %d\n%s%s", code, out, errOut)
	}
	if got := readFile(t, settings); got != userSettings {
		t.Errorf("uninstall did not give back the user's file:\n%s", got)
	}
	if got := readFile(t, exclude); got != excludeBefore {
		t.Errorf("uninstall did not give back the exclude file:\n%q", got)
	}
	for _, want := range []string{fmt.Sprintf("removed %d Claude Code hooks from ", len(hooks.Entries)) + settings, "removed the lines install added to " + exclude,
		"no longer ignored by git, as before install"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("uninstall output lacks %q:\n%s", want, out)
		}
	}
	c, out, _ = testCLI(r)
	if code := c.uninstall([]string{"claude-code"}); code != 0 || !strings.Contains(out.String(), "not installed") {
		t.Errorf("second uninstall: exit %d\n%s", code, out)
	}
}

// TestInstallNewFile: with no settings file, install creates it (and
// .claude) from a linked worktree, in the main checkout; uninstall
// removes both again. A file already ignored by .gitignore needs no
// exclude line.
func TestInstallNewFile(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)
	r.Write(r.Dir, ".gitignore", ".claude/\n")
	r.Commit(r.Dir, "base")
	a := r.AddWorktree("agent-a", "feat/a")
	exclude := readFile(t, filepath.Join(r.Dir, ".git", "info", "exclude"))

	c, out, errOut := testCLI(r)
	c.dir, c.exe = a, "/usr/local/bin/enodia"
	if code := c.install([]string{"claude-code"}); code != 0 || strings.Contains(out.String(), "info/exclude") {
		t.Fatalf("install from a worktree: exit %d\n%s%s", code, out, errOut)
	}
	if got, want := readFile(t, filepath.Join(r.Dir, settingsRel)), func() string { b, _ := hooks.InstallSettings(nil, c.exe); return string(b) }(); got != want {
		t.Errorf("new file:\n%s", got)
	}
	if readFile(t, filepath.Join(r.Dir, ".git", "info", "exclude")) != exclude {
		t.Error("exclude changed for a file .gitignore already ignores")
	}
	c, out, _ = testCLI(r)
	c.dir = a
	if code := c.uninstall([]string{"claude-code"}); code != 0 {
		t.Fatalf("uninstall: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, ".claude")); !os.IsNotExist(err) {
		t.Errorf("uninstall left .claude behind: %v", err)
	}
}

// TestInstallBareRepository: a bare repository has no main checkout, and
// Claude Code then reads only each worktree's own settings.local.json;
// install writes every worktree's file, and doctor flags a worktree added
// afterwards.
func TestInstallBareRepository(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "main.go", "package main\n")
	r.Commit(r.Dir, "base")
	proj := filepath.Join(filepath.Dir(r.Dir), "proj")
	r.Run(r.Dir, "clone", "-q", "--bare", r.Dir, filepath.Join(proj, ".bare"))
	writeFile(t, filepath.Join(proj, ".git"), "gitdir: ./.bare\n")
	one, two := filepath.Join(proj, "one"), filepath.Join(proj, "two")
	r.Run(proj, "worktree", "add", "-q", "-b", "one", one, "main")
	r.Run(proj, "worktree", "add", "-q", "-b", "two", two, "main")

	c, out, errOut := testCLI(r)
	c.dir, c.exe = one, "/usr/local/bin/enodia"
	if code := c.install([]string{"claude-code"}); code != 0 || !strings.Contains(out.String(), "no main checkout, so each worktree has its own file (2)") {
		t.Fatalf("install: exit %d\n%s%s", code, out, errOut)
	}
	for _, dir := range []string{one, two} {
		if found, _ := hooks.FindInstalled([]byte(readFile(t, filepath.Join(dir, settingsRel))), c.exe); len(found) != len(hooks.Entries) {
			t.Errorf("%s: %d hooks", dir, len(found))
		}
		if ignored, err := c.isIgnored(t.Context(), dir, settingsRel); !ignored || err != nil {
			t.Errorf("%s: not ignored (%v)", dir, err)
		}
	}
	three := filepath.Join(proj, "three")
	r.Run(proj, "worktree", "add", "-q", "-b", "three", three, "main")
	c, out, _ = testCLI(r)
	c.dir = one
	if code := c.doctor(nil); code != 1 || !strings.Contains(out.String(), "✗ Claude Code hooks are not installed in "+filepath.Join(three, settingsRel)) {
		t.Errorf("doctor after adding a worktree: exit %d\n%s", code, out)
	}
	c, out, _ = testCLI(r)
	c.dir = two
	if code := c.uninstall([]string{"claude-code"}); code != 0 || strings.Count(out.String(), fmt.Sprintf("removed %d Claude Code hooks", len(hooks.Entries))) != 2 {
		t.Errorf("uninstall: exit %d\n%s", code, out)
	}
	for _, dir := range []string{one, two} {
		if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
			t.Errorf("%s: .claude left: %v", dir, err)
		}
	}
}

// TestInstallRefuses: a committed settings file, or one that is not
// valid JSON, is refused and left as it is.
func TestInstallRefuses(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)
	r.Write(r.Dir, settingsRel, "{}\n")
	r.Commit(r.Dir, "commit the local settings")
	c, out, errOut := testCLI(r)
	c.exe = "/usr/local/bin/enodia"
	if code := c.install([]string{"claude-code"}); code != 1 || !strings.Contains(errOut.String(), "is committed to git") {
		t.Errorf("committed file: exit %d\n%s%s", code, out, errOut)
	}
	if readFile(t, filepath.Join(r.Dir, settingsRel)) != "{}\n" {
		t.Error("committed file changed")
	}

	r2 := gittest.NewRepo(t)
	r2.Write(r2.Dir, "main.go", "package main\n")
	r2.Commit(r2.Dir, "base")
	bad := "{\n  \"model\": \"haiku\",\n}\n" // a trailing comma
	writeFile(t, filepath.Join(r2.Dir, settingsRel), bad)
	c, out, errOut = testCLI(r2)
	c.exe = "/usr/local/bin/enodia"
	if code := c.install([]string{"claude-code"}); code != 1 || !strings.Contains(errOut.String(), "not valid JSON") {
		t.Errorf("invalid file: exit %d\n%s%s", code, out, errOut)
	}
	if readFile(t, filepath.Join(r2.Dir, settingsRel)) != bad {
		t.Error("invalid file changed")
	}
}

// TestUpdateFileRetries: when something else writes the file between
// reading and replacing it (Claude Code saving a permission rule), the
// write starts over from the new contents, so neither change is lost; a
// file that keeps changing is an error; the file's mode is kept.
func TestUpdateFileRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.local.json")
	writeFile(t, path, "one")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	changed, err := updateFile(path, func(old []byte, _ bool) ([]byte, bool, error) {
		calls++
		if calls == 1 {
			os.WriteFile(path, []byte("two"), 0o600) // someone else writes
		}
		return append(bytes.Clone(old), "+enodia"...), false, nil
	})
	if err != nil || !changed || calls != 2 || readFile(t, path) != "two+enodia" {
		t.Errorf("changed %v, err %v, %d calls, file %q", changed, err, calls, readFile(t, path))
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	_, err = updateFile(path, func(old []byte, _ bool) ([]byte, bool, error) {
		os.WriteFile(path, append(old, 'x'), 0o600)
		return []byte("mine"), false, nil
	})
	if !errors.Is(err, errFileMoved) || strings.Contains(readFile(t, path), "mine") {
		t.Errorf("a file that keeps changing: %v, file %q", err, readFile(t, path))
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".settings*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}
