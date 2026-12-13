BINARY := bin/enodia

.PHONY: build test test-fast e2e lint clean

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

lint:
	go vet -tags e2e ./...

clean:
	rm -rf bin
