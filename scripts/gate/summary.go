package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

// Warning is one hook call the daemon warned or blocked, from its log,
// joined with the transcript: what the agent did with the files it was
// told about.
type Warning struct {
	Time     string   `json:"time"`
	Agent    string   `json:"agent"` // section, or agent ID
	Event    string   `json:"event"`
	Tool     string   `json:"tool,omitempty"`
	File     string   `json:"file,omitempty"` // the file the hooked call named
	Files    []string `json:"files"`          // the files the facts were about
	Decision string   `json:"decision"`       // warn or block
	Line     string   `json:"line"`
	// For each fact file the agent changed afterwards: whether it read
	// that file (in the warned call itself, or after it) before the change.
	ThenChanged []string `json:"then_changed"`
	ReadFirst   []string `json:"read_first"`
}

// Summary is one run's numbers, saved as summary.json.
type Summary struct {
	Run        RunInfo           `json:"run"`
	Check      Result            `json:"check"`
	Subagents  int               `json:"subagents"`
	Counters   *daemon.Counters  `json:"counters,omitempty"` // Enodia's, from the final status
	Hooks      *daemon.HookStats `json:"hooks,omitempty"`
	Conflicts  *int              `json:"conflicts,omitempty"` // Enodia's merge-checked conflicts at the end
	Messages   int               `json:"enodia_messages"`     // hook outputs from Enodia the session received
	Denies     int               `json:"enodia_denies"`       // of those, blocks
	Warnings   []Warning         `json:"warnings"`
	Collisions Collisions        `json:"collisions"`
	MCP        map[string]int    `json:"mcp_calls"`
	Denied     map[string]int    `json:"denied"`
	Calls      int               `json:"tool_calls"`
	Usage      *Usage            `json:"usage,omitempty"` // tokens and cost
	// HookLatency: every hook call's time as Claude Code saw it.
	HookLatency *Latency `json:"hook_latency,omitempty"`
	// Integration: the worktree arm's merges.
	Integration *Integration `json:"integration,omitempty"`
	Overhead    *Overhead    `json:"overhead,omitempty"`
}

// Overhead is how much work a run took, to set beside its pass rate:
// what Enodia's warnings and claims cost the agents in calls and time.
type Overhead struct {
	ToolCalls int `json:"tool_calls"` // every tool call, the main thread's included
	Reads     int `json:"reads"`      // Read calls (a file read through Bash is a Bash call)
	// WarningsDelivered: Enodia's warnings the session received as
	// context; blocks are counted apart (enodia_denies).
	WarningsDelivered int     `json:"warnings_delivered"`
	WallSeconds       float64 `json:"wall_seconds"` // the session's wall time
}

// hookLine is a daemon log line for a hook call:
// "<date> <time> enodia: hook: <session>/<agent> (agent "x") <event> [<source>] [<tool>] ["<file>"][: facts] -> <decision> (enforce e)".
var (
	hookLine = regexp.MustCompile(`^(\S+ \S+) enodia: hook: [^/ ]+/(\S+)(?: \(agent "(?:[^"\\]|\\.)*"\))? (\w+)(.*) -> (\w+) \(enforce \w+\)$`)
	quoted   = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	factFile = regexp.MustCompile(`"((?:[^"\\]|\\.)*)": [^;]*$`)
)

// parseWarnings reads the daemon log's warn and block lines.
func parseWarnings(log io.Reader) []Warning {
	var ws []Warning
	sc := bufio.NewScanner(log)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		m := hookLine.FindStringSubmatch(sc.Text())
		if m == nil || (m[5] != "warn" && m[5] != "block") {
			continue
		}
		w := Warning{Time: m[1], Agent: m[2], Event: m[3], Decision: m[5], Line: sc.Text()}
		rest := m[4]
		head, facts, _ := strings.Cut(rest, ": ")
		if f := quoted.FindStringSubmatch(head); f != nil {
			w.File, _ = strconv.Unquote(`"` + f[1] + `"`)
			head = head[:strings.Index(head, `"`)]
		}
		if fields := strings.Fields(head); len(fields) > 0 {
			w.Tool = fields[len(fields)-1]
		}
		for _, fact := range strings.Split(facts, "; ") {
			if f := factFile.FindStringSubmatch(fact); f != nil {
				if s, err := strconv.Unquote(`"` + f[1] + `"`); err == nil && !contains(w.Files, s) {
					w.Files = append(w.Files, s)
				}
			}
		}
		ws = append(ws, w)
	}
	return ws
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// follow joins each warning with the agent's calls: the warned call is
// the agent's next call of that tool on that file not yet matched; what
// it did afterwards decides ThenChanged and ReadFirst.
func follow(ws []Warning, t *Transcript) {
	used := map[*Call]bool{}
	for i := range ws {
		w := &ws[i]
		var mine []*Call
		for _, c := range t.Calls {
			if c.Agent == w.Agent {
				mine = append(mine, c)
			}
		}
		at := -1
		for j, c := range mine {
			if !used[c] && c.Tool == w.Tool && c.File == w.File {
				at, used[c] = j, true
				break
			}
		}
		if at < 0 {
			continue
		}
		for _, f := range w.Files {
			read := mine[at].Tool == "Read" && mine[at].File == f
			for _, c := range mine[at+1:] {
				if c.File != f || c.Error != "" {
					continue
				}
				if c.Tool == "Read" {
					read = true
				}
				if changes(c.Tool) {
					w.ThenChanged = append(w.ThenChanged, f)
					if read {
						w.ReadFirst = append(w.ReadFirst, f)
					}
					break
				}
			}
		}
	}
	for i := range ws {
		ws[i].Agent = t.Name(ws[i].Agent)
	}
}

