.PHONY: build fmt check run clean all

# src/main.go is the full agent with every tool.
# Its binary is called "agent".
MAIN_SRC := src/main.go
MAIN_BIN := agent

# The workshop steps live in learn/. Each one is its own `package main`,
# so they are built one file at a time.
LEARN_DIR := learn
STEPS := chat read list_files bash_tool edit_tool code_search_tool web_search

BIN_DIR := bin

# Build the main agent and every workshop step into bin/
build:
	@echo "Building binaries into $(BIN_DIR)/..."
	@mkdir -p $(BIN_DIR)
	@echo "  $(MAIN_BIN)"
	@go build -o $(BIN_DIR)/$(MAIN_BIN) $(MAIN_SRC)
	@for step in $(STEPS); do \
		echo "  $$step"; \
		go build -o $(BIN_DIR)/$$step $(LEARN_DIR)/$$step.go || exit 1; \
	done

# Format all Go files
fmt:
	@echo "Formatting Go files..."
	go fmt ./...

# Check (vet) every file, then tidy go.mod
check:
	@echo "Running go vet on individual files..."
	@go vet $(MAIN_SRC)
	@for step in $(STEPS); do \
		go vet $(LEARN_DIR)/$$step.go || exit 1; \
	done
	@echo "Running go mod tidy..."
	go mod tidy

# Run the main agent (needs Ollama running: `ollama serve`)
run:
	go run $(MAIN_SRC)

# Remove built binaries
clean:
	@echo "Cleaning binaries..."
	rm -rf $(BIN_DIR)

# Format, check and build everything
all: fmt check build

# Default target
.DEFAULT_GOAL := all
