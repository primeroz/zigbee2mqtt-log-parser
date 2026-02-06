.PHONY: help build clean fmt lint test install mod run

BINARY_NAME=zigbee-log-parser
GO=go
GOFLAGS=-v

help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  %-15s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: mod ## Build the binary
	$(GO) build $(GOFLAGS) -o $(BINARY_NAME) .

install: build ## Install the binary to GOPATH/bin
	$(GO) install $(GOFLAGS) .

clean: ## Remove build artifacts
	$(GO) clean
	rm -f $(BINARY_NAME)

fmt: ## Format Go code
	$(GO) fmt ./...

lint: ## Lint Go code (requires golangci-lint)
	@which golangci-lint > /dev/null || (echo "golangci-lint not found. Install it from https://golangci-lint.run/usage/install/" && exit 1)
	golangci-lint run ./...

vet: ## Run go vet
	$(GO) vet ./...

test: ## Run tests
	$(GO) test -v ./...

mod: ## Tidy and verify module dependencies
	$(GO) mod tidy
	$(GO) mod verify

run: build ## Build and run with example (requires log.log file)
	@if [ -f log.log ]; then \
		cat log.log | ./$(BINARY_NAME); \
	else \
		echo "No log.log file found. Usage: cat yourlog.log | ./$(BINARY_NAME)"; \
	fi

all: clean fmt vet build ## Clean, format, vet, and build

.DEFAULT_GOAL := help
