package mergedriver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/gitx"
)

// The test binary stands in for enodia, so git can run the driver.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "merge-driver" {
		os.Exit(Run(context.Background(), gitx.New(), ".", os.Args[2:], os.Stderr))
	}
	os.Exit(m.Run())
}

// sides is one file's content at the base and on each branch; "-" for a file
// the base doesn't have.
type sides struct{ base, ours, theirs string }

// merged is how a `git merge` of branch other into main left the repository.
type merged struct {
	failed bool
	output string
	files  map[string]string
	stages string
}

// merge makes a repository with the files, merges one branch into the other
// with driver as merge.default ("" for no driver), and reports.
func merge(t *testing.T, driver string, files map[string]sides) merged {
	t.Helper()
	gittest.Slow(t)
	r := gittest.NewRepo(t)
	write := func(pick func(sides) string) {
		for path, s := range files {
			if c := pick(s); c != "-" {
				r.Write(r.Dir, path, c)
			}
		}
	}
	write(func(s sides) string { return s.base })
	r.Write(r.Dir, "keep", "x\n")
	r.Commit(r.Dir, "base")
	r.Run(r.Dir, "branch", "other")
	write(func(s sides) string { return s.ours })
	r.Commit(r.Dir, "ours")
	r.Run(r.Dir, "checkout", "-q", "other")
	write(func(s sides) string { return s.theirs })
	r.Commit(r.Dir, "theirs")
	r.Run(r.Dir, "checkout", "-q", "main")
	if driver != "" {
		r.Run(r.Dir, "config", "merge.default", "enodia")
		r.Run(r.Dir, "config", "merge.enodia.driver", driver)
	}
	cmd := exec.Command("git", "-C", r.Dir, "merge", "--no-edit", "other")
	cmd.Env = append(os.Environ(), r.Vars()...)
	out, err := cmd.CombinedOutput()
	m := merged{failed: err != nil, output: string(out), files: map[string]string{}, stages: r.Run(r.Dir, "ls-files", "-s")}
	for path := range files {
		data, err := os.ReadFile(filepath.Join(r.Dir, path))
		if err != nil {
			t.Fatal(err)
		}
		m.files[path] = string(data)
	}
	return m
}

func command(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Command(exe)
}

var additive = map[string]sides{"list file.go": {"a\nz\n", "a\nb\n}\nz\n", "a\nc\n}\nz\n"}}

func TestDriverCombinesAdditions(t *testing.T) {
	m := merge(t, command(t), additive)
	if m.failed || m.files["list file.go"] != "a\nb\n}\nc\n}\nz\n" {
		t.Errorf("merge failed=%v, file %q\n%s", m.failed, m.files["list file.go"], m.output)
	}
	if want := "enodia: combined both sides' additions in list file.go (1 hunk); review it"; !strings.Contains(m.output, want) {
		t.Errorf("output misses %q:\n%s", want, m.output)
	}
}

// What the driver may not combine comes out as git alone leaves it: the same
// markers and the same index.
func TestDriverLeavesConflicts(t *testing.T) {
	for name, files := range map[string]map[string]sides{
		"a changed line": {"f": {"a\nz\n", "a\nb\nz\n", "a\nc\nZ\n"}},
		"add/add":        {"f": {"-", "a\n", "b\n"}},
		"lockfile":       {"go.sum": {"a\n", "a\nb\n", "a\nc\n"}},
		"binary":         {"f": {"a\x00\n", "a\x00\nb\n", "a\x00\nc\n"}},
		"linguist-generated": {
			".gitattributes": {"f linguist-generated\n", "f linguist-generated\n", "f linguist-generated\n"},
			"f":              {"a\n", "a\nb\n", "a\nc\n"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			plain, driven := merge(t, "", files), merge(t, command(t), files)
			if !plain.failed || !driven.failed {
				t.Fatalf("merge failed: %v without, %v with\n%s", plain.failed, driven.failed, driven.output)
			}
			for path, want := range plain.files {
				if driven.files[path] != want {
					t.Errorf("%s = %q, want %q", path, driven.files[path], want)
				}
			}
			if driven.stages != plain.stages {
				t.Errorf("index:\n%s\nwant:\n%s", driven.stages, plain.stages)
			}
			if strings.Contains(driven.output, "combined") {
				t.Errorf("output:\n%s", driven.output)
			}
		})
	}
}

// A file both sides changed without a conflict is git's own merge.
func TestDriverCleanMerge(t *testing.T) {
	files := map[string]sides{"f": {
		"func a() {\n}\n\nfunc b() {\n}\n",
		"func new() {\n}\n\nfunc a() {\n}\n\nfunc b() {\n}\n",
		"func a() {\n}\n\nfunc b() {\n\treturn\n}\n",
	}}
	plain, driven := merge(t, "", files), merge(t, command(t), files)
	if plain.failed || driven.failed || driven.files["f"] != plain.files["f"] {
		t.Errorf("failed %v/%v, file %q, want %q", plain.failed, driven.failed, driven.files["f"], plain.files["f"])
	}
	if strings.Contains(driven.output, "enodia") {
		t.Errorf("output:\n%s", driven.output)
	}
}

