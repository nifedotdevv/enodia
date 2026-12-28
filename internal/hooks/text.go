package hooks

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

// What the hook says is built here, from the daemon's structured facts
// alone: agent names, branches, worktrees, paths, kinds and times. No
// other agent's text ever reaches an agent's context. Every name and path
// is capped and, if it holds anything but plain path characters, quoted
// with its control characters escaped, so a branch or file name cannot
// add lines or pass for instructions. The text is plain facts: Claude
// Code's docs warn that text framed as system orders can trip the
// model's prompt-injection defences.

// Caps, in characters, on each name and path in the text.
const (
	maxName     = 48
	maxPath     = 160
	maxWorktree = 80
	// maxLines is the most lines a warning or block has, past the first
	// line of a block.
	maxLines = 3
	// maxConflicts is the most conflicts one block reason names.
	maxConflicts = 3
)

// hookOutput is Claude Code's JSON for a hook that adds context or
// denies a tool call. The hook never answers allow or ask: allow would
// skip the user's permission prompts, and ask in a headless session
// denies every later approval in it.
type hookOutput struct {
	HookSpecificOutput hookSpecific `json:"hookSpecificOutput"`
}

type hookSpecific struct {
	HookEventName            string `json:"hookEventName"`
	AdditionalContext        string `json:"additionalContext,omitempty"`
	PermissionDecision       string `json:"permissionDecision,omitempty"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
}

// Output returns what the hook prints for the daemon's answer to a call
// for event: Claude Code's JSON, or nothing.
func Output(event string, ans daemon.CheckEdit, now time.Time) []byte {
	var out hookSpecific
	switch {
	case ans.Decision == daemon.DecisionWarn && (event == daemon.EventSessionStart || event == daemon.EventSubagentStart) && len(ans.Roster) > 0:
		out = hookSpecific{HookEventName: event, AdditionalContext: RosterText(ans.Roster, now)}
	case ans.Decision == daemon.DecisionWarn && event == daemon.EventPreToolUse && len(ans.Facts) > 0:
		out = hookSpecific{HookEventName: event, AdditionalContext: WarningText(ans.Facts, now)}
	case ans.Decision == daemon.DecisionBlock && event == daemon.EventPreToolUse && hasBlocking(ans.Facts):
		out = hookSpecific{HookEventName: event, PermissionDecision: "deny",
			PermissionDecisionReason: BlockText(ans.Facts, ans.Enforce == "strict", now)}
	default:
		return nil
	}
	data, err := json.Marshal(hookOutput{out})
	if err != nil {
		return nil
	}
	return append(data, '\n')
}

// hasBlocking reports whether facts hold one a block is said for: a
// conflict, an unread change or an add/add.
func hasBlocking(facts []daemon.Fact) bool {
	for _, f := range facts {
		switch f.Kind {
		case daemon.FactConflict, daemon.FactUnread, daemon.FactAddAdd:
			return true
		}
	}
	return false
}

// WarningText is a warning: one line per fact, conflicts first, at most
// maxLines lines.
func WarningText(facts []daemon.Fact, now time.Time) string {
	lines := factLines(facts, now)
	return strings.Join(capLines(lines, facts), "\n")
}

// BlockText is a block's reason: the conflicts, re-checked just now, then
// any other facts the agent hadn't been told, then what happens next.
func BlockText(facts []daemon.Fact, strict bool, now time.Time) string {
	var conflicts, others []daemon.Fact
	for _, f := range facts {
		if f.Kind == daemon.FactConflict {
			conflicts = append(conflicts, f)
		} else {
			others = append(others, f)
		}
	}
	if len(conflicts) == 0 {
		for _, f := range others {
			if f.Kind == daemon.FactUnread {
				return unreadBlockText(f, others, strict, now)
			}
		}
		for _, f := range others {
			if f.Kind == daemon.FactAddAdd {
				return addAddBlockText(f, others, strict, now)
			}
		}
	}
	file := ""
	if len(conflicts) > 0 {
		file = conflicts[0].File
	}
	var with []string
	for i, f := range conflicts {
		if i == maxConflicts {
			with = append(with, fmt.Sprintf("%d more", len(conflicts)-maxConflicts))
			break
		}
		with = append(with, conflictWith(f))
	}
	first := "Enodia blocked this edit once: "
	next := "Retrying the edit will go through."
	if strict {
		first = "Enodia blocked this edit: "
		next = "Edits to this file are blocked while the conflict lasts (enodia.enforce=strict)."
	}
	first += "your changes to " + path(file) + " conflict with " + strings.Join(with, " and with ") + "."
	lines := capLines(factLines(others, now), others)
	if len(lines) == 0 {
		return first + " " + next
	}
	return first + "\n" + strings.Join(lines, "\n") + "\n" + next
}

// unreadBlockText is the reason for blocking a Write over a sibling's
// change the writer hasn't read: who changed the file, then any other
// facts (less the sibling's own change to it, said already), then what
// to do.
func unreadBlockText(u daemon.Fact, facts []daemon.Fact, strict bool, now time.Time) string {
	first := "Enodia blocked this write once: "
	next := "Read the file first, then write it again; retrying the write will go through."
	if strict {
		first = "Enodia blocked this write: "
		next = "Read the file first: writes that replace it are blocked until you have read it (enodia.enforce=strict)."
	}
	first += unreadLine(u, now)
	var others []daemon.Fact
	for _, f := range facts {
		same := f.Agent.ID == u.Agent.ID && f.File == u.File
		if f.Kind != daemon.FactUnread && !(same && (f.Kind == daemon.FactChanging || f.Kind == daemon.FactCreated)) {
			others = append(others, f)
		}
	}
	lines := capLines(factLines(others, now), others)
	if len(lines) == 0 {
		return first + " " + next
	}
	return first + "\n" + strings.Join(lines, "\n") + "\n" + next
}

// addAddBlockText is the reason for blocking a Write that would create a
// file another worktree has created or claimed: who did, why merging
// would conflict, then any other facts (less that agent's own change to
// or claim on the file, said already), then what to do. A claim alone
// blocks once in strict too: there is no copy to read.
func addAddBlockText(a daemon.Fact, facts []daemon.Fact, strict bool, now time.Time) string {
	first := "Enodia blocked this write once: "
	next := "Read its copy first and build on it, or write a different path; retrying the write will go through."
	switch {
	case a.Claim != "":
		next = "Check with its owner first, or write a different path; retrying the write will go through."
	case strict:
		first = "Enodia blocked this write: "
		next = "Read its copy first: writes that create this file are blocked until you have read it (enodia.enforce=strict)."
	}
	first += addAddLine(a, now)
	var others []daemon.Fact
	for _, f := range facts {
		same := f.Agent.ID == a.Agent.ID && f.File == a.File
		if f.Kind != daemon.FactAddAdd && !(same && (f.Kind == daemon.FactCreated || f.Kind == daemon.FactClaimed)) {
			others = append(others, f)
		}
	}
	lines := capLines(factLines(others, now), others)
	if len(lines) == 0 {
		return first + " " + next
	}
	return first + "\n" + strings.Join(lines, "\n") + "\n" + next
}

// addAddLine says which other worktree has created or claimed a file the
// reader is about to create, and that merging both would conflict.
func addAddLine(f daemon.Fact, now time.Time) string {
	const merge = " Creating it here too makes an add/add conflict when the worktrees merge."
	if f.Claim != "" {
		return path(f.File) + " is claimed by " + who(f) + " (" + claimKind(f.Claim) + clock(f.At) + ")." + merge
	}
	read := ", which you have not read"
	switch {
	case f.ReadCurrent:
		read = ""
	case !f.NeverRead:
		read = ", changed since you last read it"
	}
	return who(f) + " has already created " + path(f.File) + read + lastChange(f.At, now) + "." + merge
}

// unreadLine says who changed a file since the reader last read it.
func unreadLine(f daemon.Fact, now time.Time) string {
	verb := "changed"
	if f.Change == "A" {
		verb = "created"
	}
	since := " since you last read it"
	if f.NeverRead {
		since = ", which you have not read"
	}
	return who(f) + " " + verb + " " + path(f.File) + since + lastChange(f.At, now) + "."
}

// conflictWith names the other side of a conflict and its type.
func conflictWith(f daemon.Fact) string {
	typ := clip(f.Conflict, 24) + " conflict"
	if f.Conflict == "additive" {
		typ = "additive: both only added lines, so the merge driver keeps both"
	}
	if f.Agent.Base {
		return name(f.Agent.Name) + ", which changed it after your branch started (" + typ + ", re-checked just now)"
	}
	return name(f.Agent.Name) + " (" + typ + ", re-checked just now)"
}

// factLines is one line per fact, in the daemon's order (conflicts
// first). A first-change claim goes without a line when the same agent's
// change to the file has one: holding the claim is what changing it first
// means.
func factLines(facts []daemon.Fact, now time.Time) []string {
	changing := map[string]bool{}
	for _, f := range facts {
		if f.Kind == daemon.FactChanging || f.Kind == daemon.FactCreated {
			changing[f.Agent.ID+"\x00"+f.File] = true
		}
	}
	var lines []string
	for _, f := range facts {
		var line string
		switch f.Kind {
		case daemon.FactConflict:
			line = "Enodia: your changes to " + path(f.File) + " conflict with " + conflictWith(f) + "."
		case daemon.FactChanging:
			verb := "is also changing"
			if f.Change == "D" {
				verb = "has deleted"
			}
			line = "Enodia: " + who(f) + " " + verb + " " + path(f.File) + lastChange(f.At, now) + "."
		case daemon.FactCreated:
			line = "Enodia: " + who(f) + " created " + path(f.File) + lastChange(f.At, now) + "."
		case daemon.FactUnread:
			line = "Enodia: " + unreadLine(f, now)
		case daemon.FactAddAdd:
			line = "Enodia: " + addAddLine(f, now)
		case daemon.FactClaimed:
			if f.Claim == daemon.ClaimFirstChange && changing[f.Agent.ID+"\x00"+f.File] {
				continue
			}
			line = "Enodia: " + path(f.File) + " is claimed by " + name(f.Agent.Name) + " (" + claimKind(f.Claim) + clock(f.At) + ")."
		default:
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

// capLines keeps at most maxLines lines; past that, the last line says how
// many more facts there are.
func capLines(lines []string, facts []daemon.Fact) []string {
	if len(lines) <= maxLines {
		return lines
	}
	about := ""
	for i, f := range facts {
		if i == 0 {
			about = " about " + path(f.File)
		} else if f.File != facts[0].File {
			about = "" // a Bash command's reads: several files
			break
		}
	}
	more := len(lines) - (maxLines - 1)
	return append(lines[:maxLines-1:maxLines-1], fmt.Sprintf("Enodia: %d more facts%s (enodia status lists them).", more, about))
}

// RosterText is the roster a starting session or subagent gets: one line
// per other agent, its files newest first.
func RosterText(roster []daemon.RosterEntry, now time.Time) string {
	lines := []string{"Enodia: other agents are working in this repository."}
	for _, e := range roster {
		var files []string
		seen := map[string]int{} // file → index in files
		for _, f := range e.Files {
			note := ""
			switch f.Kind {
			case daemon.FactChanging:
				note = "changed"
				if f.Change == "D" {
					note = "deleted"
				}
				note += " " + ago(f.At, now)
			case daemon.FactCreated:
				note = "created " + ago(f.At, now)
			case daemon.FactClaimed:
				note = "claimed"
				if f.Claim == daemon.ClaimExplicit {
					note = "claimed, explicit"
				} else if _, ok := seen[f.File]; ok {
					continue // changing it first is what the claim means
				}
			default:
				continue
			}
			if i, ok := seen[f.File]; ok {
				files[i] = strings.TrimSuffix(files[i], ")") + ", " + note + ")"
				continue
			}
			seen[f.File] = len(files)
			files = append(files, path(f.File)+" ("+note+")")
		}
		if len(files) == 0 {
			continue
		}
		line := "Enodia: " + label(e.Agent, e.ThisSession, e.InFolder, e.Worktree) + " is working on " + strings.Join(files, ", ")
		if e.More > 0 {
			line += fmt.Sprintf(" and %d more %s", e.More, plural(e.More, "file", "files"))
		}
		lines = append(lines, line+".")
	}
	return strings.Join(lines, "\n")
}

// who names the other agent and, if it has one, its worktree.
func who(f daemon.Fact) string {
	return label(f.Agent, f.ThisSession, f.InFolder, f.Worktree)
}

// label names an agent: a worktree agent by its name, a Claude Code
// session's agent as the subagent or main thread of this session or of
// another (by the start of its ID), and where it works: in the reader's
// folder, or in another worktree.
func label(a daemon.AgentRef, thisSession, inFolder bool, worktree string) string {
	s := name(a.Name)
	if a.Session != "" {
		of := "of this session"
		if !thisSession {
			of = "of session " + clipQuote(shortSession(a.Session), maxName)
		}
		if a.Subagent == "" {
			s = "the main thread " + of
		} else {
			s = "subagent " + s + " " + of
		}
	}
	switch {
	case worktree != "":
		s += " (worktree " + clipQuote(worktree, maxWorktree) + ")"
	case inFolder:
		s += " in this folder"
	}
	return s
}

// shortSession is the start of a session ID, enough to tell sessions apart.
func shortSession(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func lastChange(at *time.Time, now time.Time) string {
	if at == nil || at.IsZero() {
		return ""
	}
	return "; last change " + ago(at, now)
}

func claimKind(kind string) string {
	switch kind {
	case daemon.ClaimExplicit:
		return "explicit claim"
	case daemon.ClaimFirstChange:
		return "first change"
	}
	return "claim"
}

func clock(at *time.Time) string {
	if at == nil || at.IsZero() {
		return ""
	}
	return ", " + at.Local().Format("15:04")
}

// ago says how long ago t was, briefly.
func ago(at *time.Time, now time.Time) string {
	if at == nil || at.IsZero() {
		return "earlier"
	}
	d := now.Sub(*at)
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%d s ago", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%d days ago", int(d/(24*time.Hour)))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func name(s string) string { return clipQuote(s, maxName) }
func path(s string) string { return clipQuote(s, maxPath) }

// clipQuote caps s at max characters and quotes it, escaping control
// characters and quotes, unless it holds only plain path characters.
func clipQuote(s string, max int) string {
	s = clip(s, max)
	if plain(s) {
		return s
	}
	return strconv.Quote(s)
}

// clip cuts s to max characters, marking the cut with "...".
func clip(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-3]) + "..."
}

// plain reports whether s holds only letters, digits and . _ - / + @ ~ :
// so it can stand unquoted.
func plain(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.ContainsRune("._-/+@~:", c):
		default:
			return false
		}
	}
	return true
}
