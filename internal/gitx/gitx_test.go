package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCheckAllowed(t *testing.T) {
	tempIndex := "GIT_INDEX_FILE=" + filepath.Join(os.TempDir(), "enodia-index-123")
	oid1, oid2, zero := strings.Repeat("a1", 20), strings.Repeat("b2", 20), strings.Repeat("0", 40)
	tests := []struct {
		name string
		args []string
		env  []string
		ok   bool
	}{
		{"worktree list", []string{"worktree", "list", "--porcelain", "-z"}, nil, true},
		{"rev-parse", []string{"rev-parse", "HEAD"}, nil, true},
		{"merge-base", []string{"merge-base", "main", "HEAD"}, nil, true},
		{"diff", []string{"diff", "--name-status", "-z", "a", "b"}, nil, true},
		{"ls-files", []string{"ls-files", "-z"}, nil, true},
		{"status", []string{"status", "--porcelain"}, nil, true},
		{"write-tree", []string{"write-tree"}, nil, true},
		{"merge-tree", []string{"merge-tree", "--write-tree", "a", "b"}, nil, true},
		{"cat-file", []string{"cat-file", "-t", "HEAD"}, nil, true},
		{"check-ignore", []string{"check-ignore", "-z", "--stdin"}, nil, true},
		{"add with temp index", []string{"add", "-A"}, []string{tempIndex}, true},
		{"read-tree with temp index", []string{"read-tree", "HEAD"}, []string{tempIndex}, true},
		{"commit-tree without signing", []string{"commit-tree", "abc", "-p", "def", "--no-gpg-sign", "-m", "x"}, nil, true},
		{"config --get", []string{"config", "--get", "enodia.base"}, nil, true},
		{"config --type=bool --get", []string{"config", "--type=bool", "--get", "enodia.includeBaseWorktree"}, nil, true},
		{"hash-object -w --stdin", []string{"hash-object", "-w", "--stdin"}, nil, true},
		{"mktree", []string{"mktree"}, nil, true},
		{"mktree -z", []string{"mktree", "-z"}, nil, true},
		{"update-ref new ref", []string{"update-ref", "refs/enodia/claims", oid1, zero}, nil, true},
		{"update-ref from old", []string{"update-ref", "refs/enodia/claims", oid2, oid1}, nil, true},
		{"update-ref nested", []string{"update-ref", "refs/enodia/a/b-c_d.e", oid1, zero}, nil, true},
		{"update-ref sha256", []string{"update-ref", "refs/enodia/claims", strings.Repeat("ab", 32), strings.Repeat("0", 64)}, nil, true},

		{"merge-file -p", []string{"merge-file", "-p", "a", "b", "c"}, nil, true},
		{"merge-file -p with options", []string{"merge-file", "-p", "--diff3", "--quiet", "--diff-algorithm=histogram", "--marker-size=40", "-L", "--x", "a", "b", "c"}, nil, true},
		{"check-attr", []string{"check-attr", "-z", "linguist-generated", "--", "-f"}, nil, true},
		{"check-attr with merge", []string{"check-attr", "-z", "linguist-generated", "merge", "--", "f"}, nil, true},
		{"config --local --get", []string{"config", "--local", "--get", "merge.default"}, nil, true},
		{"config driver", []string{"config", "--local", "merge.enodia.driver", "x %O"}, nil, true},
		{"config merge.default", []string{"config", "--local", "merge.default", "enodia"}, nil, true},
		{"config unset driver", []string{"config", "--local", "--unset", "merge.enodia.driver"}, nil, true},
		{"config unset our default", []string{"config", "--local", "--unset", "merge.default", "^enodia$"}, nil, true},

		{"merge-file in place", []string{"merge-file", "a", "b", "c"}, nil, false},
		{"merge-file -p later", []string{"merge-file", "-q", "-p", "a", "b", "c"}, nil, false},
		{"merge-file other algorithm", []string{"merge-file", "-p", "--diff-algorithm=myers", "a", "b", "c"}, nil, false},
		{"merge-file other option", []string{"merge-file", "-p", "--object-id", "a", "b", "c"}, nil, false},
		{"merge-file option as file", []string{"merge-file", "-p", "a", "b", "--ours"}, nil, false},
		{"check-attr another", []string{"check-attr", "-z", "merge", "--", "f"}, nil, false},
		{"check-attr --stdin", []string{"check-attr", "--stdin", "-z", "--all"}, nil, false},
		{"config write other key", []string{"config", "--local", "core.hooksPath", "x"}, nil, false},
		{"config write other driver", []string{"config", "--local", "merge.other.driver", "x"}, nil, false},
		{"config default to another", []string{"config", "--local", "merge.default", "other"}, nil, false},
		{"config unset any default", []string{"config", "--local", "--unset", "merge.default"}, nil, false},
		{"config unset other", []string{"config", "--local", "--unset", "user.name"}, nil, false},
		{"config global write", []string{"config", "--global", "merge.default", "enodia"}, nil, false},
		{"config write without --local", []string{"config", "merge.enodia.driver", "x"}, nil, false},

		{"empty", nil, nil, false},
		{"commit", []string{"commit", "-m", "x"}, nil, false},
		{"push", []string{"push"}, nil, false},
		{"checkout", []string{"checkout", "main"}, nil, false},
		{"reset", []string{"reset", "--hard"}, nil, false},
		{"update-ref branch", []string{"update-ref", "refs/heads/x", oid1, zero}, nil, false},
		{"update-ref HEAD", []string{"update-ref", "HEAD", oid1, zero}, nil, false},
		{"update-ref without old", []string{"update-ref", "refs/enodia/claims", oid1}, nil, false},
		{"update-ref empty old", []string{"update-ref", "refs/enodia/claims", oid1, ""}, nil, false},
		{"update-ref old by name", []string{"update-ref", "refs/enodia/claims", oid1, "HEAD"}, nil, false},
		{"update-ref new by name", []string{"update-ref", "refs/enodia/claims", "HEAD", zero}, nil, false},
		{"update-ref short old", []string{"update-ref", "refs/enodia/claims", oid1, "abc1234"}, nil, false},
		{"update-ref uppercase", []string{"update-ref", "refs/enodia/claims", strings.ToUpper(oid1), zero}, nil, false},
		{"update-ref zero new deletes", []string{"update-ref", "refs/enodia/claims", zero, oid1}, nil, false},
		{"update-ref mixed lengths", []string{"update-ref", "refs/enodia/claims", strings.Repeat("ab", 32), zero}, nil, false},
		{"update-ref -d", []string{"update-ref", "-d", "refs/enodia/claims", oid1}, nil, false},
		{"update-ref --stdin", []string{"update-ref", "--stdin"}, nil, false},
		{"update-ref --no-deref", []string{"update-ref", "--no-deref", "refs/enodia/claims", oid1, zero}, nil, false},
		{"update-ref -m", []string{"update-ref", "-m", "x", "refs/enodia/claims", oid1, zero}, nil, false},
		{"update-ref prefix alone", []string{"update-ref", "refs/enodia/", oid1, zero}, nil, false},
		{"update-ref escapes", []string{"update-ref", "refs/enodia/../heads/main", oid1, zero}, nil, false},
		{"update-ref dot dot", []string{"update-ref", "refs/enodia/a..b", oid1, zero}, nil, false},
		{"update-ref lock", []string{"update-ref", "refs/enodia/claims.lock", oid1, zero}, nil, false},
		{"update-ref hidden", []string{"update-ref", "refs/enodia/.x", oid1, zero}, nil, false},
		{"update-ref trailing slash", []string{"update-ref", "refs/enodia/x/", oid1, zero}, nil, false},
		{"update-ref odd char", []string{"update-ref", "refs/enodia/a:b", oid1, zero}, nil, false},
		{"update-ref lookalike", []string{"update-ref", "refs/enodiax/claims", oid1, zero}, nil, false},
		{"hash-object a file", []string{"hash-object", "-w", "secret.txt"}, nil, false},
		{"hash-object --stdin-paths", []string{"hash-object", "-w", "--stdin-paths"}, nil, false},
		{"hash-object without -w", []string{"hash-object", "--stdin"}, nil, false},
		{"hash-object --literally", []string{"hash-object", "-w", "--stdin", "--literally"}, nil, false},
		{"mktree --missing", []string{"mktree", "--missing"}, nil, false},
		{"mktree --batch", []string{"mktree", "--batch"}, nil, false},
		{"global option first", []string{"-c", "core.sshCommand=evil", "status"}, nil, false},
		{"worktree add", []string{"worktree", "add", "x"}, nil, false},
		{"worktree remove", []string{"worktree", "remove", "x"}, nil, false},
		{"worktree alone", []string{"worktree"}, nil, false},
		{"diff --output", []string{"diff", "--output", "f"}, nil, false},
		{"diff --output=", []string{"diff", "--output=f"}, nil, false},
		{"add without index", []string{"add", "-A"}, nil, false},
		{"commit-tree without --no-gpg-sign", []string{"commit-tree", "abc", "-m", "x"}, nil, false},
		{"commit-tree -S", []string{"commit-tree", "abc", "--no-gpg-sign", "-S", "-m", "x"}, nil, false},
		{"commit-tree -Skey", []string{"commit-tree", "abc", "--no-gpg-sign", "-Skey", "-m", "x"}, nil, false},
		{"commit-tree --gpg-sign", []string{"commit-tree", "abc", "--no-gpg-sign", "--gpg-sign", "-m", "x"}, nil, false},
		{"commit-tree --gpg-sign=key", []string{"commit-tree", "abc", "--gpg-sign=key", "--no-gpg-sign", "-m", "x"}, nil, false},
		{"read-tree without index", []string{"read-tree", "HEAD"}, nil, false},
		{"config set", []string{"config", "enodia.base", "dev"}, nil, false},
		{"config set new syntax", []string{"config", "set", "enodia.base", "dev"}, nil, false},
		{"config --get with value pattern", []string{"config", "--get", "a.b", "x"}, nil, false},
		{"config --unset", []string{"config", "--unset", "enodia.base"}, nil, false},
		{"config --add", []string{"config", "--add", "a.b", "c"}, nil, false},
		{"config --global --get", []string{"config", "--global", "--get", "user.name"}, nil, false},
		{"config --file", []string{"config", "--file", "/etc/x", "--get", "a.b"}, nil, false},
		{"config --get-regexp", []string{"config", "--get-regexp", "."}, nil, false},
		{"config --edit", []string{"config", "--edit"}, nil, false},
		{"config --get without key", []string{"config", "--get"}, nil, false},
		{"add empty index", []string{"add", "-A"}, []string{"GIT_INDEX_FILE="}, false},
		{"add relative index", []string{"add", "-A"}, []string{"GIT_INDEX_FILE=index"}, false},
		{"add real index", []string{"add", "-A"}, []string{"GIT_INDEX_FILE=/home/u/repo/.git/index"}, false},
		{"add temp dir itself", []string{"add", "-A"}, []string{"GIT_INDEX_FILE=" + os.TempDir()}, false},
		{"add escapes temp", []string{"add", "-A"}, []string{"GIT_INDEX_FILE=" + filepath.Join(os.TempDir(), "..", "index")}, false},
		{"last value wins", []string{"add", "-A"}, []string{tempIndex, "GIT_INDEX_FILE=/repo/.git/index"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkAllowed(tt.args, tt.env)
			if tt.ok && err != nil {
				t.Fatalf("checkAllowed(%q) = %v, want allowed", tt.args, err)
			}
			if !tt.ok {
				if err == nil {
					t.Fatalf("checkAllowed(%q) allowed, want refused", tt.args)
				}
				if !errors.Is(err, ErrNotAllowed) {
					t.Fatalf("error %v does not wrap ErrNotAllowed", err)
				}
			}
		})
	}
}

