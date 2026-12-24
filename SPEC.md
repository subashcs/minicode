# Spec: Minicode — V1

Status: approved (2026-12-22)

This describes what Minicode does today. Propose a change in its own file, `SPEC-<change>.md`, and fold it in here after it ships.

## Objective

A minimalist coding agent that runs on local LLMs through Ollama, and doubles as a workshop for learning how agents are built.

- A developer can ask it to read, search and edit a project without a cloud account or API key.
- A learner can follow `LEARNING.md` and build the same ideas one step at a time.

## Tech Stack

- Go 1.24.2, standard library first.
- The agent's only third-party dependency is `mvdan.cc/sh/v3`. `invopop/jsonschema` is used by `learn/` only.
- Ollama `/api/chat`, default model `qwen3.5:4b`.
- At run time: `bash` and `rg` (ripgrep).

## Commands

```bash
go run ./cmd/minicode -verbose          # develop
gofmt -l cmd internal                   # must print nothing
go vet ./cmd/... ./internal/...
go test -race ./cmd/... ./internal/...
make build                              # bin/minicode and the learn/ programs
```

## Project Structure

```
cmd/minicode/     flags and wiring only
internal/ollama/  streaming client
internal/tools/   tools, argument validation, shell guard
internal/agent/   chat loop, history trimming, terminal
learn/            single-file workshop steps; never import internal/
```

Tests sit next to the code as `*_test.go`.

## Code Style

```go
if in.EndLine != 0 && in.EndLine < in.StartLine {
	return "", fmt.Errorf("end_line %d is before start_line %d", in.EndLine, in.StartLine)
}
```

Return early, and write errors the model can act on. Full rules: `.cursor/rules/go-practical.mdc` and `.cursor/rules/minicode-conventions.mdc`.

## Testing Strategy

The standard `testing` package. The model is faked in agent tests and Ollama is faked with `httptest`, so tests need neither. CI runs them with `-race` on Linux and macOS. No coverage target is set.

## Requirements

Each one is marked `tested` or `untested`.

### Chat loop

- **CL-1** (tested) WHEN the user sends a non-blank message, the agent SHALL call the model and run the tools it requests until it replies without a tool call.
- **CL-2** (untested) The agent SHALL call the model at most 25 times per user message.
- **CL-3** (tested) WHEN a turn fails or is cancelled, the agent SHALL drop that turn from history and keep running. Files already changed stay changed.
- **CL-7** (tested) WHEN Ollama sends nothing for 5 minutes (`-timeout` changes this), the agent SHALL stop the request without retrying it.
- **CL-4** (tested) WHEN a request fails for a reason other than a client error, a timeout or an error inside the stream, the agent SHALL retry it once.
- **CL-5** (untested) WHEN the user presses ctrl-c, the agent SHALL cancel the running turn, or quit if idle.
- **CL-6** (tested) WHEN a tool is called a third time with identical arguments in one turn, the agent SHALL block it. The count resets only after `edit_file` changes a file, so a denied edit is offered at most twice.

### Tools

- **TL-1** (tested) WHEN a call names an unknown tool or has a missing or mistyped argument, the tool SHALL NOT run, and the model SHALL be told what was wrong.
- **TL-2** (tested) `read_file` SHALL return at most 8 KB of a file, optionally from `start_line` to `end_line`, and WHEN the result is partial SHALL say which lines it holds.
- **TL-3** (untested) `list_files` SHALL list recursively, skip `.git` and `.devenv`, and stop at 1000 entries.
- **TL-4** (tested) `repo_map` SHALL outline source files within about 8 KB, skipping dependency, build and hidden folders.
- **TL-5** (untested) `code_search` SHALL search with ripgrep, ignoring case by default, and return at most 50 lines.
- **TL-6** (tested) `edit_file` SHALL replace `old_str` only when it matches exactly once. An empty `old_str` appends, or creates the file.
- **TL-7** (untested) `bash` SHALL give a command no keyboard input and stop it after 2 minutes.
- **TL-10** (tested) `ask_user` SHALL show the model's question with any options, and accept an option's number or the user's own words.
- **TL-8** (tested: parsing only) `web_search` SHALL query DuckDuckGo and return 5 results by default, at most 10.
- **TL-9** (untested) The agent SHALL cut any successful tool result at 12 KB and say so.

### Safety

- **SF-1** (tested) A shell command matching a deny rule SHALL NOT run.
- **SF-2** (tested) A shell command SHALL run without approval only WHEN every part is on the read-only list, with no redirects, variables, substitutions, background jobs or brace expansion, no flag that writes files or runs programs, and no argument that can reach outside the project: a path starting with `/` or `~`, one containing `..`, a flag containing `/` or `~`, a glob that can match `..`, or a symlink leading out.
- **SF-3** (tested) Every other shell command SHALL wait for approval.
- **SF-4** (tested) Every `edit_file` change SHALL wait for approval.
- **SF-5** (tested) Approval SHALL accept only `y`, `yes`, `n` or `no`. End of input means no.
- **SF-6** (tested) WHEN a path given to `read_file`, `list_files`, `repo_map`, `code_search` or `edit_file` leads outside the directory Minicode was started in, following symlinks, the agent SHALL ask before accessing it.

The guard is not a sandbox: an approved command has the user's full permissions. A read-only command that follows links while recursing, such as `grep -R`, can still read through a symlink inside the project.

### Context

- **CX-1** (untested) The model and context size SHALL come from the flag, then the environment variable, then the defaults `qwen3.5:4b` and 16384.
- **CX-4** (tested: model and context only) On startup the agent SHALL print the model, context size, Ollama address and timeout in effect, and where each came from.
- **CX-2** (tested) Before each model call, the agent SHALL replace tool results of 300 bytes or more, older than the newest 6, with a short note.
- **CX-3** (tested) Requests SHALL stream, with temperature 0 and thinking off. Temperature is untested.

## Boundaries

- **Always:** run the checks above; ask before writing files or running anything not proven read-only; cap what is sent to the model; update `README.md` when behaviour changes.
- **Ask first:** adding a dependency; loosening the guard; changing CI or release config; changing the default model or context size.
- **Never:** commit secrets; import `internal/` from `learn/`; remove a failing test to make checks pass.

## Success Criteria

- All checks under Commands pass.
- Every requirement marked `tested` has a test that fails if the behaviour breaks.
- Manual check: with `qwen3.5:4b` and the default context size, the agent finds a function in this repo, reads it by line range, and edits it after approval.

## Out of Scope (Deferred)

- Sandbox or container isolation: needs platform-specific work.
- A parser-based repo map and `.gitignore` support: the regex map is enough for now.
- Loading skills or specs inside Minicode: they cost context a small model does not have.

## Open Questions

1. Six kept results of up to 12 KB each can exceed a 16384-token window (CX-2). Limit by total size instead?
2. Releases include Windows builds, but `README.md` tells Windows users to use WSL. Drop the Windows builds?
