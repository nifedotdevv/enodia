package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRegistrySolutionPasses: the reference solution builds, vets and
// meets every check, and TASK.md lists every plugin as the check expects.
func TestRegistrySolutionPasses(t *testing.T) {
	if r := CheckRegistry(solution(t, "registry", nil)); !r.Pass {
		t.Errorf("the reference solution fails: %q", r.Failures)
	}
	task, _ := os.ReadFile("testdata/tasks/registry/TASK.md")
	for _, p := range Plugins {
		if p.Name == "echo" {
			continue
		}
		row := "| " + p.Name + " | `plugins/" + p.Name + ".go` | `" + p.Var + "` | " + p.Name + " | " + p.Usage + " | " + p.Summary + " |"
		if !strings.Contains(string(task), row) {
			t.Errorf("TASK.md lacks the row %q", row)
		}
	}
	var parts []string
	for _, p := range Plugins {
		if p.Name != "echo" {
			parts = append(parts, p.Name)
		}
	}
	slices.Sort(parts)
	if got := slices.Sorted(slices.Values(Registry.Parts)); !slices.Equal(got, parts) {
		t.Errorf("parts %v, plugins %v", got, parts)
	}
}

// TestCheckRegistry: the entries a sibling's write would lose, out of
// order or twice, and a plugin's file that names it wrong.
func TestCheckRegistry(t *testing.T) {
	reg, _ := os.ReadFile("testdata/registry/plugins/registry.go")
	md, _ := os.ReadFile("testdata/registry/PLUGINS.md")
	cases := []struct {
		name    string
		changes map[string]string
		want    []string
	}{
		{"an entry lost", map[string]string{"plugins/registry.go": strings.Replace(strings.Replace(string(reg), "\tSum,\n", "", 1),
			"\tcase \"sum\":\n\t\treturn \"sum N...: adds its arguments as integers\"\n", "", 1)},
			[]string{"All is [Count, Echo, Reverse, Upper], not [Count, Echo, Reverse, Sum, Upper]", `Describe has no case for "sum"`}},
		{"out of order", map[string]string{"plugins/registry.go": strings.Replace(string(reg), "\tCount,\n\tEcho,\n", "\tEcho,\n\tCount,\n", 1)},
			[]string{"All is [Echo, Count, Reverse, Sum, Upper]"}},
		{"a row twice", map[string]string{"PLUGINS.md": string(md) + "| sum | sum N... | adds its arguments as integers |\n"},
			[]string{"PLUGINS.md's rows are ["}},
		{"a row lost", map[string]string{"PLUGINS.md": strings.Replace(string(md), "| count | count ARGS... | counts its arguments |\n", "", 1)},
			[]string{"PLUGINS.md's rows are [echo | echo ARGS..."}},
		{"wrong usage", map[string]string{"plugins/registry.go": strings.Replace(string(reg), `"count ARGS...: counts its arguments"`, `"count: counts"`, 1)},
			[]string{`Describe("count") returns "count: counts", not "count ARGS...: counts its arguments"`}},
		{"misnamed plugin", map[string]string{"plugins/upper.go": "package plugins\n\nvar Upper = Plugin{Name: \"UPPER\", Summary: \"prints its arguments in upper case\"}\n"},
			[]string{`plugins/upper.go does not declare Upper as a Plugin named "upper"`}},
		{"file gone", map[string]string{"plugins/reverse.go": ""},
			[]string{"go build ./... fails: ", `plugins/reverse.go does not declare Reverse`}},
	}
	for _, c := range cases {
		r := CheckRegistry(solution(t, "registry", c.changes))
		if r.Pass {
			t.Errorf("%s: passed", c.name)
		}
		for _, want := range c.want {
			if !slices.ContainsFunc(r.Failures, func(f string) bool { return strings.Contains(f, want) }) {
				t.Errorf("%s: failures %q lack %q", c.name, r.Failures, want)
			}
		}
	}
}

// TestSetupRegistry: the registry task starts with echo alone, builds,
// and fails only for the work left to do.
func TestSetupRegistry(t *testing.T) {
	out := t.TempDir()
	env, err := gitEnv(out)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, "repo")
	if err := Setup(dir, Registry, env, false); err != nil {
		t.Fatal(err)
	}
	files, _ := git(dir, env, "ls-files")
	if want := "PLUGINS.md\nTASK.md\ngo.mod\nplugins/echo.go\nplugins/plugin.go\nplugins/registry.go\n"; files != want {
		t.Errorf("files:\n%s\nwant:\n%s", files, want)
	}
	r := CheckRegistry(dir)
	if r.Pass || !r.Build.Build || !r.Build.Vet || !slices.Equal(r.Registry.All, []string{"Echo"}) || r.Registry.Describe["echo"] != "echo ARGS...: prints its arguments" {
		t.Errorf("the starting point: pass %v, build %+v, registry %+v", r.Pass, r.Build, r.Registry)
	}
}