// Summarize reads a run's folder and writes summary.json into it.
func Summarize(out string) (Summary, error) {
	var s Summary
	out, err := filepath.Abs(out) // the transcript's paths are absolute
	if err != nil {
		return s, err
	}
	readJSON := func(name string, v any) error {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			return err
		}
		return json.Unmarshal(data, v)
	}
	if err := readJSON("run.json", &s.Run); err != nil {
		return s, err
	}
	readJSON("check.json", &s.Check)
	var in Integration
	if readJSON("integration.json", &in) == nil {
		s.Integration = &in
	}
	f, err := os.Open(filepath.Join(out, "transcript.jsonl"))
	if err != nil {
		return s, err
	}
	defer f.Close()
	task, err := FindTask(cmp.Or(s.Run.Task, "landing"))
	if err != nil {
		return s, err
	}
	t, err := ReadTranscript(f, filepath.Join(out, "repo"), task.Parts)
	if err != nil {
		return s, err
	}
	s.Subagents, s.Calls, s.Denied, s.Usage = len(t.Agents), len(t.Calls), t.Denied, t.Usage
	if len(t.HookTimes) > 0 {
		l := latency(t.HookTimes)
		s.HookLatency = &l
	}
	s.Collisions = t.Collisions()
	s.MCP = map[string]int{}
	for _, c := range t.Calls {
		if strings.HasPrefix(c.Tool, daemon.MCPToolPrefix) {
			s.MCP[strings.TrimPrefix(c.Tool, daemon.MCPToolPrefix)]++
		}
	}
	o := Overhead{ToolCalls: len(t.Calls), WallSeconds: s.Run.Seconds}
	for _, c := range t.Calls {
		if c.Tool == "Read" {
			o.Reads++
		}
	}
	for _, h := range t.Hooks {
		if strings.Contains(h.Context, "Enodia") || strings.Contains(h.Deny, "Enodia") {
			s.Messages++
		}
		if h.Deny != "" {
			s.Denies++
		} else if strings.Contains(h.Context, "Enodia") {
			o.WarningsDelivered++
		}
	}
	s.Overhead = &o
	if s.Run.Enodia {
		var st daemon.Status
		if readJSON("status-final.json", &st) == nil {
			c := st.Daemon.Counters
			s.Counters, s.Hooks = &c, st.Daemon.Hooks
			n := len(st.Conflicts)
			s.Conflicts = &n
		}
		if log, err := os.Open(filepath.Join(out, "daemon.log")); err == nil {
			s.Warnings = parseWarnings(log)
			log.Close()
			follow(s.Warnings, t)
		}
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	return s, os.WriteFile(filepath.Join(out, "summary.json"), append(data, '\n'), 0o644)
}

// printSummary writes a run's numbers in words.
func printSummary(w io.Writer, s Summary) {
	fmt.Fprintf(w, "%s: Enodia %v, %s, %.0f s, %d subagents, %d tool calls\n", cmp.Or(s.Run.Task, "landing"), s.Run.Enodia, s.Run.Model, s.Run.Seconds, s.Subagents, s.Calls)
	if u := s.Usage; u != nil {
		fmt.Fprintf(w, "Tokens: %d in all (%d input, %d output, %d cache reads, %d cache writes), $%.4f\n",
			u.Total(), u.Input, u.Output, u.CacheRead, u.CacheCreation, u.CostUSD)
	}
	if s.Counters != nil {
		fmt.Fprintf(w, "Enodia: %d warnings, %d blocks, %d retries, %d edits after a warning; %d messages in the transcript\n",
			s.Counters.Warnings, s.Counters.Blocks, s.Counters.Retries, s.Counters.EditsAfterWarning, s.Messages)
	}
	files := make([]string, 0, len(s.Collisions.SharedFiles))
	for f := range s.Collisions.SharedFiles {
		files = append(files, f)
	}
	sort.Strings(files)
	fmt.Fprintf(w, "Collisions: %d files changed by more than one subagent %v, %d overwrites, %d failed edits\n",
		len(files), files, len(s.Collisions.Overwrites), len(s.Collisions.FailedEdits))
	for _, wn := range s.Warnings {
		fmt.Fprintf(w, "  %s %s %s %s %s about %v; then changed %v, read first %v\n", wn.Time, wn.Agent, wn.Decision, wn.Tool, wn.File, wn.Files, wn.ThenChanged, wn.ReadFirst)
	}
	if in := s.Integration; in != nil {
		fmt.Fprintf(w, "Worktrees: %d, %d merged, %d with conflicts %v, %d unchanged\n", len(in.Worktrees), len(in.Merged), len(in.Conflicts), in.Conflicts, len(in.Unchanged))
	}
	printCheck(w, s.Check)
}
