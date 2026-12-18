package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/gitx"
)

func TestErrorIncludesStderr(t *testing.T) {
	env := gittest.NewEnv(t)
	_, err := env.Git().Run(context.Background(), t.TempDir(), "rev-parse", "--verify", "no-such-ref")
	if err == nil {
		t.Fatal("expected an error outside a repository")
	}
	msg := err.Error()
	for _, want := range []string{"git rev-parse --verify no-such-ref", "fatal:"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
}

func TestRunInRepo(t *testing.T) {
	r := gittest.NewRepo(t)
	out, err := r.Git().Run(context.Background(), r.Dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "main" {
		t.Fatalf("branch = %q, want main", got)
	}
}

func TestVersionFromGit(t *testing.T) {
	v, err := gittest.NewEnv(t).Git().Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v.Major < 2 {
		t.Fatalf("unexpected git version %v", v)
	}
}

// TestRefWritesRunNoHooks: in a repository with hooks that record every
// run and with every ref update logged, gitx's object and ref writes run
// no hook and start no reflog, and update-ref refuses to move a ref that
// is no longer at the old value it is given.
func TestRefWritesRunNoHooks(t *testing.T) {
	r := gittest.NewRepo(t)
	g, ctx := r.Git(), context.Background()
	r.Run(r.Dir, "config", "core.logAllRefUpdates", "always")
	ran := filepath.Join(t.TempDir(), "hooks-ran")
	for _, hook := range []string{"reference-transaction", "post-index-change"} {
		script := "#!/bin/sh\necho " + hook + " >> '" + ran + "'\n"
		if err := os.WriteFile(filepath.Join(r.Dir, ".git", "hooks", hook), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(opts gitx.Opts, args ...string) string {
		t.Helper()
		out, err := g.RunWith(ctx, r.Dir, opts, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}

	blob := run(gitx.Opts{Stdin: []byte("{}\n")}, "hash-object", "-w", "--stdin")
	tree := run(gitx.Opts{Stdin: []byte("100644 blob " + blob + "\tclaims.json\n")}, "mktree")
	commit := run(gitx.Opts{}, "commit-tree", tree, "--no-gpg-sign", "-m", "x")
	zero := strings.Repeat("0", len(commit))
	run(gitx.Opts{}, "update-ref", "refs/enodia/test", commit, zero)
	next := run(gitx.Opts{}, "commit-tree", tree, "-p", commit, "--no-gpg-sign", "-m", "y")
	run(gitx.Opts{}, "update-ref", "refs/enodia/test", next, commit)
	index := filepath.Join(t.TempDir(), "index")
	run(gitx.Opts{Env: []string{"GIT_INDEX_FILE=" + index}}, "read-tree", "HEAD")
	run(gitx.Opts{Env: []string{"GIT_INDEX_FILE=" + index}}, "add", "-A")

	// The ref is at next now: an update that expects commit, or expects
	// the ref not to exist, must fail and leave it there.
	for _, old := range []string{commit, zero} {
		if _, err := g.Run(ctx, r.Dir, "update-ref", "refs/enodia/test", commit, old); err == nil {
			t.Errorf("update-ref from %s succeeded, but the ref is at %s", old, next)
		}
	}
	if got := r.Run(r.Dir, "rev-parse", "refs/enodia/test"); got != next {
		t.Errorf("refs/enodia/test = %s, want %s", got, next)
	}

	if data, err := os.ReadFile(ran); err == nil {
		t.Errorf("hooks ran:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, ".git", "logs", "refs", "enodia")); err == nil {
		t.Error("update-ref started a reflog for refs/enodia/")
	}
	// The same hooks do run for git itself, so the test proves something.
	r.Run(r.Dir, "update-ref", "refs/enodia/plain", commit, zero)
	if data, _ := os.ReadFile(ran); !strings.Contains(string(data), "reference-transaction") {
		t.Errorf("the test's hook did not run for a plain git update-ref: %q", data)
	}
}
