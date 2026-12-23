package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetup: the sample becomes a repository with one commit on main and
// branch site checked out, holding exactly the sample's files, and a
// second setup into the same folder is refused.
func TestSetup(t *testing.T) {
	out := t.TempDir()
	env, err := gitEnv(out)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, "repo")
	if err := Setup(dir, Landing, env, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := git(dir, env, "branch", "--show-current"); strings.TrimSpace(b) != Branch {
		t.Errorf("branch %q, want %q", b, Branch)
	}
	files, _ := git(dir, env, "ls-files")
	want := "TASK.md\nindex.html\nsrc/components/.gitkeep\nsrc/sections/.gitkeep\nsrc/tokens.css\n"
	if files != want {
		t.Errorf("files:\n%s\nwant:\n%s", files, want)
	}
	if st, _ := git(dir, env, "status", "--porcelain"); st != "" {
		t.Errorf("not clean:\n%s", st)
	}
	if n, _ := git(dir, env, "rev-list", "--count", "main"); strings.TrimSpace(n) != "1" {
		t.Errorf("main has %s commits", n)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "TASK.md")); !strings.Contains(string(data), "--lantern-flame: #FCA311;") {
		t.Error("TASK.md lacks the tokens")
	}
	if err := Setup(dir, Landing, env, false); err == nil {
		t.Error("a second setup into the same folder was not refused")
	}
	// The untouched sample fails every check that needs work.
	var res, errOut strings.Builder
	if code := run([]string{"check", dir}, &res, &errOut); code != 1 || !strings.Contains(res.String(), "src/sections/hero.js does not exist") ||
		!strings.Contains(res.String(), "no file defines the Button component") || !strings.Contains(res.String(), "token --lantern-ink is missing") {
		t.Errorf("gate check on the sample: exit %d\n%s%s", code, res.String(), errOut.String())
	}
	res.Reset()
	if code := run([]string{"check", "testdata/landing"}, &res, &errOut); code != 0 || !strings.HasPrefix(res.String(), "pass:") {
		t.Errorf("gate check on the solution: exit %d\n%s", code, res.String())
	}
}
