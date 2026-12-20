//go:build live

// Package live runs real Claude Code sessions against the real binary.
// It is never part of make test, make e2e or CI: it needs a signed-in
// Claude Code on PATH and spends a few cents of Haiku. Run it with
// `make live`.
//
// Each session uses project settings only, from a temp repository
// (--setting-sources project,local: the user's ~/.claude settings are
// never read), may use only the Read tool, and runs with every CLAUDE*
// variable of the calling session removed. Only HOME is the real one, so
// Claude Code finds its sign-in; git keeps the isolated config.
package live

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gittest"
)

var bin string

func TestMain(m *testing.M) {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	bin = filepath.Join(root, "bin", "enodia")
	build := exec.Command("go", "build", "-o", bin, "./cmd/enodia")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "live: building %s: %v\n%s", bin, err, out)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// calc.go before the agents' changes, and each agent's version of it:
// both change Two, so their work conflicts.
const (
	shared = "package calc\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 2 }\n"
	calcA  = "package calc\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 20 } // A\n"
	calcB  = "package calc\n\nfunc One() int { return 1 }\n\nfunc Two() int { return -2 } // B\n"
)

// TestSessionInWorktreeGetsWarning: after `enodia install claude-code`
// (run in the main checkout) and `enodia up`, a Claude Code session
// started directly inside a linked worktree folder runs Enodia's hooks
// from the main checkout's settings.local.json: the worktree has no
// settings file of its own.
func TestSessionInWorktreeGetsWarning(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "calc.go", shared)
	r.Commit(r.Dir, "base")
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	sessionGetsWarning(t, r, r.Dir, a, b)
	if _, err := os.Stat(filepath.Join(b, ".claude", "settings.local.json")); !os.IsNotExist(err) {
		t.Errorf("worktree B has its own settings file, so the test proves nothing about the main checkout's: %v", err)
	}
}

// TestSessionInBareWorktreeGetsWarning: in a bare repository (the
// ".bare" layout, with no main checkout) Claude Code reads only each
// worktree's own settings.local.json; install, run in one worktree,
// writes every worktree's, and a session started in another worktree
// gets the warning.
func TestSessionInBareWorktreeGetsWarning(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "calc.go", shared)
	r.Commit(r.Dir, "base")
	proj := filepath.Join(filepath.Dir(r.Dir), "proj")
	r.Run(r.Dir, "clone", "-q", "--bare", r.Dir, filepath.Join(proj, ".bare"))
	if err := os.WriteFile(filepath.Join(proj, ".git"), []byte("gitdir: ./.bare\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(proj, "agent-a"), filepath.Join(proj, "agent-b")
	r.Run(proj, "worktree", "add", "-q", "-b", "feat/a", a, "main")
	r.Run(proj, "worktree", "add", "-q", "-b", "feat/b", b, "main")
	sessionGetsWarning(t, r, a, a, b)
}

// sessionGetsWarning makes A's and B's copies of calc.go conflict, runs
// `enodia install claude-code` in installIn and `enodia up`, then starts
// a Claude Code session directly inside B's folder that reads calc.go.
// The session must report Enodia's conflict warning, and the daemon must
// count a warning to B.
func sessionGetsWarning(t *testing.T, r *gittest.Repo, installIn, a, b string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(a, "calc.go"), []byte(calcA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "calc.go"), []byte(calcB), 0o644); err != nil {
		t.Fatal(err)
	}
	l := newLive(t, r, installIn)
	for deadline := time.Now().Add(10 * time.Second); len(l.status().Conflicts) != 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no conflict within 10 s")
		}
	}

	res := l.claude(b, 3*time.Minute, // started directly inside B's worktree
		"Use the Read tool to read calc.go. Then quote, word for word, every message from Enodia you were given in this session, "+
			"or write NONE if there were none. Do not change any file.",
		"Read")
	st := l.status()
	var counters daemon.Counters
	for _, ag := range st.Agents {
		if ag.Name == "feat/b" {
			counters = ag.Counters
		}
	}
	calls := int64(0)
	if st.Daemon.Hooks != nil {
		calls = st.Daemon.Hooks.Calls
	}
	t.Logf("daemon: %d hook calls; feat/b counters %+v", calls, counters)
	if counters.Warnings == 0 {
		t.Errorf("no warning was sent to the session in B's worktree (hook calls: %d)", calls)
	}
	if !strings.Contains(res, "conflict with feat/a") {
		t.Errorf("the session in B's worktree does not report Enodia's conflict warning:\n%s", res)
	}
}

