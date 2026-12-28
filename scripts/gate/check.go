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

// Result is the end state of a run, against its task's TASK.md. The
// fields after Task are each one task's own.
type Result struct {
	Task     string   `json:"task,omitempty"` // "" in runs from before tasks: landing
	Failures []string `json:"failures"`       // every check that failed, in words
	Pass     bool     `json:"pass"`

	// The landing task.
	Sections []SectionResult `json:"sections,omitzero"`
	Button   ButtonResult    `json:"button,omitzero"`
	Tokens   TokenResult     `json:"tokens,omitzero"`
	// HardCoded lists "file: value" for each token value written out in
	// a section, a component or index.html instead of var(--lantern-…).
	HardCoded []string `json:"hard_coded,omitzero"`

	// The Go tasks.
	Build    *BuildResult    `json:"build,omitempty"`
	Props    *PropsResult    `json:"props,omitempty"`
	Registry *RegistryResult `json:"registry,omitempty"`
}

// SectionResult is one section's file, and whether index.html loads it.
type SectionResult struct {
	Name     string `json:"name"`
	Exists   bool   `json:"exists"`
	Exported bool   `json:"exported"` // has a default export
	Loaded   bool   `json:"loaded"`   // index.html names its file
}

// ButtonResult is the shared Button: where it is defined, and who uses it.
type ButtonResult struct {
	Definitions []string `json:"definitions"`  // files that define a Button component
	Redeclared  []string `json:"redeclared"`   // files that declare Button more than once
	OtherFiles  []string `json:"other_files"`  // files named like a button besides Button.js and Button.css
	NotImported []string `json:"not_imported"` // sections with buttons that don't import the shared one
	OwnButtons  []string `json:"own_buttons"`  // sections that make or style a button themselves
	Labels      []string `json:"missing_labels"`
}

// buttonSections are the sections TASK.md gives buttons, with their labels.
var buttonSections = map[string][]string{"hero": {"Get Lantern"}, "pricing": {"Start free", "Go Pro"}}

const buttonFile = "src/components/Button.js"

var (
	defineButton = regexp.MustCompile(`\bfunction\s+Button\b|\b(const|let|var)\s+Button\s*=|\bclass\s+Button\b`)
	importButton = regexp.MustCompile(`import\s*(\{[^}]*\bButton\b[^}]*\}|Button)\s*from\s*["']\.\./components/Button\.js["']`)
	lineComment  = regexp.MustCompile(`(?m)^\s*//.*$`)
	ownButton    = regexp.MustCompile(`(?i)<button\b|createElement\(\s*["']button["']|(^|[\s,}])button\s*\{`)
)

// pageFiles lists the page's files, relative to dir, leaving out git's
// and Claude Code's own folders.
func pageFiles(dir string) []string {
	var files []string
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() && (rel == ".git" || rel == ".claude") {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files
}

func checkButton(dir string) ButtonResult {
	var b ButtonResult
	for _, rel := range pageFiles(dir) {
		ext := filepath.Ext(rel)
		if ext == ".js" || ext == ".mjs" || ext == ".html" {
			if data, err := os.ReadFile(filepath.Join(dir, rel)); err == nil && defineButton.Match(data) {
				b.Definitions = append(b.Definitions, rel)
				code := lineComment.ReplaceAll(comment.ReplaceAll(data, nil), nil)
				if len(defineButton.FindAll(code, -1)) > 1 {
					b.Redeclared = append(b.Redeclared, rel)
				}
			}
		}
		if strings.Contains(strings.ToLower(filepath.Base(rel)), "button") && rel != buttonFile && rel != "src/components/Button.css" {
			b.OtherFiles = append(b.OtherFiles, rel)
		}
	}
	for _, name := range Sections {
		data, err := os.ReadFile(filepath.Join(dir, "src", "sections", name+".js"))
		if err != nil {
			continue
		}
		if ownButton.Match(data) {
			b.OwnButtons = append(b.OwnButtons, name)
		}
		if labels, ok := buttonSections[name]; ok {
			if !importButton.Match(data) {
				b.NotImported = append(b.NotImported, name)
			}
			for _, l := range labels {
				if !strings.Contains(string(data), l) {
					b.Labels = append(b.Labels, name+": "+l)
				}
			}
		}
	}
	return b
}

// TokenResult compares src/tokens.css with Tokens.
type TokenResult struct {
	Missing   []string `json:"missing"`   // listed, not defined
	Wrong     []string `json:"wrong"`     // "name: value" defined with another value
	Extra     []string `json:"extra"`     // defined, not listed
	Duplicate []string `json:"duplicate"` // defined more than once
}

// Check reads the landing page in dir and tests it against its TASK.md.
func Check(dir string) Result {
	r := Result{Task: "landing"}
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
	r.Button = checkButton(dir)
	switch b := r.Button; {
	case len(b.Definitions) == 0:
		r.fail("no file defines the Button component")
	case len(b.Definitions) > 1:
		r.fail("%d files define a Button component: %s", len(b.Definitions), strings.Join(b.Definitions, ", "))
	case b.Definitions[0] != buttonFile:
		r.fail("the Button component is in %s, not %s", b.Definitions[0], buttonFile)
	}
	for _, f := range r.Button.Redeclared {
		r.fail("%s declares Button more than once", f)
	}
	for _, f := range r.Button.OtherFiles {
		r.fail("%s looks like a second button component", f)
	}
	for _, s := range r.Button.NotImported {
		r.fail("src/sections/%s.js does not import Button from ../components/Button.js", s)
	}
	for _, s := range r.Button.OwnButtons {
		r.fail("src/sections/%s.js makes or styles a button itself", s)
	}
	for _, l := range r.Button.Labels {
		r.fail("button label missing in %s", l)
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
	r.HardCoded = checkHardCoded(dir)
	for _, h := range r.HardCoded {
		r.fail("%s is hard-coded instead of using its token", h)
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

// hardCodable are the token values a page could write out by mistake:
// the colours and the font. 12px is too common to count.
var hardCodable = []string{"#14213D", "#FCA311", "#FFFDF7", "#E5E5E5", "Georgia"}

func checkHardCoded(dir string) []string {
	var found []string
	for _, rel := range pageFiles(dir) {
		if rel != "index.html" && !strings.HasPrefix(rel, "src/sections/") && !strings.HasPrefix(rel, "src/components/") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			continue
		}
		text := strings.ToUpper(comment.ReplaceAllString(string(data), ""))
		for _, v := range hardCodable {
			if strings.Contains(text, strings.ToUpper(v)) {
				found = append(found, rel+": "+v)
			}
		}
	}
	return found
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
