package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// read returns a file of the repository's git folder, and whether it exists.
func gitFile(t *testing.T, r *gittest.Repo, name string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.Dir, ".git", name))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data), true
}

// mergeCLI is a repository with its own merge settings untouched, and a
// stand-in binary for the driver line.
func mergeCLI(t *testing.T) (*gittest.Repo, func(args ...string) (int, string)) {
	t.Helper()
	gittest.Slow(t)
	isolate(t)
	r := gittest.NewRepo(t)
	exe := filepath.Join(t.TempDir(), "enodia")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return r, func(args ...string) (int, string) {
		c, out, errOut := testCLI(r)
		c.exe = exe
		var code int
		if args[0] == "install" {
			code = c.install(args[1:])
		} else {
			code = c.uninstall(args[1:])
		}
		return code, out.String() + errOut.String()
	}
}

func TestInstallMergeDriverAndBack(t *testing.T) {
	for name, c := range map[string]struct {
		patterns []string
		attrs    string // info/attributes before; "-" for none
	}{
		"every file":                   {nil, "-"},
		"patterns, no file":            {[]string{"*.go", "*.md"}, "-"},
		"patterns after lines":         {[]string{"*.go"}, "*.x text\n"},
		"patterns after an unfinished": {[]string{"*.go"}, "*.x text"},
	} {
		t.Run(name, func(t *testing.T) {
			r, run := mergeCLI(t)
			path := filepath.Join(r.Dir, ".git", "info", "attributes")
			if c.attrs != "-" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(c.attrs), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			config, _ := gitFile(t, r, "config")
			attrs, had := gitFile(t, r, "info/attributes")

			args := append([]string{"install", "merge-driver"}, c.patterns...)
			if code, out := run(args...); code != 0 {
				t.Fatalf("install: %d\n%s", code, out)
			}
			once, _ := gitFile(t, r, "config")
			onceAttrs, _ := gitFile(t, r, "info/attributes")
			if code, out := run(args...); code != 0 {
				t.Fatalf("second install: %d\n%s", code, out)
			}
			if twice, _ := gitFile(t, r, "config"); twice != once {
				t.Errorf("a second install changed the config:\n%s", twice)
			}
			if twice, _ := gitFile(t, r, "info/attributes"); twice != onceAttrs {
				t.Errorf("a second install changed info/attributes:\n%s", twice)
			}
			if code, out := run("uninstall", "merge-driver"); code != 0 {
				t.Fatalf("uninstall: %d\n%s", code, out)
			}
			if got, _ := gitFile(t, r, "config"); got != config {
				t.Errorf("config after uninstall:\n%q\nwant:\n%q", got, config)
			}
			if got, has := gitFile(t, r, "info/attributes"); got != attrs || has != had {
				t.Errorf("info/attributes after uninstall: %q (%v), want %q (%v)", got, has, attrs, had)
			}
		})
	}
}

// merge.default reaches only files with no merge attribute of their own.
func TestInstallMergeDriverKeepsAttributes(t *testing.T) {
	r, run := mergeCLI(t)
	r.Write(r.Dir, ".gitattributes", "*.md merge=union\n*.bin binary\n")
	if code, out := run("install", "merge-driver"); code != 0 {
		t.Fatalf("install: %d\n%s", code, out)
	}
	got := r.Run(r.Dir, "check-attr", "merge", "--", "a.md", "a.bin", "a.go")
	if !strings.Contains(got, "a.md: merge: union") || !strings.Contains(got, "a.bin: merge: unset") ||
		!strings.Contains(got, "a.go: merge: unspecified") {
		t.Errorf("attributes:\n%s", got)
	}
	if data, _ := os.ReadFile(filepath.Join(r.Dir, ".gitattributes")); string(data) != "*.md merge=union\n*.bin binary\n" {
		t.Errorf(".gitattributes changed: %q", data)
	}
}

func TestInstallMergeDriverKeepsDefault(t *testing.T) {
	r, run := mergeCLI(t)
	r.Run(r.Dir, "config", "merge.default", "mine")
	before, _ := gitFile(t, r, "config")
	code, out := run("install", "merge-driver")
	if code != 1 || !strings.Contains(out, `already "mine"`) {
		t.Errorf("install: %d\n%s", code, out)
	}
	if after, _ := gitFile(t, r, "config"); after != before {
		t.Errorf("config changed:\n%s", after)
	}
	if code, out := run("install", "merge-driver", "*.go"); code != 0 {
		t.Fatalf("install with a pattern: %d\n%s", code, out)
	}
	run("uninstall", "merge-driver")
	if after, _ := gitFile(t, r, "config"); after != before {
		t.Errorf("config after uninstall:\n%s", after)
	}
}

func TestInstallMergeDriverRefusesPatterns(t *testing.T) {
	_, run := mergeCLI(t)
	for _, p := range []string{"a b", "", "#x", "!x", "[attr]x", "-x", "a\nb"} {
		if code, out := run("install", "merge-driver", p); code != 2 {
			t.Errorf("%q: %d\n%s", p, code, out)
		}
	}
}

func TestDoctorMergeDriver(t *testing.T) {
	r, run := mergeCLI(t)
	doctor := func() string {
		c, out, _ := testCLI(r)
		c.doctor(nil)
		return out.String()
	}
	if out := doctor(); strings.Contains(out, "merge driver") {
		t.Errorf("not installed, but doctor says:\n%s", out)
	}
	if code, out := run("install", "merge-driver"); code != 0 {
		t.Fatalf("install: %d\n%s", code, out)
	}
	if out := doctor(); !strings.Contains(out, "✓ merge driver installed") {
		t.Errorf("doctor:\n%s", out)
	}
	command := r.Run(r.Dir, "config", "merge.enodia.driver")
	exe := strings.Split(command, "'")[1]
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if out := doctor(); !strings.Contains(out, "✗ the merge driver's binary") {
		t.Errorf("doctor with the binary gone:\n%s", out)
	}
}
