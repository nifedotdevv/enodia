package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

// Tools are the only tools the session may use; with Enodia, its four
// MCP tools too.
var Tools = []string{"Agent", "Read", "Glob", "Grep", "Edit(./**)", "Write(./**)"}

// Bash is in neither list: Claude Code runs read-only commands (cat,
// grep, ls) without asking and refuses every other command in -p, so
// agents read through Bash as they do anywhere, and those reads meet
// Enodia's Bash hook; nothing else they run gets through.

// MCPTools are Enodia's MCP tools, allowed when Enodia is installed.
var MCPTools = []string{"mcp__enodia__claim", "mcp__enodia__who_owns", "mcp__enodia__peers", "mcp__enodia__report_done"}

// RunInfo describes one run, saved as run.json.
type RunInfo struct {
	Task        string    `json:"task,omitempty"` // "" in runs from before tasks: landing
	Arm         string    `json:"arm,omitempty"`  // one of Arms; "" in runs from before arms
	Enodia      bool      `json:"enodia"`
	Enforce     string    `json:"enforce,omitempty"` // enodia.enforce, with Enodia
	Model       string    `json:"model"`
	Claude      string    `json:"claude_version"`
	Started     time.Time `json:"started"`
	Seconds     float64   `json:"seconds"`
	ExitCode    int       `json:"exit_code"`
	TimedOut    bool      `json:"timed_out,omitempty"`
	Tools       []string  `json:"tools"`
	Prompt      string    `json:"prompt"`
	DaemonRSSKB int64     `json:"daemon_rss_kb,omitempty"` // at the end of the session
	Snapshots   int       `json:"status_snapshots,omitempty"`
}

// runner holds one run's folders and environments.
type runner struct {
	out, repo     string
	bin, claude   string
	env, claudeEn []string
	log           io.Writer
}

