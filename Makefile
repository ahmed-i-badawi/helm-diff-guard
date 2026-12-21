BINARY ?= helm-diff-guard

.PHONY: build test

build:
	go build -o $(BINARY) ./cmd/helm-diff-guard

test:
	go vet ./...
	go test -race ./...