// A driver that is gone or that fails leaves git's conflict, never our side
// alone.
func TestDriverMissingOrFailing(t *testing.T) {
	files := map[string]sides{"f": {"a\nz\n", "a\nb\nz\n", "a\nc\nz\n"}, "g": {"1\n2\n3\n4\n5\n", "one\n2\n3\n4\n5\n", "1\n2\n3\n4\nfive\n"}}
	plain := merge(t, "", files)
	failing := filepath.Join(t.TempDir(), "enodia")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, exe := range map[string]string{"missing": "/nonexistent/it's gone", "failing": failing} {
		t.Run(name, func(t *testing.T) {
			m := merge(t, Command(exe), files)
			if !m.failed || m.files["f"] != plain.files["f"] || m.files["g"] != plain.files["g"] {
				t.Errorf("failed=%v f=%q g=%q\n%s", m.failed, m.files["f"], m.files["g"], m.output)
			}
		})
	}
}

// Branch names reach the shell line git builds: git quotes them, so one that
// reads as a command is never run.
func TestDriverLabelsAreNotRun(t *testing.T) {
	gittest.Slow(t)
	for name, driver := range map[string]string{"working": command(t), "missing": Command("/nonexistent/enodia")} {
		t.Run(name, func(t *testing.T) {
			r := gittest.NewRepo(t)
			branch := "x$(touch${IFS}pwned)';touch${IFS}pwned;'"
			r.Write(r.Dir, "f", "a\nz\n")
			r.Commit(r.Dir, "base")
			r.Run(r.Dir, "checkout", "-q", "-b", branch)
			r.Write(r.Dir, "f", "a\nb\nz\n")
			r.Commit(r.Dir, "theirs")
			r.Run(r.Dir, "checkout", "-q", "main")
			r.Write(r.Dir, "f", "a\nc\nz\n")
			r.Commit(r.Dir, "ours")
			r.Run(r.Dir, "config", "merge.default", "enodia")
			r.Run(r.Dir, "config", "merge.enodia.driver", driver)
			cmd := exec.Command("git", "-C", r.Dir, "merge", "--no-edit", branch)
			cmd.Env = append(os.Environ(), r.Vars()...)
			out, _ := cmd.CombinedOutput()
			if _, err := os.Stat(filepath.Join(r.Dir, "pwned")); err == nil {
				t.Fatalf("a branch name ran as a command:\n%s", out)
			}
			data, err := os.ReadFile(filepath.Join(r.Dir, "f"))
			if err != nil || !strings.Contains(string(data), "b\n") || !strings.Contains(string(data), "c\n") {
				t.Errorf("f = %q, %v\n%s", data, err, out)
			}
		})
	}
}

// Merging the two common ancestors of a criss-cross is git's own text merge:
// the driver runs for the real merge only.
func TestDriverCrissCross(t *testing.T) {
	gittest.Slow(t)
	r := gittest.NewRepo(t)
	commit := func(content, msg string) {
		r.Write(r.Dir, "f", content)
		r.Commit(r.Dir, msg)
	}
	commit("1\n2\n3\n4\n5\n", "base")
	r.Run(r.Dir, "branch", "other")
	commit("one\n2\n3\n4\n5\n", "a")
	r.Run(r.Dir, "branch", "a")
	r.Run(r.Dir, "checkout", "-q", "other")
	commit("1\n2\n3\n4\nfive\n", "b")
	r.Run(r.Dir, "branch", "b")
	r.Run(r.Dir, "merge", "-q", "--no-edit", "a")
	r.Run(r.Dir, "checkout", "-q", "main")
	r.Run(r.Dir, "merge", "-q", "--no-edit", "b")
	commit("one\nx\n2\n3\n4\nfive\n", "main")
	r.Run(r.Dir, "checkout", "-q", "other")
	commit("one\n2\n3\n4\ny\nfive\n", "other")
	r.Run(r.Dir, "checkout", "-q", "main")
	if bases := strings.Fields(r.Run(r.Dir, "merge-base", "--all", "main", "other")); len(bases) != 2 {
		t.Fatalf("merge bases %v, want two", bases)
	}
	log := filepath.Join(t.TempDir(), "runs")
	r.Run(r.Dir, "config", "merge.default", "enodia")
	r.Run(r.Dir, "config", "merge.enodia.driver", "echo run >>"+quote(log)+"; "+command(t))
	r.Run(r.Dir, "config", "merge.enodia.recursive", "text")
	r.Run(r.Dir, "merge", "-q", "--no-edit", "other")
	if data, _ := os.ReadFile(log); string(data) != "run\n" {
		t.Errorf("driver runs: %q, want one", data)
	}
}
