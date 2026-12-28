package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/mergedriver"
)

// TestIntegrate: each subagent worktree's work is committed and merged in
// branch order; a conflict is recorded and its merge aborted, a worktree
// with nothing new is left alone, and the main checkout's own changes are
// committed first.
func TestIntegrate(t *testing.T) {
	out := t.TempDir()
	env, err := gitEnv(out)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(out, "repo")
	if err := Setup(repo, Registry, env, true); err != nil {
		t.Fatal(err)
	}
	files, _ := git(repo, env, "ls-files", ".claude")
	if files != ".claude/agents/part-worker.md\n" {
		t.Errorf("the agent file is not committed: %q", files)
	}
	if n, _ := git(repo, env, "rev-list", "--count", "main"); strings.TrimSpace(n) != "1" {
		t.Errorf("main has %s commits", n)
	}
	wt := map[string]string{}
	for _, name := range []string{"agent-a", "agent-b", "agent-c"} {
		wt[name] = filepath.Join(repo, ".claude", "worktrees", name)
		if _, err := git(repo, env, "worktree", "add", "-q", "-b", "worktree-"+name, wt[name], Branch); err != nil {
			t.Fatal(err)
		}
	}
	reg := "plugins/registry.go"
	edit := func(dir, old, new string) {
		data, _ := os.ReadFile(filepath.Join(dir, reg))
		if err := os.WriteFile(filepath.Join(dir, reg), []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	edit(wt["agent-a"], "\tEcho,\n", "\tEcho,\n\tCount,\n")
	if _, err := git(wt["agent-a"], env, "commit", "-qam", "count"); err != nil {
		t.Fatal(err)
	}
	edit(wt["agent-b"], "\tEcho,\n", "\tEcho,\n\tReverse,\n") // left uncommitted, and conflicts with a
	os.WriteFile(filepath.Join(repo, "NOTES.md"), []byte("notes\n"), 0o644)

	in := integrate(repo, env, Registry.Merged)
	if again := integrate(repo, env, Registry.Merged); again.MainDirty || len(again.Committed) != 0 || again.Error != "" {
		defer t.Errorf("a second integrate found work again: %+v", again)
	}
	want := Integration{
		Worktrees: []string{"worktree-agent-a", "worktree-agent-b", "worktree-agent-c"},
		Committed: []string{"worktree-agent-b"},
		Merged:    []string{"worktree-agent-a"},
		Conflicts: map[string][]string{"worktree-agent-b": {reg}},
		Unchanged: []string{"worktree-agent-c"},
		MainDirty: true,
	}
	if !reflect.DeepEqual(in, want) {
		t.Errorf("integration:\n%+v\nwant:\n%+v", in, want)
	}
	if st, _ := git(repo, env, "status", "--porcelain", "--", ".", ":(exclude).claude/worktrees"); st != "" {
		t.Errorf("left unclean:\n%s", st)
	}
	if data, _ := os.ReadFile(filepath.Join(repo, reg)); !strings.Contains(string(data), "\tEcho,\n\tCount,\n}") {
		t.Errorf("a's work was not merged:\n%s", data)
	}
	if log, _ := git(repo, env, "log", "--format=%s", "-3"); !strings.HasPrefix(log, "Merge worktree-agent-a\nChanges made in the main checkout\n") {
		t.Errorf("log:\n%s", log)
	}
}

// TestIntegrateSymlinkedRepo: the repository reached through a symlinked
// folder (as macOS's temp folder is) still finds its worktrees, which git
// lists by their resolved paths.
func TestIntegrateSymlinkedRepo(t *testing.T) {
	out := t.TempDir()
	env, err := gitEnv(out)
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(out, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(out, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	repo := filepath.Join(link, "repo")
	if err := Setup(repo, Registry, env, true); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, ".claude", "worktrees", "agent-a")
	if _, err := git(repo, env, "worktree", "add", "-q", "-b", "worktree-agent-a", dir, Branch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "NEW.md"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := integrate(repo, env, Registry.Merged)
	if !slices.Equal(in.Worktrees, []string{"worktree-agent-a"}) || !slices.Equal(in.Merged, []string{"worktree-agent-a"}) || in.Error != "" {
		t.Errorf("integration through a symlinked folder: %+v", in)
	}
}

func TestBaseFile(t *testing.T) {
	for in, want := range map[string]string{
		".claude/worktrees/agent-a/plugins/registry.go": "plugins/registry.go",
		"plugins/registry.go":                           "plugins/registry.go",
		".claude/worktrees/agent-a":                     ".claude/worktrees/agent-a",
		".claude/agents/part-worker.md":                 ".claude/agents/part-worker.md",
	} {
		if got := baseFile(in); got != want {
			t.Errorf("baseFile(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCollisionsAcrossWorktrees: two subagents changing their own
// worktree's copy of a file share it, but neither overwrote the other.
func TestCollisionsAcrossWorktrees(t *testing.T) {
	tr := &Transcript{Calls: []*Call{
		{Agent: "a1", Tool: "Edit", File: ".claude/worktrees/agent-a1/PLUGINS.md", Done: true, Seq: 1},
		{Agent: "a2", Tool: "Write", File: ".claude/worktrees/agent-a2/PLUGINS.md", Done: true, Seq: 2},
	}}
	co := tr.Collisions()
	if !slices.Equal(co.SharedFiles["PLUGINS.md"], []string{"a1", "a2"}) || len(co.Overwrites) != 0 {
		t.Errorf("collisions %+v", co)
	}
}

func TestArmEnforce(t *testing.T) {
	for arm, want := range map[string]string{"with": "once", "worktree": "once", "worktree-strict": "strict"} {
		if got := armEnforce(arm); got != want {
			t.Errorf("armEnforce(%q) = %q, want %q", arm, got, want)
		}
	}
}

func TestArmEnodia(t *testing.T) {
	for arm, want := range map[string]bool{"with": true, "without": false, "worktree-without": false, "worktree": true, "worktree-strict": true} {
		if got := armEnodia(arm); got != want {
			t.Errorf("armEnodia(%q) = %v, want %v", arm, got, want)
		}
	}
}

func TestArmFlag(t *testing.T) {
	var out, errOut strings.Builder
	if code := run([]string{"run", "-arm", "sideways", t.TempDir() + "/x"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), `unknown arm "sideways"`) {
		t.Errorf("unknown arm: exit %d, %q", code, errOut.String())
	}
}

// With the driver installed, additions from two worktrees merge and are
// recorded, and a combined result that does not build is undone.
func TestIntegrateWithMergeDriver(t *testing.T) {
	out := t.TempDir()
	env, err := gitEnv(out)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(out, "repo")
	if err := Setup(repo, Registry, env, true); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"merge.default": "enodia", "merge.enodia.driver": mergedriver.Command(exe)} {
		if _, err := git(repo, env, "config", key, value); err != nil {
			t.Fatal(err)
		}
	}
	reg := "plugins/registry.go"
	// Each worktree adds an entry at the same spot; b and c also declare
	// the same function.
	for name, add := range map[string]string{"a": "", "b": "\nfunc twice() {}\n", "c": "\nfunc twice() int { return 0 }\n"} {
		dir := filepath.Join(repo, ".claude", "worktrees", "agent-"+name)
		if _, err := git(repo, env, "worktree", "add", "-q", "-b", "worktree-agent-"+name, dir, Branch); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, reg))
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(data), "\tEcho,\n", "\tEcho,\n\t// "+name+"\n", 1) + add
		if err := os.WriteFile(filepath.Join(dir, reg), []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	in := integrate(repo, env, Registry.Merged)
	if in.Error != "" || !slices.Equal(in.Merged, []string{"worktree-agent-a", "worktree-agent-b"}) {
		t.Fatalf("integration: %+v", in)
	}
	if got := in.Combined["worktree-agent-b"]; !slices.Equal(got, []string{reg + " (1 hunk)"}) {
		t.Errorf("combined in b: %q", got)
	}
	if !slices.Equal(in.Conflicts["worktree-agent-c"], []string{reg}) || len(in.Rejected["worktree-agent-c"]) == 0 {
		t.Errorf("c was not undone: %+v", in)
	}
	if st, _ := git(repo, env, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("the checkout is left mid-merge: %q", st)
	}
}

// The test binary stands in for enodia, so git can run the driver.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "merge-driver" {
		os.Exit(mergedriver.Run(context.Background(), gitx.New(), ".", os.Args[2:], os.Stderr))
	}
	os.Exit(m.Run())
}
