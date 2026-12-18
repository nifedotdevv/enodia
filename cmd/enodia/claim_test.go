package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
	"github.com/nifedotdevv/enodia/internal/gittest"
)

func TestInit(t *testing.T) {
	r := gittest.NewRepo(t)
	c, out, errOut := testCLI(r)
	if code := c.initRepo(nil); code != 0 {
		t.Fatalf("init: exit %d\n%s%s", code, out, errOut)
	}
	commit := r.Run(r.Dir, "rev-parse", claims.Ref)
	for _, s := range []string{"✓ git ", "✓ repository " + r.Dir, "✓ claims log refs/enodia/claims created (" + commit[:7] + ")", "Next: enodia up"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("init output should contain %q:\n%s", s, out)
		}
	}

	// Again, from a worktree: the log is shared, and nothing changes.
	a := r.AddWorktree("agent-a", "feat/a")
	c, out, _ = testCLI(r)
	c.dir = a
	if code := c.initRepo(nil); code != 0 || !strings.Contains(out.String(), "already there ("+commit[:7]+", 0 claims)") {
		t.Errorf("second init: exit %d\n%s", code, out)
	}
	if again := r.Run(r.Dir, "rev-parse", claims.Ref); again != commit {
		t.Errorf("second init moved the log from %s to %s", commit, again)
	}

	c, _, errOut = testCLI(r)
	c.dir = t.TempDir()
	if code := c.initRepo(nil); code != 1 || !strings.Contains(errOut.String(), "not inside a git repository") {
		t.Errorf("init outside a repository: exit %d, %q", code, errOut)
	}
}

// TestClaim drives enodia claim against a real daemon: claiming, a file
// another agent holds, releasing, paths outside the worktree, a folder,
// the main checkout, and no daemon at all.
func TestClaim(t *testing.T) {
	isolate(t)
	r := gittest.NewRepo(t)
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	r.Write(a, "src/app.go", "package app\n")

	claim := func(dir string, args ...string) (int, string, string) {
		t.Helper()
		c, out, errOut := testCLI(r)
		c.dir = dir
		code := c.claim(args)
		return code, out.String(), errOut.String()
	}
	if code, _, errOut := claim(a, "x.go"); code != exitNotRunning || !strings.Contains(errOut, "enodia up") {
		t.Errorf("claim with no daemon: exit %d, %q", code, errOut)
	}

	liveDaemon(t, r)
	deadline := time.Now().Add(10 * time.Second)
	for len(daemonStatus(t, r.Dir).Claims) != 1 { // A's first change to src/app.go
		if time.Now().After(deadline) {
			t.Fatal("no first-change claim within 10s")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// From a subfolder of A's worktree: relative paths, a new file, and
	// an absolute one.
	code, out, errOut := claim(filepath.Join(a, "src"), "app.go", "../docs/new.md", filepath.Join(a, "README.md"))
	if code != 0 {
		t.Fatalf("claim: exit %d\n%s%s", code, out, errOut)
	}
	for _, s := range []string{"claimed  src/app.go", "claimed  docs/new.md", "claimed  README.md"} {
		if !strings.Contains(out, s) {
			t.Errorf("claim output should contain %q:\n%s", s, out)
		}
	}

	code, out, _ = claim(b, "src/app.go", "../agent-a/README.md", "--", "--odd-name.txt")
	if code != 1 {
		t.Errorf("B claiming A's files: exit %d, want 1\n%s", code, out)
	}
	for _, s := range []string{"taken    src/app.go", "feat/a, explicit since", "outside  ../agent-a/README.md", "not a file in feat/b's worktree", "claimed  --odd-name.txt"} {
		if !strings.Contains(out, s) {
			t.Errorf("B's claim output should contain %q:\n%s", s, out)
		}
	}

	code, out, _ = claim(a, "--release", "docs/new.md", "nobody.go")
	if code != 1 || !strings.Contains(out, "released     docs/new.md") || !strings.Contains(out, "not claimed  nobody.go") || !strings.Contains(out, "nobody holds it") {
		t.Errorf("release: exit %d\n%s", code, out)
	}
	if code, out, _ := claim(a, "--release", "src/app.go"); code != 0 || !strings.Contains(out, "now feat/a, first change since") {
		t.Errorf("releasing an explicit claim on a file A changes: exit %d\n%s", code, out)
	}

	if code, _, errOut := claim(a, "src"); code != 2 || !strings.Contains(errOut, "is a folder") {
		t.Errorf("claiming a folder: exit %d, %q", code, errOut)
	}
	if code, _, errOut := claim(r.Dir, "README.md"); code != 1 || !strings.Contains(errOut, "not in an agent's worktree") {
		t.Errorf("claim in the main checkout: exit %d, %q", code, errOut)
	}

	// status shows them: docs/new.md is gone, released.
	c, sout, _ := testCLI(r)
	c.status(nil)
	for _, s := range []string{"Claims (3)", "--odd-name.txt  feat/b  explicit", "README.md       feat/a  explicit", "src/app.go      feat/a  first change"} {
		if !strings.Contains(sout.String(), s) {
			t.Errorf("status should contain %q:\n%s", s, sout)
		}
	}
}
