package main

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// tasks holds each task's starting repository, in testdata/tasks/<name>,
// where the go tool ignores its Go files (they build only after Setup).
//
//go:embed all:testdata/tasks
var tasks embed.FS

// Branch is the branch the session works on, so the main checkout is an
// Enodia agent (the base branch's own worktree is not).
const Branch = "site"

// gitEnv returns an environment for git with isolated config: no global
// or system config, and a home of its own inside out.
func gitEnv(out string) ([]string, error) {
	home := filepath.Join(out, "githome")
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
		return nil, err
	}
	global := filepath.Join(home, "empty.gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		return nil, err
	}
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "GIT_") || strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "XDG_") ||
			strings.HasPrefix(k, "ENODIA_") || k == "HOME" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GIT_CONFIG_GLOBAL="+global, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config")), nil
}

// Setup writes the task's starting repository into dir, a new folder,
// and makes it a git repository: one commit on main, then branch site
// checked out. With worktrees the commit also defines AgentType.
func Setup(dir string, t *Task, env []string, worktrees bool) error {
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("%s already exists", dir)
	}
	root := "testdata/tasks/" + t.Name
	err := fs.WalkDir(tasks, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dir, strings.TrimPrefix(path, root))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := tasks.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err == nil && worktrees {
		err = writeAgentFile(dir)
	}
	if err == nil && t.Module != "" {
		err = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+t.Module+"\n\ngo 1.22\n"), 0o644)
	}
	if err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.name", "Gate Demo"},
		{"config", "user.email", "gate@example.invalid"},
		{"config", "commit.gpgsign", "false"},
		{"config", "core.autocrlf", "false"},
		{"add", "-A"},
		{"commit", "-q", "-m", "The starting point"},
		{"checkout", "-q", "-b", Branch},
	} {
		if _, err := git(dir, env, args...); err != nil {
			return err
		}
	}
	return nil
}

// git runs git in dir and returns its stdout.
func git(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// gitAll is git, returning everything it printed, stderr included.
func gitAll(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}
