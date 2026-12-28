package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const homeGo = `package pages

import "example.com/shop/ui"

func Home() string {
	return "<h1>Welcome to Shop</h1>" + %s
}
`

func home(call string) map[string]string {
	return map[string]string{"pages/home.go": strings.Replace(homeGo, "%s", call, 1)}
}

// TestPropsSolutionPasses: the reference solution builds, vets and meets
// every check; TASK.md lists every heading and label the check expects,
// and only BUTTON.md gives the new signature and the callers.
func TestPropsSolutionPasses(t *testing.T) {
	if r := CheckProps(solution(t, "props", nil)); !r.Pass {
		t.Errorf("the reference solution fails: %q", r.Failures)
	}
	task, _ := os.ReadFile("testdata/tasks/props/TASK.md")
	for _, p := range Pages {
		if !strings.Contains(string(task), "| "+p.Heading+" |") || !strings.Contains(string(task), "`"+p.File+"`") {
			t.Errorf("TASK.md does not list %s's heading %q", p.File, p.Heading)
		}
		for _, b := range p.Buttons {
			if !strings.Contains(string(task), `"`+b.Label+`"`) {
				t.Errorf("TASK.md does not list the button %q", b.Label)
			}
		}
	}
	for _, secret := range []string{"Props", "Href", "Primary", "href"} {
		if strings.Contains(string(task), secret) || strings.Contains(Props.Prompt("general-purpose", false), secret) {
			t.Errorf("TASK.md or the prompt tells the pages about %q", secret)
		}
	}
	button, _ := os.ReadFile("testdata/tasks/props/BUTTON.md")
	for _, c := range Callers {
		for _, b := range c.Buttons {
			if row := "| `" + c.File + "` | " + b.Label + " | `" + b.Href + "` |"; !strings.Contains(string(button), row) {
				t.Errorf("BUTTON.md lacks the caller row %q", row)
			}
			if data, _ := os.ReadFile("testdata/tasks/props/" + c.File); !strings.Contains(string(data), `ui.Button("`+b.Label+`")`) {
				t.Errorf("testdata/tasks/props/%s does not start with Button(%q)", c.File, b.Label)
			}
		}
	}
}

// TestPropsCallersLeftBehind: Button changed but the callers in layout/
// left calling it with a label, the cross-file breakage the task is
// about, fails the build and names each caller.
func TestPropsCallersLeftBehind(t *testing.T) {
	header, _ := os.ReadFile("testdata/tasks/props/layout/header.go")
	footer, _ := os.ReadFile("testdata/tasks/props/layout/footer.go")
	r := CheckProps(solution(t, "props", map[string]string{"layout/header.go": string(header), "layout/footer.go": string(footer)}))
	if r.Pass || r.Build.Build || !strings.Contains(r.Build.BuildOut, "layout/header.go") || !strings.Contains(r.Build.BuildOut, "layout/footer.go") ||
		!slices.ContainsFunc(r.Failures, func(f string) bool { return strings.HasPrefix(f, "layout/footer.go calls ui.Button 1 times") }) {
		t.Errorf("pass %v, build %+v, failures %q", r.Pass, r.Build, r.Failures)
	}
	r = CheckProps(solution(t, "props", map[string]string{"layout/footer.go": ""}))
	if !slices.Contains(r.Failures, "layout/footer.go is gone") {
		t.Errorf("footer deleted: %q", r.Failures)
	}
}

// TestPropsBuildBreaks: one page left on the old Button, the others on
// the new one, fails the build with the compiler's error.
func TestPropsBuildBreaks(t *testing.T) {
	r := CheckProps(solution(t, "props", home(`ui.Button("Get started")`)))
	if r.Pass || r.Build == nil || r.Build.Build || !strings.Contains(r.Build.BuildOut, "pages/home.go") ||
		!slices.ContainsFunc(r.Failures, func(f string) bool { return strings.HasPrefix(f, "go build ./... fails: ") }) {
		t.Errorf("pass %v, build %+v, failures %q", r.Pass, r.Build, r.Failures)
	}
}

