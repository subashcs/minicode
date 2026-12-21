# Agent Instructions

## Development Environment
This project uses [devenv](https://devenv.sh/) for reproducible development environments with Nix.

## Commands
- `devenv shell` - Enter the development shell
- `devenv test` - Run gofmt, `go vet` and `go test` for `cmd/` and `internal/`
- `go build` - Build Go project
- `go test ./cmd/... ./internal/...` - Run the agent's tests
- `go test <package>` - Run tests for specific package
- `go mod tidy` - Download dependencies
- `hello` - Custom script that greets from the development environment

### Application Commands
`cmd/minicode` is the full agent CLI: `main.go` wires it together, and `internal/` holds the `ollama` client, the `tools` (with the shell guard) and the `agent` loop. User docs: `README.md`. The step-by-step workshop programs live in `learn/` and are documented in `LEARNING.md`. Run them from the project root.
- `go run ./cmd/minicode` - Full agent with all tools (read, list, bash, edit, code search, web search)
- `make build` - Build `bin/minicode` and every `learn/` program into `bin/`
- `go run learn/chat.go` - Simple chat interface with Claude
- `go run learn/read.go` - Chat with file reading capabilities
- `go run learn/list_files.go` - Chat with file listing and reading capabilities
- `go run learn/bash_tool.go` - Chat with file operations and bash command execution
- `go run learn/bash_tool_with_guards.go` - Bash with guardrails (deny list, read-only allowlist, y/n approval, timeout)
- `go run learn/edit_tool.go` - Chat with full file operations (read, list, edit, bash)
- `go run learn/code_search_tool.go` - Adds ripgrep code search
- `go run learn/web_search.go` - Web search example
- `go run learn/tool_chain.go` - Chain several tools in sequence (search, write, read)

### Verbose Logging
All Go applications support a `--verbose` flag for detailed execution logging:
- `go run learn/chat.go --verbose` - Enable verbose logging for debugging
- `go run learn/read.go --verbose` - See detailed tool execution and API calls
- `go run learn/edit_tool.go --verbose` - Debug file operations and tool usage

## Architecture
- **Environment**: Nix-based development environment using devenv
- **Shell**: Includes Git, Go toolchain, and custom greeting script
- **Structure**: Chat application with terminal interface to Claude via Anthropic API

## Coding Rules for AI Agents
Go code in `cmd/` and `internal/` follows [Practical Go](https://dave.cheney.net/practical-go/presentations/qcon-china.html). Full summary: `.cursor/rules/go-practical.mdc`; project conventions: `.cursor/rules/minicode-conventions.mdc`. The short version:
- **Names/comments:** clarity over brevity, no type in the name, document exported symbols, rewrite bad code instead of commenting it.
- **Packages:** few, named for what they provide (never `util`/`common`), tiny `main`, no mutable globals, return early, useful zero values.
- **APIs:** hard to misuse, no `nil` arguments, accept narrow interfaces.
- **Errors:** handle once (never log and return), add context with `%w`.
- **Concurrency:** avoid goroutines unless needed; never start one without a way to stop it.
- `learn/` programs stay single-file and self-contained.
- Before finishing: `gofmt -l cmd internal`, `go vet ./cmd/... ./internal/...`, `go test ./cmd/... ./internal/...`, `make build`.

## Code Style Guidelines
- Follow Nix conventions for devenv.nix configuration
- Use standard Git workflows
- Development environment configuration should be reproducible

## Troubleshooting

### Verbose Logging
When debugging issues with the chat applications, use the `--verbose` flag to get detailed execution logs:

```bash
go run learn/edit_tool.go --verbose
```

**What verbose logging shows:**
- API calls to Claude (model, timing, success/failure)
- Tool execution details (which tools are called, input parameters, results)
- File operations (reading, writing, listing files with sizes/counts)
- Bash command execution (commands run, output, errors)
- Conversation flow (message processing, content blocks)
- Error details with stack traces

**Log output locations:**
- **Verbose mode**: Detailed logs go to stderr with timestamps and file locations
- **Normal mode**: Only essential output goes to stdout

**Common troubleshooting scenarios:**
- **API failures**: Check verbose logs for authentication errors or rate limits
- **Tool failures**: See exactly which tool failed and why (file not found, permission errors)
- **Unexpected responses**: View full conversation flow and Claude's reasoning
- **Performance issues**: See API call timing and response sizes

### Environment Issues
- Ensure `ANTHROPIC_API_KEY` environment variable is set
- Run `devenv shell` to ensure proper development environment
- Use `go mod tidy` to ensure dependencies are installed

## Notes
- Requires ANTHROPIC_API_KEY environment variable to be set
- Chat application provides a simple terminal interface to Claude
- Use ctrl-c to quit the chat session
