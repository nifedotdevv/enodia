package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
)

func (c *cli) status(args []string) int {
	var asJSON, check bool
	if !c.flags("status", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&asJSON, "json", false, "print JSON, for scripts")
		fs.BoolVar(&check, "check", false, "exit 1 if any conflicts exist")
	}) {
		return 2
	}
	repo, paths, ok := c.locate(context.Background())
	if !ok {
		return 1
	}
	cl, err := daemon.Dial(paths.Socket, dialTimeout)
	if errors.Is(err, daemon.ErrNotRunning) {
		fmt.Fprintf(c.stderr, "enodia is not running for %s.\nStart it with: enodia up\n", repo.Root)
		return exitNotRunning
	}
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	defer cl.Close()
	st, err := cl.Status()
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	if asJSON {
		enc := json.NewEncoder(c.stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(st); err != nil {
			return 1
		}
	} else {
		printStatus(c.stdout, st, time.Now())
	}
	if check && len(st.Conflicts) > 0 {
		return 1
	}
	return 0
}

// printStatus writes the human view: agents, overlaps, conflicts,
// claims, what hooks told agents, then the daemon's health.
func printStatus(w io.Writer, st daemon.Status, now time.Time) {
	header := fmt.Sprintf("%s (base %s)", clean(st.Repo), clean(st.Base))
	if !st.Ready {
		header += ", still taking first snapshots and merge checks"
	}
	fmt.Fprintln(w, header)
	fmt.Fprintln(w)

	if len(st.Agents) == 0 {
		fmt.Fprintln(w, "No agents. Each agent works in its own worktree, for example:")
		fmt.Fprintln(w, "  git worktree add -b feat/x ../x")
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "AGENT\tBRANCH\tCHANGED\tLAST CHANGE")
		for _, a := range st.Agents {
			branch := clean(a.Branch)
			if a.Detached {
				branch = "(detached)"
			}
			if a.Session != "" && a.Folder != "" { // known from hooks: no branch of its own
				branch = "session " + clean(shortSession(a.Session))
				if a.Stopped {
					branch += ", stopped"
				}
			}
			last := "-"
			if a.LastChange != nil {
				last = when(*a.LastChange, now)
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", clean(a.Name), branch, a.ChangedFiles, last)
		}
		tw.Flush()
		for _, a := range st.Agents {
			if a.Error != "" {
				fmt.Fprintf(w, "  ! %s: %s\n", clean(a.Name), clean(a.Error))
			}
			if a.Session != "" && a.Folder != "" {
				line := fmt.Sprintf("  - %s works in %s", clean(a.Name), clean(relTo(st.Repo, a.Folder)))
				if a.Description != "" {
					line += ": " + strconv.Quote(a.Description)
				}
				fmt.Fprintln(w, line)
			}
			if a.Done != nil {
				fmt.Fprintf(w, "  - %s reported done at %s\n", clean(a.Name), when(*a.Done, now))
			}
			if a.Unattributed > 0 {
				sessions := make([]string, len(a.Sessions))
				for i, s := range a.Sessions {
					sessions[i] = clean(shortSession(s))
				}
				fmt.Fprintf(w, "  - %s: %d changed %s no hook saw made (Bash, or by hand), in the folder of session %s\n", clean(a.Name),
					a.Unattributed, plural(int64(a.Unattributed), "file", "files"), strings.Join(sessions, ", "))
			}
		}
	}
	fmt.Fprintln(w)

	if len(st.Overlaps) == 0 {
		fmt.Fprintln(w, "Overlaps: none")
	} else {
		fmt.Fprintf(w, "Overlaps (%d)\n", len(st.Overlaps))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, o := range st.Overlaps {
			names := make([]string, len(o.Agents))
			for i, a := range o.Agents {
				names[i] = clean(a.Name)
			}
			fmt.Fprintf(tw, "  %s\t%s\n", clean(o.File), strings.Join(names, ", "))
		}
		tw.Flush()
	}
	fmt.Fprintln(w)

	switch {
	case len(st.Conflicts) == 0 && mergeable(st.Overlaps) && st.Daemon.LastCheck == nil:
		// Agents share files but nothing has been test-merged yet:
		// "none" would be a guess.
		fmt.Fprintln(w, "Conflicts: not checked yet")
	case len(st.Conflicts) == 0:
		fmt.Fprintln(w, "Conflicts: none")
	default:
		fmt.Fprintf(w, "Conflicts (%d)\n", len(st.Conflicts))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, cf := range st.Conflicts {
			with := "x" // two agents
			if cf.B.Base {
				with = "vs" // an agent and the base branch
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s %s %s\n", clean(cf.Type), clean(cf.File), clean(cf.A.Name), with, clean(cf.B.Name))
		}
		tw.Flush()
	}
	fmt.Fprintln(w)

	if len(st.Claims) == 0 {
		fmt.Fprintln(w, "Claims: none")
	} else {
		fmt.Fprintf(w, "Claims (%d)\n", len(st.Claims))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, cl := range st.Claims {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", clean(cl.File), clean(cl.Agent.Name), kindName(cl.Kind), when(cl.Since, now))
		}
		tw.Flush()
	}
	if e := st.Daemon.ClaimsLog.Error; e != "" {
		fmt.Fprintf(w, "  ! claims log %s: %s\n", clean(st.Daemon.ClaimsLog.Ref), clean(e))
	}
	fmt.Fprintln(w)

	printCounters(w, st)
	fmt.Fprintln(w)

	d := st.Daemon
	health := fmt.Sprintf("Daemon: pid %d, up %s", d.PID, (time.Duration(d.UptimeSeconds) * time.Second).String())
	if d.LastCheck != nil {
		health += ", last check " + when(*d.LastCheck, now)
	} else {
		health += ", no merge checks yet"
	}
	if d.LastError != "" {
		health += ", last error: " + clean(d.LastError)
	}
	fmt.Fprintln(w, health)
	if h := d.Hooks; h != nil {
		fmt.Fprintf(w, "Hooks: %d %s, answered in %.2f ms (p50), %.2f ms (p99)\n", h.Calls, plural(h.Calls, "call", "calls"), h.P50Ms, h.P99Ms)
	}
}

// printCounters writes what hooks told agents since the daemon started:
// the total, then each agent with anything to count.
func printCounters(w io.Writer, st daemon.Status) {
	title := "Warnings"
	if st.Daemon.Enforce != "" {
		title += " (enodia.enforce=" + clean(st.Daemon.Enforce) + ")"
	}
	if st.Daemon.Counters == (daemon.Counters{}) {
		fmt.Fprintln(w, title+": none yet")
		return
	}
	fmt.Fprintf(w, "%s: %s\n", title, strings.Join(counterParts(st.Daemon.Counters), ", "))
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, a := range st.Agents {
		if a.Counters != (daemon.Counters{}) {
			fmt.Fprintf(tw, "  %s\t%s\n", clean(a.Name), strings.Join(counterParts(a.Counters), "\t"))
		}
	}
	tw.Flush()
}

func counterParts(c daemon.Counters) []string {
	return []string{
		fmt.Sprintf("%d sent", c.Warnings),
		fmt.Sprintf("%d %s", c.Blocks, plural(c.Blocks, "block", "blocks")),
		fmt.Sprintf("%d %s", c.Retries, plural(c.Retries, "retry", "retries")),
		fmt.Sprintf("%d %s after a warning", c.EditsAfterWarning, plural(c.EditsAfterWarning, "edit", "edits")),
	}
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// when shows a time as a clock time and how long ago it was.
func when(t, now time.Time) string {
	t = t.Local()
	clock := t.Format("15:04:05")
	if y, m, d := t.Date(); y != now.Local().Year() || m != now.Local().Month() || d != now.Local().Day() {
		clock = t.Format("Jan 2 15:04")
	}
	return clock + " (" + ago(now.Sub(t)) + ")"
}

func ago(d time.Duration) string {
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
}

// clean escapes characters that would break the layout, such as a
// newline in a file name.
func clean(s string) string {
	return strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
}

// mergeable reports whether an overlap is between worktrees, which merge
// checks test. Agents sharing one folder have nothing to merge.
func mergeable(overlaps []daemon.OverlapStatus) bool {
	for _, o := range overlaps {
		shared := false
		for _, a := range o.Agents {
			shared = shared || strings.HasPrefix(a.ID, "session:")
		}
		if !shared {
			return true
		}
	}
	return false
}

// shortSession is the start of a Claude Code session ID.
func shortSession(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// relTo shows path relative to the repository's folder when inside it or
// beside it, and as it is otherwise.
func relTo(repo, path string) string {
	if rel, err := filepath.Rel(repo, path); err == nil {
		if rel == "." {
			return "the main checkout"
		}
		return rel
	}
	return path
}
