BINARY := bin/enodia

.PHONY: build test test-fast e2e live gate lint clean

# Extra flags for `make test` and `make test-fast`, e.g. TESTFLAGS=-race
TESTFLAGS ?=

build:
	go build -o $(BINARY) ./cmd/enodia

test:
	go test $(TESTFLAGS) ./...

# Skips tests that wait in real time (debounces, file events).
test-fast:
	go test -short $(TESTFLAGS) ./...

# The real binary against a throwaway repository: builds bin/enodia,
# starts its daemon and drives scripted agents. Prints detection times.
e2e:
	go test -tags e2e -count=1 -v ./test/e2e

# Real Claude Code sessions (Haiku) against the real binary, in a temp
# repository with project settings only and the Read tool only. Needs a
# signed-in claude on PATH; never part of test, e2e or CI.
live:
	go test -tags live -count=1 -v ./test/live

# The gate: one Claude Code session (Haiku) whose four subagents build
# the landing page in a scratch repository, with Enodia and then without
# it, compared side by side (other tasks and arms: go run ./scripts/gate).
# Project settings only. Everything is kept in GATE_DIR. Needs a
# signed-in claude; never in CI.
gate: build
	@dir="$(GATE_DIR)"; [ -n "$$dir" ] || dir=$$(mktemp -d -t enodia-gate-XXXXXX); \
	go run ./scripts/gate run "$$dir/with" && \
	go run ./scripts/gate run -arm without "$$dir/without" && \
	go run ./scripts/gate compare "$$dir/with" "$$dir/without"

lint:
	go vet -tags e2e ./...
	go vet -tags live ./test/live

clean:
	rm -rf bin
