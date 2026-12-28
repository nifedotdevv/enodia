package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/hooks"
)

// minClaudeCode is the oldest Claude Code whose hooks Enodia was checked
// against (the hooks spike).
var minClaudeCode = [3]int{2, 1, 295}

// doctorHookTimeout bounds one run of the installed hook; it gives up
// after 200 ms on its own.
const doctorHookTimeout = 2 * time.Second

// report prints doctor's lines: ✓ fine, ✗ broken, ! worth knowing.
type report struct {
	w      io.Writer
	failed bool
}

func (r *report) ok(format string, a ...any)   { fmt.Fprintf(r.w, "✓ "+format+"\n", a...) }
func (r *report) warn(format string, a ...any) { fmt.Fprintf(r.w, "! "+format+"\n", a...) }
func (r *report) fail(format string, a ...any) {
	r.failed = true
	fmt.Fprintf(r.w, "✗ "+format+"\n", a...)
}

// doctor checks git, the repository, Claude Code, the installed hooks
// and that they reach the daemon from every worktree. Exit 1 if anything
// is broken.
func (c *cli) doctor(args []string) int {
	if !c.flags("doctor", args, nil) {
		return 2
	}
	ctx := context.Background()
	r := &report{w: c.stdout}

	v, err := c.git.Version(ctx)
	switch {
	case err != nil:
		r.fail("could not run git: %v", err)
	case !v.AtLeast(gitx.MinVersion):
		r.fail("git %s is too old; need %s or newer", v, gitx.MinVersion)
	default:
		r.ok("git %s (need %s+)", v, gitx.MinVersion)
	}
	l, err := c.findLayout(ctx)
	if err != nil {
		r.fail("current folder is not inside a git repository")
		return exitOf(r)
	}
	r.ok("inside git repository %s", l.repo.Root)
	c.checkClaudeCode(ctx, r)
	hookCmd := c.checkHooks(ctx, r, l)

	paths, err := daemon.DefaultPaths(l.repo)
	if err != nil {
		r.fail("%v", err)
		return exitOf(r)
	}
	// Each worktree must lead the hook, which walks up to .git without
	// git, to the daemon's socket.
	n := 0
	for _, w := range l.wts {
		if !w.IsAgent() {
			continue
		}
		n++
		repo, err := daemon.FindRepoNoGit(w.Path)
		if err == nil {
			var p daemon.Paths
			if p, err = daemon.DefaultPaths(repo); err == nil && p.Socket != paths.Socket {
				err = fmt.Errorf("it would dial %s, not %s", p.Socket, paths.Socket)
			}
		}
		if err != nil {
			r.fail("from %s the hook cannot find the daemon: %v", w.Path, err)
			n = -1
		}
	}
	if n > 0 {
		r.ok("the hook finds the daemon's socket from every worktree (%d)", n)
	}

	p, running := ping(paths)
	if running {
		r.ok("the daemon answers (pid %d, version %s)", p.PID, p.Version)
	} else {
		r.fail("no daemon is running for this repository: run enodia up")
	}
	if running && hookCmd != nil {
		c.checkHookRuns(r, l, paths, hookCmd)
	}
	c.checkMCP(ctx, r, l, running)
	checkConfigLock(r, l.repo.CommonDir)
	c.checkMergeDriver(ctx, r, l.repo.CommonDir)
	return exitOf(r)
}

// checkMCP checks that every worktree's .mcp.json registers Enodia's MCP
// server for this binary, and runs it in each: the handshake, the four
// tools, and a peers call, which answers when the daemon runs and fails
// at once when it does not.
func (c *cli) checkMCP(ctx context.Context, r *report, l layout, running bool) {
	exe, _ := c.executable()
	worked := 0
	for _, dir := range l.mcpTargets() {
		path := filepath.Join(dir, hooks.MCPFile)
		if tracked, err := c.isTracked(ctx, dir, hooks.MCPFile); err == nil && tracked {
			data, _ := os.ReadFile(path)
			if st, _ := hooks.FindMCP(data, exe); !st.Found {
				r.warn("%s is committed and does not register Enodia's MCP server: its tools are missing in %s", path, dir)
				continue
			}
		}
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			r.fail("reading %s: %v", path, err)
			continue
		}
		st, err := hooks.FindMCP(data, exe)
		switch {
		case err != nil:
			r.fail("%s: %v", path, err)
			continue
		case !st.Found:
			r.fail("Enodia's MCP server is not registered for %s (no entry in %s): run enodia install claude-code", dir, path)
			continue
		case !st.Current:
			r.fail("%s registers Enodia's MCP server with %s, not this binary: run enodia install claude-code", path, st.Command)
			continue
		}
		if msg := runMCP(st.Command, dir, running); msg != "" {
			r.fail("Enodia's MCP server in %s: %s", dir, msg)
			continue
		}
		worked++
	}
	if worked > 0 {
		r.ok("Enodia's MCP server is registered and answers in every worktree (%d): claim, who_owns, peers, report_done", worked)
	}
}

