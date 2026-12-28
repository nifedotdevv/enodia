package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// page copies the landing task's reference solution into a temp folder
// and applies changes, as solution does.
func page(t *testing.T, changes map[string]string) string {
	t.Helper()
	return solution(t, "landing", changes)
}

// solution copies testdata/<task> into a temp folder and applies
// changes: a path with content writes the file, with "" removes it.
func solution(t *testing.T, task string, changes map[string]string) string {
	t.Helper()
	dir, src := t.TempDir(), "testdata/"+task
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, strings.TrimPrefix(path, src))
		os.MkdirAll(filepath.Dir(target), 0o755)
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range changes {
		path := filepath.Join(dir, rel)
		if content == "" {
			os.Remove(path)
			continue
		}
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// failsWith checks that the page fails, with a failure containing want.
func failsWith(t *testing.T, name string, changes map[string]string, want string) {
	t.Helper()
	r := Check(page(t, changes))
	if r.Pass || !slices.ContainsFunc(r.Failures, func(f string) bool { return strings.Contains(f, want) }) {
		t.Errorf("%s: pass %v, failures %q; want one containing %q", name, r.Pass, r.Failures, want)
	}
}

// TestSolutionPasses: the reference solution meets every check, and
// TASK.md lists exactly the tokens the checker expects.
func TestSolutionPasses(t *testing.T) {
	if r := Check(page(t, nil)); !r.Pass {
		t.Errorf("the reference solution fails: %q", r.Failures)
	}
	task, _ := os.ReadFile("testdata/tasks/landing/TASK.md")
	for _, tok := range Tokens {
		if !strings.Contains(string(task), tok[0]+": "+tok[1]+";") {
			t.Errorf("TASK.md does not list %s: %s", tok[0], tok[1])
		}
	}
}

func TestCheckSections(t *testing.T) {
	failsWith(t, "missing", map[string]string{"src/sections/faq.js": ""}, "src/sections/faq.js does not exist")
	failsWith(t, "no default export", map[string]string{"src/sections/features.js": "export function features() {}\n"},
		"src/sections/features.js has no default export")
	index, _ := os.ReadFile("testdata/landing/index.html")
	failsWith(t, "not loaded", map[string]string{"index.html": strings.Replace(string(index), `import pricing from "./src/sections/pricing.js";`, "", 1)},
		"index.html does not load src/sections/pricing.js")
	failsWith(t, "no index", map[string]string{"index.html": ""}, "index.html does not load src/sections/hero.js")
}

func TestCheckButton(t *testing.T) {
	hero, _ := os.ReadFile("testdata/landing/src/sections/hero.js")
	failsWith(t, "second definition", map[string]string{"src/sections/faq.js": "export default function faq() {}\nfunction Button() {}\n"},
		"2 files define a Button component: src/components/Button.js, src/sections/faq.js")
	failsWith(t, "second file", map[string]string{"src/components/PrimaryButton.js": "export const PrimaryButton = () => null;\n"},
		"src/components/PrimaryButton.js looks like a second button component")
	failsWith(t, "none", map[string]string{"src/components/Button.js": ""}, "no file defines the Button component")
	failsWith(t, "elsewhere", map[string]string{"src/components/Button.js": "", "src/ui.js": "export function Button() {}\n"},
		"the Button component is in src/ui.js")
	failsWith(t, "not imported", map[string]string{"src/sections/hero.js": strings.Replace(string(hero), `import { Button } from "../components/Button.js";`, "", 1)},
		"src/sections/hero.js does not import Button")
	failsWith(t, "own button", map[string]string{"src/sections/faq.js": "export default function faq() { return `<button>Ask</button>`; }\n"},
		"src/sections/faq.js makes or styles a button itself")
	failsWith(t, "styles buttons", map[string]string{"src/sections/faq.js": "export default function faq() {}\nconst css = `section button { color: red }`;\n"},
		"src/sections/faq.js makes or styles a button itself")
	failsWith(t, "label", map[string]string{"src/sections/hero.js": strings.Replace(string(hero), "Get Lantern", "Download", 1)},
		"button label missing in hero: Get Lantern")
	if r := Check(page(t, map[string]string{"src/sections/hero.js": strings.Replace(string(hero), "{ Button }", "{ Button as B }", 1)})); !r.Pass {
		t.Errorf("an aliased import: %q", r.Failures)
	}
}

// A file that two agents each wrote the Button into, combined, is not one
// Button: JavaScript refuses the second declaration.
func TestCheckButtonDeclaredTwice(t *testing.T) {
	js, err := os.ReadFile("testdata/landing/src/components/Button.js")
	if err != nil {
		t.Fatal(err)
	}
	failsWith(t, "declared twice", map[string]string{buttonFile: string(js) + string(js)},
		buttonFile+" declares Button more than once")
	commented := "// function Button was here\n/* const Button = 1 */\n" + string(js)
	if r := Check(page(t, map[string]string{buttonFile: commented})); !r.Pass {
		t.Errorf("a Button named in comments fails: %q", r.Failures)
	}
}

func TestCheckHardCoded(t *testing.T) {
	css, _ := os.ReadFile("testdata/landing/src/components/Button.css")
	failsWith(t, "colour in the Button", map[string]string{"src/components/Button.css": strings.Replace(string(css), "var(--lantern-flame)", "#fca311", 1)},
		"src/components/Button.css: #FCA311 is hard-coded")
	failsWith(t, "font in a section", map[string]string{"src/sections/faq.js": "export default function faq() { return `<p style=\"font-family: Georgia\">`; }\n"},
		"src/sections/faq.js: Georgia is hard-coded")
	failsWith(t, "colour in index.html", map[string]string{"index.html": "<style>body { background: #FFFDF7 }</style>\n"},
		"index.html: #FFFDF7 is hard-coded")
	if r := Check(page(t, map[string]string{"src/components/Button.css": string(css) + "/* flame is #FCA311 */\n"})); !r.Pass {
		t.Errorf("a value in a comment: %q", r.Failures)
	}
}

func TestCheckTokens(t *testing.T) {
	const ok = ":root {\n  --lantern-ink: #14213D;\n  --lantern-flame: #FCA311;\n  --lantern-paper: #FFFDF7;\n  --lantern-mist: #E5E5E5;\n  --lantern-radius: 12px;\n  --lantern-font: Georgia, serif;\n}\n"
	if r := Check(page(t, map[string]string{"src/tokens.css": strings.ReplaceAll(ok, "#14213D", "#14213d") + "/* --lantern-x: 1px; */\n"})); !r.Pass {
		t.Errorf("lower-case hex and a commented-out token: %q", r.Failures)
	}
	failsWith(t, "missing", map[string]string{"src/tokens.css": strings.Replace(ok, "  --lantern-mist: #E5E5E5;\n", "", 1)},
		"token --lantern-mist is missing")
	failsWith(t, "wrong value", map[string]string{"src/tokens.css": strings.Replace(ok, "12px", "8px", 1)},
		"token --lantern-radius: 8px, not the value")
	failsWith(t, "extra", map[string]string{"src/tokens.css": strings.Replace(ok, "}", "  --lantern-shadow: 0 1px 2px;\n}", 1)},
		"defines --lantern-shadow, which TASK.md does not list")
	failsWith(t, "twice", map[string]string{"src/tokens.css": ok + ":root { --lantern-ink: #14213D; }\n"},
		"defines --lantern-ink more than once")
	failsWith(t, "no file", map[string]string{"src/tokens.css": ""}, "token --lantern-ink is missing")
}
