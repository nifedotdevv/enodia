//go:build live

package live

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// placeholders are the 22 files Claude Code's Linux sandbox made in the
// hooks spike (run F), while a sandboxed command ran.
var placeholders = []string{".bash_profile", ".bashrc", ".gitconfig", ".gitmodules", ".idea", ".mcp.json", ".profile",
	".ripgreprc", ".vscode", ".zprofile", ".zshrc", ".claude/agents", ".claude/commands", ".claude/hooks", ".claude/launch.json",
	".claude/loop.md", ".claude/output-styles", ".claude/routines", ".claude/scheduled_tasks.json", ".claude/settings.local.json",
	".claude/skills", ".claude/workflows"}

// isoAgent is a project subagent with its own worktree.
const isoAgent = `---
name: iso-writer
description: Writes one file in its own worktree.
tools: Read, Write
isolation: worktree
---
Write the file you are asked to write in your working folder, then stop.
`

// TestParallelSubagentsShareFolder: one headless session in a main
// checkout that is itself an agent (branch work) launches three
// subagents at once: two general-purpose ones sharing the folder, and one
// with its own worktree under .claude/worktrees/. The sandbox is on for
// Bash. Status is read every 150 ms throughout, and must show:
//
//   - the two sharing subagents as separate agents in the same folder;
//   - the second told, at its Read of notes.txt, that the first changed
//     it (the daemon log has the warning; the session quotes it);
//   - the worktree subagent's worktree under the subagent's name;
//   - never a sandbox placeholder or a path under .claude/ in any agent's
//     changes or in an overlap. If the sandbox here cannot make its own
//     placeholders, the test makes the spike's 22 while the subagents
//     work, as the sandbox would.
func TestParallelSubagentsShareFolder(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "notes.txt", "one\ntwo\n")
	r.Write(r.Dir, ".claude/settings.json", `{"sandbox": {"enabled": true, "autoAllowBashIfSandboxed": true, "allowUnsandboxedCommands": false}}`+"\n")
	r.Write(r.Dir, ".claude/agents/iso-writer.md", isoAgent)
	r.Commit(r.Dir, "base")
	r.Run(r.Dir, "checkout", "-q", "-b", "work") // the main checkout is an agent
	main := realDir(t, r.Dir)
	l := newLive(t, r, r.Dir)

	var (
		mu         sync.Mutex
		snaps      int
		bad        []string
		peak       string // status text when the most session agents showed
		peakRows   int
		shared     []string // names of subagents seen together in main's folder
		isoName    string
		realPH     = map[string]bool{}
		planted    []string
		plantStart sync.Once
	)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { // poll status throughout the session
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(150 * time.Millisecond):
			}
			st := l.status()
			mu.Lock()
			snaps++
			rows := 0
			var here []string
			for _, a := range st.Agents {
				for _, c := range a.Changes {
					if strings.HasPrefix(c.Path, ".claude/") || slices.Contains(placeholders, c.Path) {
						bad = append(bad, a.Name+": "+c.Kind+" "+c.Path)
					}
				}
				if a.Session != "" {
					rows++
				}
				if a.Subagent != "" && a.Folder == main && a.Type == "general-purpose" {
					here = append(here, a.Name)
				}
				if strings.HasPrefix(a.Branch, "worktree-agent-") && a.Subagent != "" {
					isoName = a.Name
				}
			}
			for _, o := range st.Overlaps {
				if strings.HasPrefix(o.File, ".claude/") || slices.Contains(placeholders, o.File) {
					bad = append(bad, "overlap "+o.File)
				}
			}
			if len(here) > len(shared) {
				shared = here
			}
			if rows+len(st.Overlaps) > peakRows {
				peakRows, peak = rows+len(st.Overlaps), l.statusText()
			}
			for _, p := range placeholders { // the sandbox's own, if it can run here
				if info, err := os.Lstat(filepath.Join(main, p)); err == nil && info.Mode().IsRegular() && info.Size() == 0 &&
					info.Mode().Perm()&0o222 == 0 && !slices.Contains(planted, p) {
					realPH[p] = true
				}
			}
			start := len(here) > 0 && len(realPH) == 0
			mu.Unlock()
			if start {
				plantStart.Do(func() { // while the subagents work: as a sandboxed command would
					mu.Lock()
					planted = plant(t, main)
					mu.Unlock()
					time.AfterFunc(4*time.Second, func() { unplant(main, planted) })
				})
			}
		}
	}()

	res := l.claude(main, 6*time.Minute,
		"Launch three subagents in parallel, in ONE message with three Agent tool calls, then wait for all three.\n"+
			"Subagent 1 (subagent_type general-purpose): use Write to create src/button.js containing 'export const Button = 1;', "+
			"then use Edit on notes.txt to change 'two' to 'two-A', then run the Bash command 'sleep 6'.\n"+
			"Subagent 2 (subagent_type general-purpose): use Read on notes.txt; while it does not contain 'two-A', Read it again "+
			"(up to 20 times). Then use Write to create src/card.js containing 'export const Card = 1;', then use Edit on notes.txt "+
			"to add a last line 'three-B'. Finally report, word for word, every message starting with 'Enodia:' you were given.\n"+
			"Subagent 3 (subagent_type iso-writer): create iso.txt containing 'isolated' in your working folder.\n"+
			"When all three are done, reply with subagent 2's report, word for word.",
		"Agent", "Read", "Edit(./**)", "Write(./**)", "Bash(sleep:*)")
	time.Sleep(time.Second) // a last status after the session ends
	close(stop)
	<-done
	unplant(main, planted)

	mu.Lock()
	defer mu.Unlock()
	t.Logf("%d status snapshots; sandbox placeholders made by Claude Code: %d %v; planted by the test: %d",
		snaps, len(realPH), keys(realPH), len(planted))
	t.Logf("status while the subagents worked:\n%s", peak)
	logs := l.daemonLog()
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "hook:") && strings.Contains(line, "notes.txt") {
			t.Log("daemon log: " + line)
		}
	}

	if len(shared) < 2 {
		t.Errorf("status never showed two subagents in the main checkout's folder at once (most: %v)", shared)
	}
	if len(bad) > 0 {
		t.Errorf("Claude Code's files reached status: %v", bad)
	}
	if !regexp.MustCompile(`hook: [^ ]+/a[0-9a-f]+ \(agent "work"\) PreToolUse Read "notes.txt": .*-> warn`).MatchString(logs) {
		t.Errorf("no subagent was warned at its Read of notes.txt; daemon log:\n%s", logs)
	}
	if !strings.Contains(res, "is also changing notes.txt") {
		t.Errorf("the session does not quote the notice about notes.txt:\n%s", res)
	}
	if !strings.HasPrefix(isoName, "iso-writer #") {
		t.Errorf("the worktree subagent's worktree was never shown under its name (got %q)", isoName)
	}
}

// plant makes the placeholders that do not exist in dir, as the sandbox
// does, and returns them.
func plant(t *testing.T, dir string) []string {
	var made []string
	for _, p := range placeholders {
		path := filepath.Join(dir, p)
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		os.MkdirAll(filepath.Dir(path), 0o755)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o444)
		if err != nil {
			t.Logf("planting %s: %v", p, err)
			continue
		}
		f.Close()
		made = append(made, p)
	}
	return made
}

func unplant(dir string, made []string) {
	for _, p := range made {
		os.Remove(filepath.Join(dir, p))
	}
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func realDir(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
