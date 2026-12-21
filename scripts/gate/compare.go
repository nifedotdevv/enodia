package main

import (
	"cmp"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Compare writes two runs side by side, as a Markdown table: the same
// task with Enodia and without it.
func Compare(w io.Writer, with, without Summary) {
	row := func(what string, f func(Summary) string) {
		fmt.Fprintf(w, "| %s | %s | %s |\n", what, f(with), f(without))
	}
	enodia := func(f func(Summary) string) func(Summary) string {
		return func(s Summary) string {
			if !s.Run.Enodia {
				return "—"
			}
			return f(s)
		}
	}
	fmt.Fprintln(w, "| What | With Enodia | Without Enodia |")
	fmt.Fprintln(w, "| --- | --- | --- |")
	row("Session", func(s Summary) string {
		return fmt.Sprintf("%.0f s, %d subagents, %d tool calls", s.Run.Seconds, s.Subagents, s.Calls)
	})
	row("Tokens (input, output, cache reads, cache writes) and cost", func(s Summary) string {
		if u := s.Usage; u != nil {
			return fmt.Sprintf("%d (%d, %d, %d, %d), $%.4f", u.Total(), u.Input, u.Output, u.CacheRead, u.CacheCreation, u.CostUSD)
		}
		return "—"
	})
	row("Warnings sent", enodia(func(s Summary) string {
		return fmt.Sprintf("%d (%d reached the session as hook context)", s.Counters.Warnings, s.Messages)
	}))
	row("Blocks", enodia(func(s Summary) string { return fmt.Sprint(s.Counters.Blocks) }))
	row("Retries", enodia(func(s Summary) string { return fmt.Sprint(s.Counters.Retries) }))
	row("Edits made after a warning about the file", enodia(func(s Summary) string { return fmt.Sprint(s.Counters.EditsAfterWarning) }))
	row("Warned files the agent then changed, and read first", enodia(func(s Summary) string {
		changed, read := 0, 0
		for _, wn := range s.Warnings {
			changed += len(wn.ThenChanged)
			read += len(wn.ReadFirst)
		}
		return fmt.Sprintf("%d changed, %d read first", changed, read)
	}))
	row("Conflicts at the end (Enodia's merge check)", enodia(func(s Summary) string { return fmt.Sprint(*s.Conflicts) }))
	row("Files changed by more than one subagent", func(s Summary) string {
		files := make([]string, 0, len(s.Collisions.SharedFiles))
		for f, who := range s.Collisions.SharedFiles {
			files = append(files, fmt.Sprintf("`%s` (%s)", f, strings.Join(who, ", ")))
		}
		sort.Strings(files)
		return count(len(files), files)
	})
	row("Writes that replaced a sibling's change unread", func(s Summary) string {
		return count(len(s.Collisions.Overwrites), s.Collisions.Overwrites)
	})
	row("Failed edits", func(s Summary) string { return count(len(s.Collisions.FailedEdits), s.Collisions.FailedEdits) })
	if with.Integration != nil || without.Integration != nil {
		row("Worktrees merged (conflicts: merge aborted)", func(s Summary) string {
			in := s.Integration
			if in == nil {
				return "—"
			}
			var conflicts []string
			for b, files := range in.Conflicts {
				conflicts = append(conflicts, b+": "+strings.Join(files, ", "))
			}
			sort.Strings(conflicts)
			return fmt.Sprintf("%d of %d merged; conflicts %s", len(in.Merged), len(in.Worktrees), count(len(conflicts), conflicts))
		})
	}
	if with.Check.Build != nil || without.Check.Build != nil {
		row("go build and go vet", func(s Summary) string {
			if b := s.Check.Build; b != nil {
				return fmt.Sprintf("build %s, vet %s", yes(b.Build), yes(b.Vet))
			}
			return "—"
		})
	}
	if t := cmp.Or(with.Check.Task, "landing"); t == "landing" {
		compareLanding(row)
	}
	row("End state passes every check", func(s Summary) string {
		if s.Check.Pass {
			return "**yes**"
		}
		return fmt.Sprintf("**no**: %s", strings.Join(s.Check.Failures, "; "))
	})
	enodiaRows(row, enodia)
}

// compareLanding adds the landing task's own rows.
func compareLanding(row func(string, func(Summary) string)) {
	row("Every section exists and index.html loads it", func(s Summary) string {
		exist, loaded := 0, 0
		for _, sec := range s.Check.Sections {
			if sec.Exists && sec.Exported {
				exist++
			}
			if sec.Loaded {
				loaded++
			}
		}
		return fmt.Sprintf("%s: %d of 4 exist, %d of 4 loaded", yes(exist == 4 && loaded == 4), exist, loaded)
	})
	row("Exactly one shared Button", func(s Summary) string {
		b := s.Check.Button
		ok := len(b.Definitions) == 1 && b.Definitions[0] == buttonFile && len(b.OtherFiles) == 0 && len(b.NotImported) == 0 && len(b.OwnButtons) == 0
		return fmt.Sprintf("%s: %d defined, %d other button files, %d sections without it, %d with their own", yes(ok),
			len(b.Definitions), len(b.OtherFiles), len(b.NotImported), len(b.OwnButtons))
	})
	row("Brand tokens exactly as specified", func(s Summary) string {
		t := s.Check.Tokens
		problems := len(t.Missing) + len(t.Wrong) + len(t.Extra) + len(t.Duplicate)
		return fmt.Sprintf("%s: %d missing, %d wrong, %d extra, %d twice; %d values hard-coded", yes(problems == 0),
			len(t.Missing), len(t.Wrong), len(t.Extra), len(t.Duplicate), len(s.Check.HardCoded))
	})
}

// enodiaRows adds the rows only a run with Enodia has.
func enodiaRows(row func(string, func(Summary) string), enodia func(func(Summary) string) func(Summary) string) {
	row("Enodia MCP tool calls", enodia(func(s Summary) string {
		names := make([]string, 0, len(s.MCP))
		for n, c := range s.MCP {
			names = append(names, fmt.Sprintf("%s %d", n, c))
		}
		sort.Strings(names)
		return count(len(names), names)
	}))
	row("Daemon time per hook call (p50, p99)", enodia(func(s Summary) string {
		if s.Hooks == nil {
			return "no calls"
		}
		return fmt.Sprintf("%.2f ms, %.2f ms (%d calls)", s.Hooks.P50Ms, s.Hooks.P99Ms, s.Hooks.Calls)
	}))
	row("Daemon memory at the end", enodia(func(s Summary) string { return fmt.Sprintf("%.1f MB", float64(s.Run.DaemonRSSKB)/1024) }))
}

func yes(ok bool) string {
	if ok {
		return "yes"
	}
	return "**no**"
}

// count is n, followed by the items when there are any.
func count(n int, items []string) string {
	if n == 0 {
		return "0"
	}
	return fmt.Sprintf("%d: %s", n, strings.Join(items, "; "))
}
