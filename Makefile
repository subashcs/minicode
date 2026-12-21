.PHONY: build fmt check run clean all

# cmd/minicode is the full agent with every tool; its code lives in internal/.
MAIN_PKG := ./cmd/minicode
MAIN_BIN := minicode
VERSION  ?= dev

# The workshop steps live in learn/. Each one is its own `package main`,
# so they are built one file at a time.
LEARN_DIR := learn
STEPS := chat read list_files bash_tool bash_tool_with_guards edit_tool code_search_tool web_search tool_chain

BIN_DIR := bin

# Build the main agent and every workshop step into bin/
build:
	@echo "Building binaries into $(BIN_DIR)/..."
	@mkdir -p $(BIN_DIR)
	@echo "  $(MAIN_BIN)"
	@go build -ldflags "-X main.version=$(VERSION)" -o $(BIN_DIR)/$(MAIN_BIN) $(MAIN_PKG)
	@for step in $(STEPS); do \
		echo "  $$step"; \
		go build -o $(BIN_DIR)/$$step $(LEARN_DIR)/$$step.go || exit 1; \
	done

# Format all Go files
fmt:
	@echo "Formatting Go files..."
	go fmt ./...

# Vet and test the agent, vet every workshop step, then tidy go.mod
check:
	@echo "Running go vet and go test on the agent..."
	@go vet ./cmd/... ./internal/...
	@go test ./cmd/... ./internal/...
	@echo "Running go vet on workshop steps..."
	@for step in $(STEPS); do \
		go vet $(LEARN_DIR)/$$step.go || exit 1; \
	done
	@echo "Running go mod tidy..."
	go mod tidy

# Run the main agent (needs Ollama running: `ollama serve`)
run:
	go run $(MAIN_PKG)

# Remove built binaries
clean:
	@echo "Cleaning binaries..."
	rm -rf $(BIN_DIR)

# Format, check and build everything
all: fmt check build

# Default target
.DEFAULT_GOAL := all