func (r *runner) enodia(args ...string) (string, error) {
	cmd := exec.Command(r.bin, args...)
	cmd.Dir, cmd.Env = r.repo, r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("enodia %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out), nil
}

func (r *runner) status() (daemon.Status, []byte, bool) {
	cmd := exec.Command(r.bin, "status", "--json")
	cmd.Dir, cmd.Env = r.repo, r.env
	out, _ := cmd.Output()
	var st daemon.Status
	if json.Unmarshal(out, &st) != nil {
		return st, nil, false
	}
	return st, out, true
}

func (r *runner) save(name string, data []byte) {
	if err := os.WriteFile(filepath.Join(r.out, name), data, 0o644); err != nil {
		fmt.Fprintln(r.log, "gate:", err)
	}
}

func (r *runner) saveJSON(name string, v any) {
	data, _ := json.MarshalIndent(v, "", "  ")
	r.save(name, append(data, '\n'))
}

// Run does one run of the task in one arm into out, a new folder:
// setup, Enodia (in the arms that have it), the session, the worktrees
// merged (in the worktree arms) and the end state. It keeps everything in out.
func Run(out, bin, model string, task *Task, arm string, timeout time.Duration, log io.Writer) (RunInfo, error) {
	without, worktrees := !armEnodia(arm), strings.HasPrefix(arm, "worktree")
	agent := "general-purpose"
	if worktrees {
		agent = AgentType
	}
	prompt := task.Prompt(agent, worktrees)
	info := RunInfo{Task: task.Name, Arm: arm, Enodia: !without, Model: model, Prompt: prompt, Tools: append([]string{}, Tools...)}
	claude, err := exec.LookPath("claude")
	if err != nil {
		return info, fmt.Errorf("claude is not on PATH")
	}
	if _, err := os.Stat(out); err == nil {
		return info, fmt.Errorf("%s already exists", out)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return info, err
	}
	// The socket's folder: short, since socket paths have a length limit.
	runtime, err := os.MkdirTemp("", "enodia-gate-")
	if err != nil {
		return info, err
	}
	defer os.RemoveAll(runtime)
	env, err := gitEnv(out)
	if err != nil {
		return info, err
	}
	env = append(env, "XDG_RUNTIME_DIR="+runtime, "XDG_STATE_HOME="+filepath.Join(out, "state"))
	home, err := os.UserHomeDir()
	if err != nil {
		return info, err
	}
	r := &runner{out: out, repo: filepath.Join(out, "repo"), bin: bin, claude: claude, env: env, log: log}
	// Claude Code gets the real HOME only to find its sign-in; git keeps
	// the isolated config, and --setting-sources leaves out user settings.
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != "HOME" && k != "XDG_CONFIG_HOME" {
			r.claudeEn = append(r.claudeEn, kv)
		}
	}
	r.claudeEn = append(r.claudeEn, "HOME="+home)
	if err := Setup(r.repo, task, env, worktrees); err != nil {
		return info, err
	}
	if v, err := exec.Command(claude, "--version").Output(); err == nil {
		info.Claude = strings.TrimSpace(string(v))
	}

	args := []string{"-p", prompt, "--setting-sources", "project,local", "--model", model,
		"--output-format", "stream-json", "--verbose", "--include-hook-events", "--strict-mcp-config"}
	if !without {
		info.Enforce = armEnforce(arm)
		if _, err := git(r.repo, env, "config", "enodia.enforce", info.Enforce); err != nil {
			return info, err
		}
		installed, err := r.enodia("install", "claude-code")
		r.save("install.txt", []byte(installed))
		if err != nil {
			return info, err
		}
		if worktrees {
			// Opt in to the merge driver: the merges afterwards run it.
			driver, err := r.enodia("install", "merge-driver")
			r.save("install.txt", []byte(installed+driver))
			if err != nil {
				return info, err
			}
		}
		if _, err := r.enodia("up"); err != nil {
			return info, err
		}
		defer r.enodia("down")
		args = append(args, "--mcp-config", filepath.Join(r.repo, ".mcp.json"))
		info.Tools = append(info.Tools, MCPTools...)
	}
	args = append(args, "--allowedTools", strings.Join(info.Tools, " "))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	transcript, err := os.Create(filepath.Join(out, "transcript.jsonl"))
	if err != nil {
		return info, err
	}
	defer transcript.Close()
	var errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = r.repo, r.claudeEn, strings.NewReader("")
	cmd.Stdout, cmd.Stderr = transcript, &errOut

	// Status throughout, with Enodia: every change, and the last row
	// seen for each agent (a session's agents go at SessionEnd).
	var wg sync.WaitGroup
	done := make(chan struct{})
	last := map[string]daemon.AgentStatus{}
	var peak []byte
	if !without {
		timeline, err := os.Create(filepath.Join(out, "status-timeline.jsonl"))
		if err != nil {
			return info, err
		}
		defer timeline.Close()
		wg.Add(1)
		go func() {
			defer wg.Done()
			prev, peakRows := "", 0
			for {
				select {
				case <-done:
					return
				case <-time.After(250 * time.Millisecond):
				}
				st, raw, ok := r.status()
				if !ok {
					continue
				}
				key, _ := json.Marshal([]any{st.Agents, st.Conflicts, st.Claims, st.Overlaps, st.Daemon.Counters})
				if string(key) == prev {
					continue
				}
				prev = string(key)
				info.Snapshots++
				var line bytes.Buffer // one JSON object per line
				json.Compact(&line, raw)
				fmt.Fprintf(timeline, "{\"at\":%q,\"status\":%s}\n", time.Now().Format(time.RFC3339Nano), line.Bytes())
				rows := 0
				for _, a := range st.Agents {
					last[a.ID] = a
					if a.Session != "" {
						rows++
					}
				}
				if rows > peakRows {
					peakRows = rows
					cmd := exec.Command(r.bin, "status")
					cmd.Dir, cmd.Env = r.repo, r.env
					peak, _ = cmd.Output()
				}
			}
		}()
	}

	fmt.Fprintf(log, "gate: running the %s session in %s (arm %s, %s)\n", task.Name, r.repo, arm, model)
	info.Started = time.Now()
	err = cmd.Run()
	info.Seconds = time.Since(info.Started).Seconds()
	close(done)
	wg.Wait()
	r.save("claude-stderr.txt", errOut.Bytes())
	if ctx.Err() == context.DeadlineExceeded {
		info.TimedOut = true
	}
	if exit, ok := err.(*exec.ExitError); ok {
		info.ExitCode = exit.ExitCode()
	} else if err != nil {
		return info, err
	}

	if !without {
		st, raw, ok := r.status()
		if ok {
			r.save("status-final.json", raw)
			cmd := exec.Command(r.bin, "status")
			cmd.Dir, cmd.Env = r.repo, r.env
			text, _ := cmd.Output()
			r.save("status-final.txt", text)
			if rss, err := exec.Command("ps", "-o", "rss=", "-p", fmt.Sprint(st.Daemon.PID)).Output(); err == nil {
				fmt.Sscan(strings.TrimSpace(string(rss)), &info.DaemonRSSKB)
			}
		}
		r.save("status-peak.txt", peak)
		r.saveJSON("agents.json", last)
		r.enodia("down")
		if logs, _ := filepath.Glob(filepath.Join(out, "state", "enodia", "*", "daemon.log")); len(logs) == 1 {
			data, _ := os.ReadFile(logs[0])
			r.save("daemon.log", data)
		}
	}
	files, _ := git(r.repo, env, "status", "--porcelain=v1", "--untracked-files=all", "--ignored")
	r.save("files.txt", []byte(files))
	if worktrees {
		r.saveJSON("integration.json", integrate(r.repo, env, task.Merged))
	}
	r.saveJSON("check.json", task.Check(r.repo))
	r.saveJSON("run.json", info)
	return info, nil
}
