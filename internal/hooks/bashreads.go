package hooks

import (
	slashpath "path"
	"strings"
)

// Reads through Bash, best effort. Claude Code runs read-only Bash
// commands without asking, so an agent can read a file with cat and never
// reach the Read hook. The hook therefore picks the files out of common
// read commands and sends their paths (never the command) for the daemon
// to treat as Reads: warnings, and what the agent has read. Bash is never
// blocked.
//
// Understood: cat, head, tail, less, grep, and sed with -n (and no -i),
// by bare name or path, after VAR=value assignments; their options, with
// the option values and the pattern or script that are not files;
// commands joined by ;, &&, ||, | and newlines; input redirected with
// "< file"; "cd DIR" before them. Left out, so never a read: any word
// with an unquoted glob, a variable, a command substitution or a leading
// ~; anything after a heredoc (<<) or inside ( ), { } or a subshell; cd
// to anywhere but a plain folder (later relative paths are then dropped);
// every other command (awk, xargs, find -exec, git show, scripts...);
// and writes (sed -i, > file), which the hook never sees as edits.

// maxBashReads is the most paths one Bash command sends.
const maxBashReads = 8

// BashReads returns the files a Bash command reads, as far as the hook
// can tell: each relative to the folder the command starts in (after any
// cd) or absolute, in order, each once, at most maxBashReads.
func BashReads(command string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(base, p string) {
		if p == "" || p == "-" || base == "\x00" && !slashpath.IsAbs(p) {
			return
		}
		if !slashpath.IsAbs(p) && base != "" {
			p = slashpath.Join(base, p)
		}
		if !seen[p] && len(out) < maxBashReads {
			seen[p] = true
			out = append(out, p)
		}
	}
	base := "" // relative to the starting folder; "\x00" once unknown
	segs, _ := splitCommand(command)
	for _, seg := range segs {
		if seg.bad || len(seg.words) == 0 {
			continue
		}
		for _, in := range seg.inputs {
			add(base, in)
		}
		words := seg.words
		for len(words) > 0 && isAssignment(words[0]) {
			words = words[1:]
		}
		if len(words) == 0 || !words[0].plain {
			continue
		}
		cmd := slashpath.Base(words[0].text)
		if cmd == "cd" {
			if len(words) == 2 && words[1].plain && words[1].text != "-" {
				if slashpath.IsAbs(words[1].text) {
					base = words[1].text
				} else if base != "\x00" {
					base = slashpath.Join(base, words[1].text)
				}
			} else {
				base = "\x00"
			}
			continue
		}
		for _, f := range readFiles(cmd, words[1:]) {
			add(base, f)
		}
	}
	return out
}