func TestRunRefusesWithoutRunningGit(t *testing.T) {
	// A missing binary proves the refusal happens before exec.
	g := &Git{Bin: "/nonexistent/git"}
	_, err := g.Run(context.Background(), t.TempDir(), "commit", "-m", "x")
	if !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v, want ErrNotAllowed", err)
	}
	var gerr *Error
	if !errors.As(err, &gerr) || !strings.Contains(gerr.Error(), "git commit -m x") {
		t.Fatalf("error should name the command: %v", err)
	}
}

func TestBuildEnv(t *testing.T) {
	inherited := []string{
		"PATH=/bin",
		"GIT_DIR=/other/.git",
		"GIT_INDEX_FILE=/other/.git/index",
		"GIT_WORK_TREE=/other",
		"GIT_CONFIG_PARAMETERS='core.x=y'",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=core.sshCommand",
		"GIT_CONFIG_VALUE_0=evil",
		"GIT_CONFIG_GLOBAL=/keep/me",
	}
	got := buildEnv(inherited, []string{"GIT_INDEX_FILE=/tmp/x", "LC_ALL=en_US"})
	want := []string{
		"PATH=/bin",
		"GIT_CONFIG_GLOBAL=/keep/me",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
		"LC_ALL=C",
		fixedConfig,
		"GIT_INDEX_FILE=/tmp/x",
		"LC_ALL=en_US",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildEnv =\n%q\nwant\n%q", got, want)
	}
}

func TestTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("waits in real time; skipped with -short")
	}
	// A fake git that sleeps proves which timeout applies.
	dir := t.TempDir()
	fake := filepath.Join(dir, "git")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nsleep \"$SLEEP\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	t.Run("Git.Timeout kills a slow call", func(t *testing.T) {
		g := &Git{Bin: fake, Timeout: 100 * time.Millisecond, Env: []string{"SLEEP=5"}}
		start := time.Now()
		_, err := g.Run(ctx, dir, "status")
		if err == nil || !strings.Contains(err.Error(), "timed out after 100ms") {
			t.Fatalf("err = %v, want timeout", err)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Fatalf("call took %s, want it killed near 100ms", d)
		}
	})
	t.Run("per-call timeout shorter than Git.Timeout", func(t *testing.T) {
		g := &Git{Bin: fake, Timeout: time.Minute, Env: []string{"SLEEP=5"}}
		_, err := g.RunWith(ctx, dir, Opts{Timeout: 100 * time.Millisecond}, "status")
		if err == nil || !strings.Contains(err.Error(), "timed out after 100ms") {
			t.Fatalf("err = %v, want timeout", err)
		}
	})
	t.Run("per-call timeout longer than Git.Timeout", func(t *testing.T) {
		g := &Git{Bin: fake, Timeout: 50 * time.Millisecond, Env: []string{"SLEEP=0.3"}}
		if _, err := g.RunWith(ctx, dir, Opts{Timeout: 5 * time.Second}, "status"); err != nil {
			t.Fatalf("err = %v, want the longer per-call timeout to apply", err)
		}
	})
}

