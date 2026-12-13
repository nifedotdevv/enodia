package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		args []string
		want int
	}{
		{[]string{"version"}, 0},
		{[]string{"help"}, 0},
		{[]string{}, 2},
		{[]string{"bogus"}, 2},
		{[]string{"init"}, 1},
		{[]string{"up"}, 1},
		{[]string{"status"}, 1},
		{[]string{"claim", "main.go"}, 1},
		{[]string{"install", "claude-code"}, 1},
		{[]string{"claim"}, 2},
		{[]string{"watch", "extra"}, 2},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var out, errOut bytes.Buffer
			if got := run(tt.args, &out, &errOut); got != tt.want {
				t.Errorf("run(%v) = %d, want %d", tt.args, got, tt.want)
			}
		})
	}
}

func TestVersionOutput(t *testing.T) {
	var out, errOut bytes.Buffer
	run([]string{"version"}, &out, &errOut)
	if !strings.Contains(out.String(), "0.0.1-dev") {
		t.Errorf("version output = %q, want it to contain 0.0.1-dev", out.String())
	}
}

// syncBuffer is a bytes.Buffer safe for one writer and one reader.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestWatch runs the watch command against a throwaway repository: it
// prints a line per result and exits 0 when cancelled.
func TestWatch(t *testing.T) {
	gittest.Slow(t)
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, errOut syncBuffer
	code := make(chan int, 1)
	go func() { code <- watch(ctx, r.Git(), r.Dir, &out, &errOut) }()

	waitFor := func(what string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(out.String(), what) {
			if time.Now().After(deadline) {
				t.Fatalf("output never contained %q:\n%s\nstderr:\n%s", what, out.String(), errOut.String())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor("updated feat/a: 0 changed")
	r.Write(a, "hello.go", "package hello\n")
	waitFor("updated feat/a: 1 changed (A hello.go)")

	cancel()
	select {
	case c := <-code:
		if c != 0 {
			t.Fatalf("exit code %d after cancel, want 0; stderr: %s", c, errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("watch did not stop after cancel")
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if !strings.Contains(line, " | overlaps: ") {
			t.Errorf("unexpected line: %q", line)
		}
	}
	if !strings.Contains(errOut.String(), "watching "+r.Dir) {
		t.Errorf("stderr should say what is watched: %q", errOut.String())
	}
}

func TestWatchOutsideRepo(t *testing.T) {
	env := gittest.NewEnv(t)
	var out, errOut bytes.Buffer
	if c := watch(context.Background(), env.Git(), t.TempDir(), &out, &errOut); c != 1 {
		t.Fatalf("exit code %d outside a repository, want 1", c)
	}
}