// readFiles returns the file operands of one read command, or nil for a
// command that is not one.
func readFiles(cmd string, args []word) []string {
	var valued string // short options that take a value
	var longValued []string
	pattern := false // the first operand is a pattern or script, not a file
	switch cmd {
	case "cat":
	case "head", "tail":
		valued, longValued = "nc", []string{"lines", "bytes", "pid", "sleep-interval", "max-unchanged-stats"}
	case "less":
		valued, longValued = "bhjkoOpPtTxyz", []string{"pattern", "tag", "log-file", "LOG-FILE", "tabs", "window", "max-back-scroll", "shift"}
	case "grep", "egrep", "fgrep":
		valued = "efmABCdD"
		longValued = []string{"regexp", "file", "max-count", "after-context", "before-context", "context", "include", "exclude",
			"exclude-from", "exclude-dir", "label", "devices", "directories", "binary-files", "group-separator", "color", "colour"}
		pattern = true
	case "sed":
		valued, longValued = "ef", []string{"expression", "file", "line-length"}
		pattern = true
	default:
		return nil
	}
	var files []string
	quiet := cmd != "sed"
	given := false // -e or -f gave the pattern or script
	options := true
	for i := 0; i < len(args); i++ {
		w := args[i]
		if !w.plain && !(options && strings.HasPrefix(w.text, "-")) {
			// An operand the hook cannot follow: the pattern, if one is
			// still due, else a file it leaves out.
			if pattern && !given {
				pattern = false
			}
			continue
		}
		t := w.text
		switch {
		case options && t == "--":
			options = false
		case options && strings.HasPrefix(t, "--"):
			name, _, hasValue := strings.Cut(t[2:], "=")
			switch name {
			case "quiet", "silent":
				quiet = true
			case "in-place":
				return nil // a write
			case "regexp", "expression", "file":
				given = true
			}
			if !hasValue && contains(longValued, name) {
				i++
			}
		case options && len(t) > 1 && t[0] == '-':
			for j := 1; j < len(t); j++ {
				c := t[j]
				if cmd == "sed" && c == 'n' {
					quiet = true
				}
				if cmd == "sed" && c == 'i' {
					return nil // a write
				}
				if strings.IndexByte(valued, c) < 0 {
					continue
				}
				if (cmd == "grep" || cmd == "egrep" || cmd == "fgrep" || cmd == "sed") && (c == 'e' || c == 'f') {
					given = true
				}
				if j == len(t)-1 {
					i++ // the value is the next word
				}
				break
			}
		case pattern && !given:
			pattern = false // the pattern or script
		case cmd == "less" && options && strings.HasPrefix(t, "+"):
			// A command less runs at start, such as +G.
		default:
			files = append(files, t)
		}
	}
	if !quiet {
		return nil // sed without -n prints every line it edits: not a read worth telling
	}
	return files
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// word is one shell word: its text with quotes removed, and whether it is
// plain (no expansion, glob or leading ~ the hook cannot follow).
type word struct {
	text  string
	plain bool
}

func isAssignment(w word) bool {
	name, _, ok := strings.Cut(w.text, "=")
	if !ok || name == "" || !w.plain {
		return false
	}
	for i, c := range name {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// segment is one simple command: its words, the files it reads with
// "< file", and whether the hook could not follow it.
type segment struct {
	words  []word
	inputs []string
	bad    bool
}

// splitCommand splits a command line into simple commands, quotes and
// escapes removed. It stops at a heredoc; complete is false then, or for
// an unclosed quote.
func splitCommand(s string) (segs []segment, complete bool) {
	var seg segment
	var cur strings.Builder
	inWord, plain := false, true
	redirect := "" // "<" or ">" before the next word
	endWord := func() {
		if !inWord {
			return
		}
		w := word{text: cur.String(), plain: plain}
		switch redirect {
		case "<":
			if w.plain {
				seg.inputs = append(seg.inputs, w.text)
			}
		case ">":
		default:
			seg.words = append(seg.words, w)
		}
		redirect = ""
		cur.Reset()
		inWord, plain = false, true
	}
	endSeg := func() {
		endWord()
		if redirect != "" {
			seg.bad = true
		}
		segs = append(segs, seg)
		seg, redirect = segment{}, ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			if i+1 < len(s) {
				i++
				if s[i] != '\n' {
					cur.WriteByte(s[i])
					inWord = true
				}
			}
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return segs, false
			}
			cur.WriteString(s[i+1 : i+1+end])
			inWord = true
			i += end + 1
		case c == '"':
			j := i + 1
			for ; j < len(s) && s[j] != '"'; j++ {
				switch s[j] {
				case '\\':
					if j+1 < len(s) && strings.IndexByte("\\\"$`\n", s[j+1]) >= 0 {
						j++
					}
				case '$', '`':
					plain = false
				}
				cur.WriteByte(s[j])
			}
			if j >= len(s) {
				return segs, false
			}
			inWord = true
			i = j
		case c == ' ' || c == '\t':
			endWord()
		case c == '\n' || c == ';' || c == '&' || c == '|':
			endSeg()
			if (c == '&' || c == '|') && i+1 < len(s) && s[i+1] == c {
				i++
			}
		case c == '<':
			if i+1 < len(s) && s[i+1] == '<' {
				endSeg()
				return segs, false // a heredoc: its body is not commands
			}
			endWord()
			redirect = "<"
		case c == '>':
			// A descriptor before it (2>) is part of the redirection.
			if inWord && isDigits(cur.String()) {
				cur.Reset()
				inWord = false
			} else {
				endWord()
			}
			if i+1 < len(s) && (s[i+1] == '>' || s[i+1] == '|') {
				i++
			}
			if i+1 < len(s) && s[i+1] == '&' { // >&2, 2>&1: no file
				i++
				for i+1 < len(s) && (s[i+1] >= '0' && s[i+1] <= '9' || s[i+1] == '-') {
					i++
				}
				continue
			}
			redirect = ">"
		case c == '(' || c == ')' || c == '{' || c == '}' || c == '`':
			seg.bad = true
			cur.WriteByte(c)
			inWord, plain = true, false
		case c == '$' || c == '*' || c == '?' || c == '[' || c == '~' && !inWord:
			cur.WriteByte(c)
			inWord, plain = true, false
		case c == '#' && !inWord:
			// A comment, to the end of the line.
			for i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	endSeg()
	return segs, true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
