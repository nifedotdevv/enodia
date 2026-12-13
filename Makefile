BINARY := bin/enodia

.PHONY: build test test-fast lint clean

build:
	go build -o $(BINARY) ./cmd/enodia

test:
	go test ./...

# Skips tests that wait in real time (debounces, file events).
test-fast:
	go test -short ./...

lint:
	go vet ./...

clean:
	rm -rf bin
