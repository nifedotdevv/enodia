// Package gittest builds throwaway git repositories for tests.
//
// It is test support only: production code never imports it. Setting up a
// repository needs commands that gitx deliberately refuses (init, commit,
// worktree add), so gittest runs git itself, always with config isolated
// from the developer's machine: an empty global config, no system config,
// and HOME and XDG_CONFIG_HOME pointing at a temp folder, so no includeIf,
// signing, credential helper or global ignore file can apply and nothing
// can prompt. It refuses to run git outside the system temp folder.
package gittest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// Slow skips t under `go test -short`: for tests that wait in real time,
// such as debounce windows and file-event latency.
func Slow(t testing.TB) {
	t.Helper()
	if testing.Short() {
		t.Skip("waits in real time; skipped with -short")
	}
}

// Env holds an isolated git environment for one test.
type Env struct {
	t    testing.TB
	vars []string // KEY=VALUE overrides
	root string   // temp folder holding the isolated home
}

// NewEnv returns an isolated git environment rooted in t.TempDir(), with
// symlinks resolved: git reports real paths (on macOS the temp folder is
// under /var, a link to /private/var), so tests must use them too.
func NewEnv(t testing.TB) *Env {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(home, "empty.gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return &Env{t: t, root: root, vars: []string{
		"GIT_CONFIG_GLOBAL=" + global,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
	}}
}

// Vars returns the KEY=VALUE overrides, for gitx.Git.Env.
func (e *Env) Vars() []string { return append([]string{}, e.vars...) }

// Git returns a gitx runner that uses this isolated environment.
func (e *Env) Git() *gitx.Git { return &gitx.Git{Env: e.Vars()} }

// Run runs `git -C dir args...` with isolated config and returns trimmed
// stdout. It fails the test on error.
func (e *Env) Run(dir string, args ...string) string {
	e.t.Helper()
	out, err := e.run(dir, args...)
	if err != nil {
		e.t.Fatalf("git %s (in %s): %v", strings.Join(args, " "), dir, err)
	}
	return strings.TrimRight(out, "\n")
}

func (e *Env) run(dir string, args ...string) (string, error) {
	e.t.Helper()
	mustBeTemp(e.t, dir)
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, e.vars...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", &gitx.Error{Dir: dir, Args: args, Stderr: stderr.String(), Err: err}
	}
	return stdout.String(), nil
}

// Repo is a throwaway repository with a main branch.
type Repo struct {
	*Env
	Dir string // main worktree
}

// NewRepo creates a repository on branch main with an initial commit
// containing README.md, with user and signing config set locally.
func NewRepo(t testing.TB) *Repo {
	t.Helper()
	env := NewEnv(t)
	dir := filepath.Join(env.root, "repo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	env.Run(dir, "init", "-q", "-b", "main")
	for _, kv := range [][2]string{
		{"user.name", "Test User"},
		{"user.email", "test@example.com"},
		{"commit.gpgsign", "false"},
		{"tag.gpgsign", "false"},
		{"core.autocrlf", "false"},
	} {
		env.Run(dir, "config", "--local", kv[0], kv[1])
	}
	r := &Repo{Env: env, Dir: dir}
	r.Write(dir, "README.md", "# test\n")
	r.Commit(dir, "initial commit")
	return r
}

// AddWorktree adds a linked worktree on a new branch started from main and
// returns its path.
func (r *Repo) AddWorktree(name, branch string) string {
	r.t.Helper()
	path := filepath.Join(r.root, name)
	r.Run(r.Dir, "worktree", "add", "-q", "-b", branch, path, "main")
	return path
}

// Write creates or replaces a file (creating folders) relative to dir.
func (r *Repo) Write(dir, rel, content string) {
	r.t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// Remove deletes a file relative to dir.
func (r *Repo) Remove(dir, rel string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
		r.t.Fatal(err)
	}
}

// Commit stages everything in dir and commits it.
func (r *Repo) Commit(dir, msg string) {
	r.t.Helper()
	r.Run(dir, "add", "-A")
	r.Run(dir, "commit", "-q", "--no-verify", "-m", msg)
}

// mustBeTemp fails the test if dir is not inside the system temp folder
// (as named, or with symlinks resolved), so a test can never run git
// against a real repository.
func mustBeTemp(t testing.TB, dir string) {
	t.Helper()
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{tmp}
	if real, err := filepath.EvalSymlinks(tmp); err == nil && real != tmp {
		roots = append(roots, real)
	}
	for _, root := range roots {
		if rel, err := filepath.Rel(root, abs); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return
		}
	}
	t.Fatalf("gittest: refusing to run git outside %s: %s", tmp, dir)
}

// RemoveAll deletes a folder and everything in it, e.g. a worktree folder.
func (r *Repo) RemoveAll(dir string) {
	r.t.Helper()
	mustBeTemp(r.t, dir)
	if err := os.RemoveAll(dir); err != nil {
		r.t.Fatal(err)
	}
}
