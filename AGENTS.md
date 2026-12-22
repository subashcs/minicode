# Agent Instructions

Minicode is a minimalist coding agent for local LLMs (Ollama), written in Go. It is also a workshop for learning how agents are built.

## Read first

- `SPEC.md`: what the agent does and its boundaries. Change behaviour there first; propose larger changes in `SPEC-<change>.md`.
- `.cursor/rules/minicode-conventions.mdc` and `.cursor/rules/go-practical.mdc`: coding rules.
- `.cursor/skills/spec-driven-development/SKILL.md`: how to write a spec.
- `README.md` for users, `LEARNING.md` for the workshop.

## Commands

```bash
devenv shell                            # optional: Go, make and ripgrep
go run ./cmd/minicode -verbose          # run the agent (needs `ollama serve`)
gofmt -l cmd internal                   # must print nothing
go vet ./cmd/... ./internal/...
go test -race ./cmd/... ./internal/...
make build                              # bin/minicode and the learn/ programs
```

## Layout

- `cmd/minicode/`: flags and wiring only.
- `internal/`: the `ollama` client, the `tools` (with the shell guard) and the `agent` loop.
- `learn/`: single-file workshop steps, run one at a time (`go run learn/chat.go`). They never import `internal/`.
