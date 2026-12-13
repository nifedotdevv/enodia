// Package e2e is Enodia's end-to-end test: it builds the real enodia
// binary, starts its daemon against a throwaway repository with two agent
// worktrees, and drives scripted agents while reading `enodia status`.
//
// It sits behind the e2e build tag, so `go test ./...` skips it:
//
//	make e2e    # go test -tags e2e -count=1 -v ./test/e2e
package e2e
