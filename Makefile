GO ?= go
BIN_DIR ?= bin

.PHONY: build test vet run loadgen clean

build:
	$(GO) build ./...

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

run:
	$(GO) run ./cmd/oynext -addr :8080 -data data/oynext.json

loadgen:
	$(GO) run ./cmd/loadgen -url http://localhost:8080 -key demo-analyst-key -subjects 1000 -rate 1000 -duration 10s

clean:
	rm -rf $(BIN_DIR) data
