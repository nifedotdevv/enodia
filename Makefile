BINARY := bin/enodia

.PHONY: build test lint clean

build:
	go build -o $(BINARY) ./cmd/enodia

test:
	go test ./...

lint:
	go vet ./...

clean:
	rm -rf bin