func TestExitCodeAndStdoutOnFailure(t *testing.T) {
	// merge-tree reports conflicts with exit code 1 and output on stdout.
	dir := t.TempDir()
	fake := filepath.Join(dir, "git")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'result'\necho 'why' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := (&Git{Bin: fake}).Run(context.Background(), dir, "merge-tree", "--write-tree", "a", "b")
	var gerr *Error
	if !errors.As(err, &gerr) {
		t.Fatalf("err = %v, want *Error", err)
	}
	if gerr.ExitCode != 1 || string(out) != "result" || strings.TrimSpace(gerr.Stderr) != "why" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 1, result, why", gerr.ExitCode, out, gerr.Stderr)
	}

	_, err = (&Git{Bin: fake}).Run(context.Background(), dir, "push")
	if !errors.As(err, &gerr) || gerr.ExitCode != -1 {
		t.Fatalf("refused command: err = %v, want ExitCode -1", err)
	}
}

func TestStdin(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "git")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := &Git{Bin: fake}
	out, err := g.RunWith(context.Background(), dir, Opts{Stdin: []byte("a\x00b c\x00")}, "check-ignore", "-z", "--stdin")
	if err != nil || string(out) != "a\x00b c\x00" {
		t.Fatalf("out = %q, err = %v; want stdin echoed", out, err)
	}
	if out, err := g.Run(context.Background(), dir, "check-ignore", "--stdin"); err != nil || len(out) != 0 {
		t.Fatalf("no stdin: out = %q, err = %v; want empty", out, err)
	}
}

func TestParseVersion(t *testing.T) {
	tests := []struct {
		in      string
		want    Version
		wantErr bool
	}{
		{"git version 2.38.0", Version{2, 38}, false},
		{"git version 2.43.0\n", Version{2, 43}, false},
		{"git version 2.38.1.windows.1", Version{2, 38}, false},
		{"git version 2.37.0 (Apple Git-136)", Version{2, 37}, false},
		{"git version 2.40", Version{2, 40}, false},
		{"git version 2.45.0-rc1", Version{2, 45}, false},
		{"git version 3.0.0", Version{3, 0}, false},
		{"", Version{}, true},
		{"not git", Version{}, true},
		{"git version 2", Version{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseVersion(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseVersion(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ParseVersion(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestVersionAtLeast(t *testing.T) {
	tests := []struct {
		v    Version
		want bool
	}{
		{Version{2, 38}, true},
		{Version{2, 37}, false},
		{Version{2, 53}, true},
		{Version{1, 99}, false},
		{Version{3, 0}, true},
	}
	for _, tt := range tests {
		if got := tt.v.AtLeast(MinVersion); got != tt.want {
			t.Errorf("%v.AtLeast(%v) = %v, want %v", tt.v, MinVersion, got, tt.want)
		}
	}
}
