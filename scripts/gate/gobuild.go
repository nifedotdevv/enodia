package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// BuildResult is a Go task's module built and vetted as it was left.
type BuildResult struct {
	Build    bool   `json:"build"`
	BuildOut string `json:"build_out,omitempty"` // the compiler's errors, capped
	Vet      bool   `json:"vet"`
	VetOut   string `json:"vet_out,omitempty"`
}

// maxBuildOut caps the errors kept from go build and go vet.
const maxBuildOut = 4 << 10

// goEnv is the environment for go build and go vet on agents' code:
// the local toolchain only, no network, no cgo, go.mod never rewritten,
// no workspace, and no user go env file to change any of that.
func goEnv() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GO") || strings.HasPrefix(k, "CGO_") {
			if k != "GOPATH" && k != "GOCACHE" && k != "GOROOT" {
				continue
			}
		}
		env = append(env, kv)
	}
	return append(env, "GOENV=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly",
		"GOWORK=off", "CGO_ENABLED=0", "GO111MODULE=on")
}

// goBuild runs go build and go vet on every package in dir. It never
// runs go test or go run: either would execute the agents' code.
func goBuild(dir string) BuildResult {
	var b BuildResult
	b.Build, b.BuildOut = goCmd(dir, "build", "./...")
	b.Vet, b.VetOut = goCmd(dir, "vet", "./...")
	return b
}

func goCmd(dir string, args ...string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, goEnv(), nil
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > maxBuildOut {
		text = text[:maxBuildOut] + "\n…"
	}
	if err != nil && text == "" {
		text = err.Error()
	}
	return err == nil, text
}

// failBuild adds the build's and vet's failures to r.
func (r *Result) failBuild(b BuildResult) {
	if !b.Build {
		r.fail("go build ./... fails: %s", firstLines(b.BuildOut, 3))
	}
	if !b.Vet && b.Build {
		r.fail("go vet ./... fails: %s", firstLines(b.VetOut, 3))
	}
}

// firstLines is the first n lines of s, joined with " | ", leaving out
// go's "# package" headers.
func firstLines(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "# ") {
			continue
		}
		if len(lines) == n {
			lines = append(lines, "…")
			break
		}
		lines = append(lines, l)
	}
	return strings.Join(lines, " | ")
}
