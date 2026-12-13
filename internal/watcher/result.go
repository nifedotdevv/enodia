package watcher

import (
	"fmt"
	"strings"
)

// maxListed caps how many items one Result line lists.
const maxListed = 5

// String renders the result as one line, for `enodia watch`, e.g.
//
//	15:04:05 updated feat/a: 2 changed (M shared.go, A new.go) | overlaps: shared.go [feat/a, feat/b] | conflicts: feat/a x feat/b: shared.go (content)
//
// A conflict with the base branch reads "feat/a vs main: ...".
func (r Result) String() string {
	var b strings.Builder
	b.WriteString(r.Time.Format("15:04:05") + " " + string(r.Kind))
	if r.Agent.Name != "" {
		b.WriteString(" " + oneLine(r.Agent.Name))
	}
	switch r.Kind {
	case ResultUpdated:
		items := make([]string, len(r.Changes))
		for i, c := range r.Changes {
			items[i] = oneLine(c.String())
		}
		fmt.Fprintf(&b, ": %d changed%s", len(r.Changes), list(items, " (", ")"))
	case ResultError:
		b.WriteString(": " + oneLine(fmt.Sprint(r.Err)))
		return b.String()
	}

	overlaps := make([]string, len(r.Overlaps))
	for i, o := range r.Overlaps {
		names := make([]string, len(o.Agents))
		for j, a := range o.Agents {
			names[j] = oneLine(a.Name)
		}
		overlaps[i] = oneLine(o.File) + " [" + strings.Join(names, ", ") + "]"
	}
	conflicts := make([]string, len(r.Conflicts))
	for i, c := range r.Conflicts {
		files := make([]string, len(c.Files))
		for j, f := range c.Files {
			files[j] = oneLine(f.Path) + " (" + string(f.Type) + ")"
		}
		with := " x "
		if c.B.Base {
			with = " vs "
		}
		conflicts[i] = oneLine(c.A.Name) + with + oneLine(c.B.Name) + ": " + strings.Join(files, ", ")
	}
	fmt.Fprintf(&b, " | overlaps: %s | conflicts: %s", orNone(list(overlaps, "", "")), orNone(list(conflicts, "", "")))
	return b.String()
}

// list joins up to maxListed items, noting how many more there are.
func list(items []string, open, close string) string {
	if len(items) == 0 {
		return ""
	}
	shown := items
	more := ""
	if len(items) > maxListed {
		shown = items[:maxListed]
		more = fmt.Sprintf(", +%d more", len(items)-maxListed)
	}
	sep := ", "
	if open == "" {
		sep = "; "
	}
	return open + strings.Join(shown, sep) + more + close
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// oneLine escapes characters that would break a one-line display.
func oneLine(s string) string {
	return strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
}