// mcpAnswer is the part of an MCP answer doctor reads.
type mcpAnswer struct {
	ID     int `json:"id"`
	Result struct {
		ProtocolVersion string                  `json:"protocolVersion"`
		Tools           []struct{ Name string } `json:"tools"`
		IsError         bool                    `json:"isError"`
	} `json:"result"`
	Error *struct{ Message string } `json:"error"`
}

// runMCP runs `command mcp` in dir as Claude Code would, and returns what
// is wrong with it, or "".
func runMCP(command, dir string, running bool) string {
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"enodia-doctor","version":"0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"peers","arguments":{}}}
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run := exec.CommandContext(ctx, command, hooks.MCPArgs...)
	run.Dir, run.Stdin = dir, strings.NewReader(in)
	out, err := run.Output()
	if err != nil {
		return fmt.Sprintf("it failed to run: %v", err)
	}
	var answers []mcpAnswer
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var a mcpAnswer
		if err := dec.Decode(&a); err != nil {
			return fmt.Sprintf("it answered something that is not JSON: %v", err)
		}
		answers = append(answers, a)
	}
	if len(answers) != 3 || answers[0].Result.ProtocolVersion == "" || len(answers[1].Result.Tools) != 4 {
		return fmt.Sprintf("it did not complete the handshake and list its four tools (%d answers)", len(answers))
	}
	switch {
	case answers[2].Error != nil:
		return "peers failed: " + answers[2].Error.Message
	case running && answers[2].Result.IsError:
		return "peers failed although the daemon runs"
	case !running && !answers[2].Result.IsError:
		return "peers answered with no daemon running"
	}
	return ""
}

func exitOf(r *report) int {
	if r.failed {
		return 1
	}
	return 0
}

// checkClaudeCode reports Claude Code's version, if it is on PATH.
func (c *cli) checkClaudeCode(ctx context.Context, r *report) {
	want := fmt.Sprintf("%d.%d.%d", minClaudeCode[0], minClaudeCode[1], minClaudeCode[2])
	bin, err := exec.LookPath("claude")
	if err != nil {
		r.warn("Claude Code (claude) is not on PATH; the hooks need %s or newer", want)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	got, ok := parseVersion3(string(out))
	switch {
	case err != nil || !ok:
		r.warn("could not read Claude Code's version from %s --version: %v %q", bin, err, strings.TrimSpace(string(out)))
	case versionLess(got, minClaudeCode):
		r.fail("Claude Code %d.%d.%d is too old for the hooks; need %s or newer", got[0], got[1], got[2], want)
	default:
		r.ok("Claude Code %d.%d.%d (need %s+)", got[0], got[1], got[2], want)
	}
}

var version3 = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func parseVersion3(s string) ([3]int, bool) {
	m := version3.FindStringSubmatch(s)
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func versionLess(a, b [3]int) bool { return slices.Compare(a[:], b[:]) < 0 }

// checkHooks reports whether the hooks are installed in every file
// Claude Code reads for this repository, run a binary that exists, and
// are ignored by git. It returns the command the hooks run when they are
// installed and that command exists, so it can be run.
func (c *cli) checkHooks(ctx context.Context, r *report, l layout) []string {
	exe, _ := c.executable()
	var command string
	broken := false
	for _, dir := range l.targets {
		path := filepath.Join(dir, settingsRel)
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			r.fail("cannot read %s: %v", path, err)
			broken = true
			continue
		}
		found, err := hooks.FindInstalled(data, exe)
		if err != nil {
			r.fail("%s: %v", path, err)
			broken = true
			continue
		}
		if len(found) == 0 {
			r.fail("Claude Code hooks are not installed in %s: run enodia install claude-code", path)
			broken = true
			continue
		}
		var missing []string
		for _, e := range hooks.Entries {
			if !slices.ContainsFunc(found, func(f hooks.Installed) bool {
				return f.Current && f.Event == e.Event && f.Matcher == e.Matcher && f.Command == found[0].Command
			}) {
				missing = append(missing, e.Event)
			}
		}
		if len(missing) > 0 || len(found) != len(hooks.Entries) {
			r.fail("the hooks in %s are incomplete or out of date (%s): run enodia install claude-code",
				path, strings.Join(append(missing, fmt.Sprintf("%d found", len(found))), ", "))
			broken = true
		} else {
			r.ok("Claude Code hooks installed in %s", path)
		}
		command = found[0].Command
		if info, err := os.Stat(command); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			r.fail("the hooks run %s, which is missing or not executable: run enodia install claude-code from the enodia you use", command)
			broken, command = true, ""
		} else if exe != "" && command != exe {
			r.warn("the hooks run %s, not this binary (%s)", command, exe)
		}
		ignored, err := c.isIgnored(ctx, dir, settingsRel)
		switch {
		case err != nil:
			r.fail("%v", err)
		case !ignored:
			r.fail("%s is not ignored by git, so it could be committed: run enodia install claude-code", path)
		}
	}
	if l.bare {
		var none []string
		for _, w := range l.wts {
			if w.IsAgent() && !isSubagentWorktree(w.Path) && !slices.Contains(l.targets, w.Path) {
				none = append(none, w.Path)
			}
		}
		if len(none) > 0 {
			r.fail("worktrees with no hooks: %s", strings.Join(none, ", "))
		}
		r.ok("bare repository: each worktree reads its own %s (%d)", settingsRel, len(l.targets))
	}
	if broken || command == "" {
		return nil
	}
	if !l.bare {
		r.ok("%s is ignored by git and reaches sessions in every worktree", settingsRel)
	}
	return append([]string{command}, hooks.HookArgs...)
}

