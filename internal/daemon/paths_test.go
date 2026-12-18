package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/gitx"
)

// TestFindRepoNoGit: for every layout, the hook's walk finds the same
// repository, and so the same socket, as git does, with no git on PATH.
func TestFindRepoNoGit(t *testing.T) {
	r := gittest.NewRepo(t)
	tmp := filepath.Dir(r.Dir)
	r.Write(r.Dir, "pkg/deep/x.go", "package deep\n")
	r.Commit(r.Dir, "add pkg")

	linked := r.AddWorktree("linked", "feat/linked")
	// A worktree nested in the main checkout, where Claude Code puts its
	// subagents' worktrees.
	nested := filepath.Join(r.Dir, ".claude", "worktrees", "agent-a1")
	r.Run(r.Dir, "worktree", "add", "-q", "-b", "worktree-agent-a1", nested, "main")

	// A bare repository and one of its worktrees.
	bare := filepath.Join(tmp, "bare.git")
	r.Run(tmp, "clone", "-q", "--bare", r.Dir, bare)
	bareWT := filepath.Join(tmp, "bare-wt")
	r.Run(bare, "worktree", "add", "-q", "-b", "feat/bare", bareWT, "main")

	// Symlinks: to the main checkout, to a folder inside a linked worktree,
	// and a symlinked folder inside the checkout.
	links := filepath.Join(tmp, "links")
	mustMkdir(t, links)
	mustSymlink(t, r.Dir, filepath.Join(links, "repo"))
	mustSymlink(t, filepath.Join(linked, "pkg", "deep"), filepath.Join(links, "deep"))
	mustSymlink(t, filepath.Join(r.Dir, "pkg"), filepath.Join(r.Dir, "pkglink"))

	// An empty .git folder inside the checkout: git skips it, having no
	// HEAD, and keeps walking up.
	mustMkdir(t, filepath.Join(r.Dir, "pkg", "fake", ".git"))

	dirs := map[string]string{
		"main checkout":              r.Dir,
		"main checkout, subfolder":   filepath.Join(r.Dir, "pkg", "deep"),
		"inside .git":                filepath.Join(r.Dir, ".git", "refs"),
		"linked worktree":            linked,
		"linked worktree, subfolder": filepath.Join(linked, "pkg", "deep"),
		"nested worktree":            nested,
		"bare repository's worktree": bareWT,
		"symlink to the checkout":    filepath.Join(links, "repo", "pkg"),
		"symlink into a worktree":    filepath.Join(links, "deep"),
		"symlinked folder":           filepath.Join(r.Dir, "pkglink", "deep"),
		"empty .git folder skipped":  filepath.Join(r.Dir, "pkg", "fake"),
	}
	v, err := r.Git().Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v.AtLeast(gitx.Version{Major: 2, Minor: 48}) { // --relative-paths is new in 2.48
		rel := filepath.Join(tmp, "relative")
		r.Run(r.Dir, "worktree", "add", "-q", "--relative-paths", "-b", "feat/rel", rel, "main")
		if data, err := os.ReadFile(filepath.Join(rel, ".git")); err != nil || !strings.HasPrefix(string(data), "gitdir: ..") {
			t.Fatalf("relative worktree's .git file = %q, %v; want a relative gitdir", data, err)
		}
		dirs["relative worktree"] = filepath.Join(rel, "pkg")
	} else {
		t.Logf("git %s has no relative worktree paths; skipping that layout", v)
	}

	want := map[string]Repo{}
	for name, dir := range dirs {
		repo, err := FindRepo(context.Background(), r.Git(), dir)
		if err != nil {
			t.Fatalf("%s: git: %v", name, err)
		}
		want[name] = repo
	}

	t.Setenv("PATH", "") // the walk must not need git
	for name, dir := range dirs {
		got, err := FindRepoNoGit(dir)
		if err != nil {
			t.Errorf("%s (%s): %v", name, dir, err)
			continue
		}
		if got != want[name] {
			t.Errorf("%s (%s):\n got  %+v\n want %+v (git)", name, dir, got, want[name])
		}
		gp, err1 := DefaultPaths(got)
		wp, err2 := DefaultPaths(want[name])
		if err1 != nil || err2 != nil || gp.Socket != wp.Socket {
			t.Errorf("%s: socket %s, want %s (%v, %v)", name, gp.Socket, wp.Socket, err1, err2)
		}
	}
	if got := want["bare repository's worktree"]; got.CommonDir != bare {
		t.Errorf("bare repository's worktree: common dir %s, want %s", got.CommonDir, bare)
	}
	for _, name := range []string{"linked worktree", "nested worktree", "symlink into a worktree"} {
		if want[name] != want["main checkout"] {
			t.Errorf("%s: %+v, want the main checkout's repository %+v", name, want[name], want["main checkout"])
		}
	}
}

func TestFindRepoNoGitOutsideRepo(t *testing.T) {
	dir := t.TempDir()
	if repo, err := FindRepoNoGit(dir); err == nil {
		t.Fatalf("FindRepoNoGit(%s) = %+v, want an error", dir, repo)
	}
	// A .git file that is not a gitdir file is an error, as it is for git.
	bad := filepath.Join(dir, "bad")
	mustMkdir(t, bad)
	if err := os.WriteFile(filepath.Join(bad, ".git"), []byte("nonsense\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if repo, err := FindRepoNoGit(bad); err == nil {
		t.Fatalf("FindRepoNoGit with a bad .git file = %+v, want an error", repo)
	}
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPrivateDir(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "private")
	if err := EnsurePrivateDir(private); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateDir(private); err != nil {
		t.Errorf("a 0700 folder of ours: %v", err)
	}
	open := filepath.Join(dir, "open")
	mustMkdir(t, open)
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	mustSymlink(t, private, link)
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{open, link, file, filepath.Join(dir, "missing")} {
		if err := CheckPrivateDir(bad); err == nil {
			t.Errorf("CheckPrivateDir(%s) = nil, want an error", bad)
		}
	}
}

// TestResolvePath: symlinks resolve as far as the path exists, so a Write
// of a new file in a new folder still maps into the real worktree.
func TestResolvePath(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		filepath.Join(link, "sub"):                      filepath.Join(real, "sub"),
		filepath.Join(link, "sub", "new.go"):            filepath.Join(real, "sub", "new.go"),
		filepath.Join(link, "newdir", "deeper", "a.go"): filepath.Join(real, "newdir", "deeper", "a.go"),
		filepath.Join(link, "sub", "..", "x.go"):        filepath.Join(real, "x.go"),
		filepath.Join(root, "nowhere", "a.go"):          filepath.Join(root, "nowhere", "a.go"),
	}
	for in, want := range tests {
		if got := ResolvePath(in); got != want {
			t.Errorf("ResolvePath(%s) = %s, want %s", in, got, want)
		}
	}
}
