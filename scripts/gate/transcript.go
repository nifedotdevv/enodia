package main

import (
	"bufio"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// Call is one tool call in a session, with its result.
type Call struct {
	ID    string `json:"id"`
	Agent string `json:"agent"` // the subagent's agent_id; "" for the main thread
	Tool  string `json:"tool"`
	File  string `json:"file,omitempty"` // relative to the repository, for file tools
	Done  bool   `json:"done"`           // a result came back
	Error string `json:"error,omitempty"`
	Seq   int    `json:"seq"` // the result's position in the stream: the order the calls finished
}

// Agent is one subagent of the session.
type Agent struct {
	ID          string `json:"id"`
	Description string `json:"description"` // its launch description: kept in the scratch folder only
	Part        string `json:"part"`        // which of the task's parts it was given, from the description
}

// HookOutput is what one hook call printed, as Claude Code reports it.
type HookOutput struct {
	Name    string `json:"name"` // e.g. "PreToolUse:Read"
	Context string `json:"context,omitempty"`
	Deny    string `json:"deny,omitempty"`
}

// Transcript is a session read from Claude Code's stream-json output.
type Transcript struct {
	Agents []Agent        `json:"agents"`
	Calls  []*Call        `json:"calls"`  // in the order they were made
	Hooks  []HookOutput   `json:"hooks"`  // only hook calls that printed something
	Denied map[string]int `json:"denied"` // tool calls Claude Code's permissions refused, by tool
	Result string         `json:"result"` // the main thread's final reply
	Usage  *Usage         `json:"usage,omitempty"`
	// HookTimes: each hook call's time as Claude Code saw it, from
	// hook_started to hook_response (written_at, to the millisecond).
	HookTimes []HookTime `json:"hook_times,omitempty"`
}

// HookTime is one hook call's time, start to response, in milliseconds.
type HookTime struct {
	Name string  `json:"name"`
	Ms   float64 `json:"ms"`
	At   string  `json:"at"` // when it started
}

// Usage is a session's tokens and cost, subagents included, as the last
// result message gives them (each result message carries the totals so
// far). CostUSD is Claude Code's own figure at list price.
type Usage struct {
	Input         int64    `json:"input_tokens"`
	Output        int64    `json:"output_tokens"`
	CacheRead     int64    `json:"cache_read_input_tokens"`
	CacheCreation int64    `json:"cache_creation_input_tokens"`
	CostUSD       float64  `json:"cost_usd"`
	Models        []string `json:"models"`
	Turns         int      `json:"turns"` // the last result's turns: the main thread's last reply
}

// Total is every token processed: input, output and cache.
func (u Usage) Total() int64 { return u.Input + u.Output + u.CacheRead + u.CacheCreation }

// readUsage reads a result message's modelUsage.
func readUsage(line []byte) *Usage {
	var m struct {
		Cost   float64 `json:"total_cost_usd"`
		Turns  int     `json:"num_turns"`
		Models map[string]struct {
			Input         int64   `json:"inputTokens"`
			Output        int64   `json:"outputTokens"`
			CacheRead     int64   `json:"cacheReadInputTokens"`
			CacheCreation int64   `json:"cacheCreationInputTokens"`
			Cost          float64 `json:"costUSD"`
		} `json:"modelUsage"`
	}
	if json.Unmarshal(line, &m) != nil || len(m.Models) == 0 {
		return nil
	}
	u := &Usage{CostUSD: m.Cost, Turns: m.Turns}
	for name, mu := range m.Models {
		u.Models = append(u.Models, name)
		u.Input += mu.Input
		u.Output += mu.Output
		u.CacheRead += mu.CacheRead
		u.CacheCreation += mu.CacheCreation
	}
	sort.Strings(u.Models)
	return u
}

// fileTools are the tools whose file_path names a file.
var fileTools = map[string]bool{"Read": true, "Edit": true, "MultiEdit": true, "Write": true, "NotebookEdit": true}

// changes reports whether a tool changes the file it names.
func changes(tool string) bool {
	return tool == "Edit" || tool == "MultiEdit" || tool == "Write" || tool == "NotebookEdit"
}

// ReadTranscript reads a stream-json session whose folder is repo, of a
// task split into parts.
func ReadTranscript(r io.Reader, repo string, parts []string) (*Transcript, error) {
	t := &Transcript{Denied: map[string]int{}}
	byID := map[string]*Call{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	seq := 0
	started := map[string]time.Time{} // hook_id -> hook_started's written_at
	for sc.Scan() {
		var m struct {
			Type        string          `json:"type"`
			Subtype     string          `json:"subtype"`
			AgentID     string          `json:"agent_id"`
			TaskID      string          `json:"task_id"`
			Description string          `json:"description"`
			ToolName    string          `json:"tool_name"`
			HookName    string          `json:"hook_name"`
			HookID      string          `json:"hook_id"`
			WrittenAt   time.Time       `json:"written_at"`
			Output      string          `json:"output"`
			Result      string          `json:"result"`
			Message     json.RawMessage `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Type == "system" && m.Subtype == "hook_started" && m.HookID != "" && !m.WrittenAt.IsZero() {
			started[m.HookID] = m.WrittenAt
		}
		if m.Type == "system" && m.Subtype == "hook_response" && !m.WrittenAt.IsZero() {
			if at, ok := started[m.HookID]; ok {
				t.HookTimes = append(t.HookTimes, HookTime{Name: m.HookName, Ms: float64(m.WrittenAt.Sub(at).Microseconds()) / 1000, At: at.Format(time.RFC3339Nano)})
				delete(started, m.HookID)
			}
		}
		switch {
		case m.Type == "system" && m.Subtype == "task_started":
			t.Agents = append(t.Agents, Agent{ID: m.TaskID, Description: m.Description, Part: partOf(parts, m.Description)})
		case m.Type == "system" && m.Subtype == "permission_denied":
			t.Denied[m.ToolName]++
		case m.Type == "system" && m.Subtype == "hook_response" && strings.TrimSpace(m.Output) != "":
			var o struct {
				Out struct {
					Context string `json:"additionalContext"`
					Reason  string `json:"permissionDecisionReason"`
					Perm    string `json:"permissionDecision"`
				} `json:"hookSpecificOutput"`
			}
			if json.Unmarshal([]byte(m.Output), &o) == nil {
				h := HookOutput{Name: m.HookName, Context: o.Out.Context}
				if o.Out.Perm == "deny" {
					h.Deny = o.Out.Reason
				}
				t.Hooks = append(t.Hooks, h)
			}
		case m.Type == "result":
			t.Result = m.Result
			if u := readUsage(sc.Bytes()); u != nil {
				t.Usage = u
			}
		case m.Type == "assistant" || m.Type == "user":
			var msg struct {
				Content []struct {
					Type      string          `json:"type"`
					ID        string          `json:"id"`
					Name      string          `json:"name"`
					Input     json.RawMessage `json:"input"`
					ToolUseID string          `json:"tool_use_id"`
					IsError   bool            `json:"is_error"`
					Content   json.RawMessage `json:"content"`
				} `json:"content"`
			}
			if json.Unmarshal(m.Message, &msg) != nil {
				continue
			}
			for _, b := range msg.Content {
				switch b.Type {
				case "tool_use":
					c := &Call{ID: b.ID, Agent: m.AgentID, Tool: b.Name}
					if fileTools[b.Name] {
						var in struct {
							Path string `json:"file_path"`
						}
						json.Unmarshal(b.Input, &in)
						c.File = relPath(repo, in.Path)
					}
					byID[b.ID] = c
					t.Calls = append(t.Calls, c)
				case "tool_result":
					c := byID[b.ToolUseID]
					if c == nil || c.Done {
						continue
					}
					seq++
					c.Done, c.Seq = true, seq
					if b.IsError {
						c.Error = resultText(b.Content)
						if c.Error == "" {
							c.Error = "error"
						}
					}
				}
			}
		}
	}
	return t, sc.Err()
}

// resultText is a tool result's text, from a string or text blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct{ Text string }
	json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

func relPath(repo, path string) string {
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		return filepath.ToSlash(filepath.Clean(path))
	}
	if rel, err := filepath.Rel(repo, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return path
}

// partOf finds which part a launch description names.
func partOf(parts []string, desc string) string {
	d := strings.ToLower(desc)
	for _, s := range parts {
		if strings.Contains(d, s) {
			return s
		}
	}
	return ""
}

// Name is how a subagent is shown: its part, or its ID.
func (t *Transcript) Name(agent string) string {
	if agent == "" {
		return "main thread"
	}
	for _, a := range t.Agents {
		if a.ID == agent && a.Part != "" {
			return a.Part
		}
	}
	return agent
}

// Collisions are the ways subagents got in each other's way, from the
// transcript alone, so a run without Enodia can be measured the same way.
type Collisions struct {
	// SharedFiles: each file more than one subagent changed, with who; in
	// separate worktrees too (each worktree's copy counts as the file).
	SharedFiles map[string][]string `json:"shared_files"`
	// Overwrites: a Write that replaced a file another subagent had
	// changed, by a subagent that had not read it since that change.
	Overwrites []string `json:"overwrites"`
	// FailedEdits: Edits that failed, e.g. because a sibling changed the
	// text they meant to replace.
	FailedEdits []string `json:"failed_edits"`
}

// Collisions walks the file calls in the order they finished.
func (t *Transcript) Collisions() Collisions {
	co := Collisions{SharedFiles: map[string][]string{}}
	calls := []*Call{}
	for _, c := range t.Calls {
		if c.Done && c.File != "" && c.Agent != "" {
			calls = append(calls, c)
		}
	}
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].Seq < calls[j].Seq })
	lastChange := map[string]*Call{}  // file -> the last successful change
	readSince := map[[2]string]bool{} // (agent, file) -> read since the last change by someone else
	for _, c := range calls {
		key := [2]string{c.Agent, c.File}
		switch {
		case c.Error != "":
			if changes(c.Tool) {
				co.FailedEdits = append(co.FailedEdits, t.Name(c.Agent)+" "+c.Tool+" "+c.File)
			}
		case c.Tool == "Read":
			readSince[key] = true
		case changes(c.Tool):
			if prev := lastChange[c.File]; prev != nil && prev.Agent != c.Agent && c.Tool == "Write" && !readSince[key] {
				co.Overwrites = append(co.Overwrites, t.Name(c.Agent)+" replaced "+c.File+" after "+t.Name(prev.Agent)+" changed it, without reading it again")
			}
			if who := co.SharedFiles[baseFile(c.File)]; !slices.Contains(who, t.Name(c.Agent)) {
				co.SharedFiles[baseFile(c.File)] = append(who, t.Name(c.Agent))
			}
			lastChange[c.File] = c
			for k := range readSince {
				if k[1] == c.File && k[0] != c.Agent {
					delete(readSince, k)
				}
			}
			readSince[key] = true // it knows what it wrote
		}
	}
	for f, who := range co.SharedFiles {
		if len(who) < 2 {
			delete(co.SharedFiles, f)
		}
	}
	return co
}