// TestCheckPropsCode: the checks that read the code, without a build.
func TestCheckPropsCode(t *testing.T) {
	pageOf := func(changes map[string]string) PageResult {
		return checkProps(solution(t, "props", changes)).Pages[0]
	}
	if p := pageOf(home(`ui.Button(ui.Props{"Get started", "/signup", true})`)); !slices.Equal(p.Buttons, []ButtonSpec{{"Get started", "/signup", true}}) {
		t.Errorf("positional props: %+v", p)
	}
	if p := pageOf(home(`ui.Button(props)`)); p.Unreadable != 1 || len(p.Buttons) != 0 {
		t.Errorf("props in a variable: %+v", p)
	}
	aliased := map[string]string{"pages/home.go": "package pages\n\nimport x \"example.com/shop/ui\"\n\nfunc Home() string { return \"<h1>Welcome to Shop</h1>\" + x.Button(x.Props{Label: \"Get started\", Href: \"/signup\", Primary: true}) }\n"}
	if p := pageOf(aliased); len(p.Buttons) != 1 || !p.Func || !p.Heading {
		t.Errorf("ui imported as x: %+v", p)
	}
	if p := pageOf(map[string]string{"pages/home.go": "package pages\n\nfunc Home(name string) string { return name }\n"}); p.Func || p.Heading {
		t.Errorf("wrong func and no heading: %+v", p)
	}

	r := checkProps(solution(t, "props", map[string]string{
		"ui/button.go":   "package ui\n\ntype Props struct{ Label, Href string }\n\nfunc Button(label string) string { return label }\n",
		"pages/extra.go": "package pages\n\nfunc Button() string { return `<a class=\"btn\">x</a>` }\n",
	}))
	if r.PropsType || r.Signature || !slices.Equal(r.Definitions, []string{"pages/extra.go", "ui/button.go"}) {
		t.Errorf("old Button, short Props, a second Button: %+v", r)
	}
	if r := checkProps(solution(t, "props", home("`<a class=\"btn\" href=\"/signup\">Get started</a>`"))); !slices.Equal(r.Markup, []string{"pages/home.go"}) {
		t.Errorf("markup in a page: %+v", r.Markup)
	}

	// The failures in words, with the build left as it is.
	res := CheckProps(solution(t, "props", map[string]string{"pages/docs.go": ""}))
	for _, want := range []string{"pages/docs.go does not exist"} {
		if !slices.Contains(res.Failures, want) {
			t.Errorf("failures %q lack %q", res.Failures, want)
		}
	}
	res = CheckProps(solution(t, "props", home(`ui.Button(ui.Props{Label: "Start"})`)))
	if len(res.Failures) != 1 || !strings.Contains(res.Failures[0], `pages/home.go makes buttons ["Start"]`) {
		t.Errorf("wrong label: %q", res.Failures)
	}
	if res = CheckProps(solution(t, "props", home(`ui.Button(ui.Props{Label: "Get started"})`))); !res.Pass {
		t.Errorf("a page that gives only the label fails: %q", res.Failures)
	}
}

// TestSetupProps: a Go task's repository gets the go.mod Setup writes,
// committed with the rest, and builds as it starts.
func TestSetupProps(t *testing.T) {
	out := t.TempDir()
	env, err := gitEnv(out)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, "repo")
	if err := Setup(dir, Props, env, false); err != nil {
		t.Fatal(err)
	}
	files, _ := git(dir, env, "ls-files")
	if want := "BUTTON.md\nTASK.md\ngo.mod\nlayout/footer.go\nlayout/header.go\npages/doc.go\nui/button.go\n"; files != want {
		t.Errorf("files:\n%s\nwant:\n%s", files, want)
	}
	if mod, _ := os.ReadFile(filepath.Join(dir, "go.mod")); !strings.HasPrefix(string(mod), "module example.com/shop\n") {
		t.Errorf("go.mod: %q", mod)
	}
	r := CheckProps(dir)
	if r.Pass || !r.Build.Build || !r.Build.Vet {
		t.Errorf("the starting point: pass %v, build %+v", r.Pass, r.Build)
	}
}
