package gitx_test

import (
	"context"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

func TestErrorIncludesStderr(t *testing.T) {
	env := gittest.NewEnv(t)
	_, err := env.Git().Run(context.Background(), t.TempDir(), "rev-parse", "--verify", "no-such-ref")
	if err == nil {
		t.Fatal("expected an error outside a repository")
	}
	msg := err.Error()
	for _, want := range []string{"git rev-parse --verify no-such-ref", "fatal:"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
}

func TestRunInRepo(t *testing.T) {
	r := gittest.NewRepo(t)
	out, err := r.Git().Run(context.Background(), r.Dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "main" {
		t.Fatalf("branch = %q, want main", got)
	}
}

func TestVersionFromGit(t *testing.T) {
	v, err := gittest.NewEnv(t).Git().Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v.Major < 2 {
		t.Fatalf("unexpected git version %v", v)
	}
}