// checkHookRuns runs the installed hook as Claude Code would, from each
// worktree, with a payload no decision is made on (a Bash call), and
// checks the daemon counted the call: the hooks are installed and
// working.
func (c *cli) checkHookRuns(r *report, l layout, paths daemon.Paths, cmd []string) {
	worked := 0
	for _, w := range l.wts {
		if !w.IsAgent() {
			continue
		}
		before, ok := hookCalls(paths)
		if !ok {
			r.fail("could not read the daemon's status")
			return
		}
		payload, _ := json.Marshal(map[string]any{
			"session_id": "enodia-doctor", "hook_event_name": daemon.EventPreToolUse, "tool_name": "Bash",
			"cwd": w.Path, "tool_input": map[string]string{"command": "true"},
		})
		ctx, cancel := context.WithTimeout(context.Background(), doctorHookTimeout)
		run := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
		run.Dir = w.Path
		run.Stdin = bytes.NewReader(payload)
		var out bytes.Buffer
		run.Stdout, run.Stderr = &out, &out
		start := time.Now()
		err := run.Run()
		took := time.Since(start)
		cancel()
		after, _ := hookCalls(paths)
		switch {
		case err != nil:
			r.fail("the installed hook failed in %s: %v %s", w.Path, err, strings.TrimSpace(out.String()))
		case after <= before:
			r.fail("the installed hook ran in %s but never reached the daemon", w.Path)
		default:
			worked++
			if took > 200*time.Millisecond {
				r.warn("the installed hook took %s in %s; Claude Code carries on without it after 200 ms", took.Round(time.Millisecond), w.Path)
			}
		}
	}
	if worked > 0 && !r.failed {
		r.ok("the installed hook reaches the daemon from every worktree (%d)", worked)
	}
}

// hookCalls reads how many hook calls the daemon has answered.
func hookCalls(paths daemon.Paths) (int64, bool) {
	cl, err := daemon.Dial(paths.Socket, dialTimeout)
	if err != nil {
		return 0, false
	}
	defer cl.Close()
	st, err := cl.Status()
	if err != nil {
		return 0, false
	}
	if st.Daemon.Hooks == nil {
		return 0, true
	}
	return st.Daemon.Hooks.Calls, true
}

// checkConfigLock reports the empty read-only .git/config.lock that
// Claude Code's sandbox mounts while a sandboxed command runs: until it
// goes, git config writes fail in every worktree.
func checkConfigLock(r *report, commonDir string) {
	lock := filepath.Join(commonDir, "config.lock")
	info, err := os.Lstat(lock)
	if err != nil {
		return
	}
	if info.Mode().IsRegular() && info.Size() == 0 && info.Mode().Perm()&0o222 == 0 {
		r.warn("%s is an empty read-only file: Claude Code's sandbox puts it there while a sandboxed command runs, "+
			"and git config writes (git push -u, git branch --set-upstream-to) fail in every worktree until it goes. "+
			"If no Claude Code command is running, remove it.", lock)
		return
	}
	r.warn("%s exists: a git command may be writing the config, or one crashed and left it", lock)
}
