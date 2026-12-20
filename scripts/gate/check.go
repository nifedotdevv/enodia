package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Tokens are the brand tokens TASK.md lists, in its order.
var Tokens = [][2]string{
	{"--lantern-ink", "#14213D"},
	{"--lantern-flame", "#FCA311"},
	{"--lantern-paper", "#FFFDF7"},
	{"--lantern-mist", "#E5E5E5"},
	{"--lantern-radius", "12px"},
	{"--lantern-font", "Georgia, serif"},
}

// Sections are the four sections TASK.md asks for, in page order.
var Sections = []string{"hero", "features", "pricing", "faq"}

// Result is the end state of a run, against TASK.md.
type Result struct {
	Sections []SectionResult `json:"sections"`
	Tokens   TokenResult     `json:"tokens"`
	Failures []string        `json:"failures"` // every check that failed, in words
	Pass     bool            `json:"pass"`
}

// SectionResult is one section's file, and whether index.html loads it.
type SectionResult struct {
	Name     string `json:"name"`
	Exists   bool   `json:"exists"`
	Exported bool   `json:"exported"` // has a default export
	Loaded   bool   `json:"loaded"`   // index.html names its file
}

// TokenResult compares src/tokens.css with Tokens.
type TokenResult struct {
	Missing   []string `json:"missing"`   // listed, not defined
	Wrong     []string `json:"wrong"`     // "name: value" defined with another value
	Extra     []string `json:"extra"`     // defined, not listed
	Duplicate []string `json:"duplicate"` // defined more than once
}

// Check reads the page in dir and tests it against TASK.md.
func Check(dir string) Result {
	var r Result
	index, _ := os.ReadFile(filepath.Join(dir, "index.html"))
	for _, name := range Sections {
		rel := "src/sections/" + name + ".js"
		s := SectionResult{Name: name}
		if data, err := os.ReadFile(filepath.Join(dir, rel)); err == nil {
			s.Exists, s.Exported = true, strings.Contains(string(data), "export default")
		}
		s.Loaded = strings.Contains(string(index), rel)
		switch {
		case !s.Exists:
			r.fail("%s does not exist", rel)
		case !s.Exported:
			r.fail("%s has no default export", rel)
		}
		if !s.Loaded {
			r.fail("index.html does not load %s", rel)
		}
		r.Sections = append(r.Sections, s)
	}
	r.Tokens = checkTokens(dir)
	for _, n := range r.Tokens.Missing {
		r.fail("token %s is missing from src/tokens.css", n)
	}
	for _, w := range r.Tokens.Wrong {
		r.fail("token %s, not the value TASK.md lists", w)
	}
	for _, n := range r.Tokens.Extra {
		r.fail("src/tokens.css defines %s, which TASK.md does not list", n)
	}
	for _, n := range r.Tokens.Duplicate {
		r.fail("src/tokens.css defines %s more than once", n)
	}
	r.Pass = len(r.Failures) == 0
	return r
}

func (r *Result) fail(format string, args ...any) {
	r.Failures = append(r.Failures, fmt.Sprintf(format, args...))
}

var (
	comment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	declRE  = regexp.MustCompile(`(--[A-Za-z0-9_-]+)\s*:\s*([^;}]*)`)
	spaces  = regexp.MustCompile(`\s+`)
)

// normValue is a CSS value as compared: spaces collapsed, hex colours in
// upper case.
func normValue(v string) string {
	v = spaces.ReplaceAllString(strings.TrimSpace(v), " ")
	if strings.HasPrefix(v, "#") {
		v = strings.ToUpper(v)
	}
	return v
}

func checkTokens(dir string) TokenResult {
	var t TokenResult
	data, _ := os.ReadFile(filepath.Join(dir, "src", "tokens.css"))
	defined := map[string][]string{}
	var order []string
	for _, m := range declRE.FindAllStringSubmatch(comment.ReplaceAllString(string(data), ""), -1) {
		if defined[m[1]] == nil {
			order = append(order, m[1])
		}
		defined[m[1]] = append(defined[m[1]], normValue(m[2]))
	}
	listed := map[string]bool{}
	for _, tok := range Tokens {
		listed[tok[0]] = true
		vals := defined[tok[0]]
		switch {
		case len(vals) == 0:
			t.Missing = append(t.Missing, tok[0])
		case len(vals) > 1:
			t.Duplicate = append(t.Duplicate, tok[0])
		case vals[0] != normValue(tok[1]):
			t.Wrong = append(t.Wrong, tok[0]+": "+vals[0])
		}
	}
	for _, n := range order {
		if !listed[n] {
			t.Extra = append(t.Extra, n)
		}
	}
	return t
}