// live is a temp repository with Enodia installed and its daemon up, and
// the environment for Claude Code sessions in it.
type live struct {
	t                   *testing.T
	dir                 string // where enodia runs
	env, claudeEnv      []string
	claudePath, logGlob string
}

// newLive runs `enodia install claude-code` in dir and `enodia up`, with
// private socket and state folders; the daemon is stopped at cleanup.
func newLive(t *testing.T, r *gittest.Repo, dir string) *live {
	t.Helper()
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude is not on PATH")
	}
	run, err := os.MkdirTemp("", "enodia-live-") // short: socket paths have a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	l := &live{t: t, dir: dir, claudePath: claude, logGlob: filepath.Join(run, "state", "enodia", "*", "daemon.log")}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "GIT_") || strings.HasPrefix(k, "XDG_") || strings.HasPrefix(k, "ENODIA_") {
			continue
		}
		l.env = append(l.env, kv)
	}
	l.env = append(l.env, r.Vars()...)
	l.env = append(l.env, "XDG_RUNTIME_DIR="+filepath.Join(run, "run"), "XDG_STATE_HOME="+filepath.Join(run, "state"))
	// The real HOME, for Claude Code's sign-in only: --setting-sources
	// keeps ~/.claude's settings out, and git stays on the isolated config
	// (GIT_CONFIG_GLOBAL, GIT_CONFIG_NOSYSTEM) whatever HOME is.
	for _, kv := range l.env {
		if k, _, _ := strings.Cut(kv, "="); k != "HOME" && k != "XDG_CONFIG_HOME" {
			l.claudeEnv = append(l.claudeEnv, kv)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	l.claudeEnv = append(l.claudeEnv, "HOME="+home)

	t.Log(l.enodia("install", "claude-code"))
	l.enodia("up")
	t.Cleanup(func() { l.enodia("down") })
	return l
}

func (l *live) enodia(args ...string) string {
	l.t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = l.dir, l.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		l.t.Fatalf("enodia %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (l *live) status() daemon.Status {
	var st daemon.Status
	cmd := exec.Command(bin, "status", "--json")
	cmd.Dir, cmd.Env = l.dir, l.env
	out, _ := cmd.Output()
	json.Unmarshal(out, &st)
	return st
}

func (l *live) statusText() string {
	cmd := exec.Command(bin, "status")
	cmd.Dir, cmd.Env = l.dir, l.env
	out, _ := cmd.Output()
	return string(out)
}

// daemonLog is the daemon's log so far.
func (l *live) daemonLog() string {
	files, _ := filepath.Glob(l.logGlob)
	var b strings.Builder
	for _, f := range files {
		data, _ := os.ReadFile(f)
		b.Write(data)
	}
	return b.String()
}

// claude runs one headless session in dir with project settings only,
// Haiku, and only the tools in allowed, and returns its result.
func (l *live) claude(dir string, timeout time.Duration, prompt string, allowed ...string) string {
	l.t.Helper()
	res, _ := l.claudeStream(dir, timeout, prompt, allowed...)
	return res
}

// claudeStream is claude with every message of the session, subagents'
// included (stream-json), as raw JSON lines.
func (l *live) claudeStream(dir string, timeout time.Duration, prompt string, allowed ...string) (string, []string) {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, l.claudePath, "-p", prompt,
		"--setting-sources", "project,local", "--allowedTools", strings.Join(allowed, " "), "--model", "haiku",
		"--output-format", "stream-json", "--verbose")
	cmd.Dir, cmd.Env = dir, l.claudeEnv
	cmd.Stdin = strings.NewReader("")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	start := time.Now()
	if err := cmd.Run(); err != nil {
		l.t.Fatalf("claude: %v\n%s\n%s", err, out.String(), errOut.String())
	}
	var lines []string
	result := ""
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, line)
		var m struct {
			Type   string `json:"type"`
			Result string `json:"result"`
		}
		if json.Unmarshal([]byte(line), &m) == nil && m.Type == "result" {
			result = m.Result
		}
	}
	l.t.Logf("Claude Code session in %s (%s):\n%s", dir, time.Since(start).Round(time.Second), result)
	return result, lines
}
