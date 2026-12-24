# Minicode: A minimalist coding agent optimized to run with your Local LLMs

**Minicode** is a minimalist coding agent written in Go. It runs against your local LLMs through [Ollama](https://ollama.com): no cloud account, no API key, and your code stays on your computer. It goes online only when the model uses web search, or when you approve a command that does, such as installing packages.

Want to learn how coding agents work by building one yourself? See [LEARNING.md](LEARNING.md).

---

## ⚡ Install

You need [Ollama](https://ollama.com) and [ripgrep](https://github.com/BurntSushi/ripgrep) (`rg`, used for code search). Minicode runs on macOS and Linux. On Windows, use WSL, because the `bash` tool needs `bash`.

**Option 1: install with curl** (macOS and Linux). This downloads the latest [release](https://github.com/subashcs/minicode/releases) for your OS and CPU, then puts `minicode` in `~/.local/bin`:

```bash
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
[ "$arch" = x86_64 ] && arch=amd64
[ "$arch" = aarch64 ] && arch=arm64
tag=$(basename "$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/subashcs/minicode/releases/latest)")
tmpdir=$(mktemp -d)
curl -fsSL "https://github.com/subashcs/minicode/releases/download/${tag}/minicode_${tag#v}_${os}_${arch}.tar.gz" | tar -xzf - -C "$tmpdir" minicode
mkdir -p "$HOME/.local/bin"
mv "$tmpdir/minicode" "$HOME/.local/bin/minicode"
rmdir "$tmpdir"
```

If `minicode` is not found afterwards, add `$HOME/.local/bin` to your `PATH`.

**Option 2: install with Go** (1.24.2+):

```bash
go install github.com/subashcs/minicode/cmd/minicode@latest
```

**Option 3: build from source:**

```bash
git clone https://github.com/subashcs/minicode.git
cd minicode
make build        # creates bin/minicode
```

## ▶️ Run

```bash
ollama serve             # skip if Ollama already runs in the background
ollama pull qwen3.5:4b   # the default (and tested) model

cd ~/my-project
minicode                 # or: minicode -version
```

From a source checkout you can also use `go run ./cmd/minicode`. See [Development](#️-development) for contributing.

**Flags and settings** (all optional):

| Setting | Default | Purpose |
| ------- | ------- | ------- |
| `-model` / `OLLAMA_MODEL` | `qwen3.5:4b` | Ollama model to use. The flag wins over the variable |
| `-num-ctx` / `OLLAMA_NUM_CTX` | `16384` | Context window requested from Ollama. Ollama's own default is small and silently drops early messages |
| `OLLAMA_HOST` | `localhost:11434` | Ollama server address |
| `-timeout` | `5m` | Stop a request when Ollama sends nothing for this long. A reply that is still streaming is not cut off |
| `-verbose` | off | Log each request and tool call to stderr |
| `-version` | | Print the version and exit |

Minicode prints the settings in effect when it starts, and where each came from.

Pick a model that supports tool calling. Run `ollama list` to see what you have installed.

### What the agent can do

Minicode is one agent with eight tools: `read_file`, `list_files`, `repo_map`, `bash`, `edit_file`, `code_search`, `web_search` and `ask_user`, which asks you a question instead of guessing.

**Large projects and small context windows.** The agent never loads a whole project:

- `repo_map` lists source files with their line counts and main definitions (functions, types, classes, CSS rules, HTML sections, headings), each with its line number. It skips dependency, build and hidden folders, but does not read `.gitignore`. The result is capped at 8 KB; map a subdirectory or a single file for more detail.
- `read_file` takes `start_line` and `end_line`. One call returns at most 8 KB and says which line to continue from.

For best results, ask for one change at a time and restart the agent when the task changes.

It is guarded. Shell commands are parsed with a real shell parser ([`mvdan.cc/sh`](https://github.com/mvdan/sh)), so quoting, pipes, `&`, `$(...)`, heredocs and loops are understood rather than pattern-matched. Only commands proven read-only run silently, every file edit asks first, and dangerous commands are blocked. Reading, listing, searching or editing anything outside the directory you started it in also asks first, including through a symlink.

* ➡️ Try: “Read riddle.txt and summarize it”
* ➡️ Try: “Find where the system prompt is defined and explain it”
* ➡️ Try: “Search the web for Kathmandu Marriott Hotel”

> This is a guardrail, not a sandbox. An approved command still runs with your full permissions, so read what you approve.

**Built for small local models.** Replies stream as they are generated, and ctrl-c cancels a running request (or quits when idle). Tool arguments are checked against each tool's schema, and errors tell the model the correct usage so it can fix its own call. Approval prompts accept only `y` or `n`, so lines left over from a multi-line paste cannot answer them by accident. A denied edit names the path and whether the file already exists, so a refusal is not mistaken for a missing file. Identical repeated calls are blocked, large tool results are capped, and old results are trimmed from the history so long sessions stay inside the context window.

---

## 📁 Project Layout

```
minicode/
├── cmd/minicode/    # The CLI: flags and wiring only
├── internal/
│   ├── ollama/      # Streaming client for Ollama's chat API
│   ├── tools/       # The eight tools, the registry that validates calls, and the shell guard
│   └── agent/       # The chat loop, history trimming and the terminal
├── learn/           # Workshop programs; see LEARNING.md
├── example/         # Sample files to explore
├── riddle.txt       # A text file to explore
├── LEARNING.md      # Step-by-step workshop: build the agent yourself
├── SPEC.md          # What the agent does, as testable requirements
├── AGENTS.md        # Instructions for AI assistants working on this project
├── Makefile         # build / check / run helpers
└── go.mod
```

---

## 🧱 How It Works

Minicode runs the same loop on every turn:

1. Wait for your input
2. Send the conversation to the local model through Ollama
3. The model either answers or asks to use a tool
4. The agent runs the tool (for example, reads a file) and sends the result back
5. Repeat until the model answers in plain text

```mermaid
graph TB
    subgraph "Agent"
        A[Agent] --> B[Ollama Client]
        A --> C[Tool Registry]
    end

    subgraph "Event Loop"
        G[Get User Input] --> I[Add to Conversation]
        I --> J[Ask Model]
        J --> L{Tool Call?}
        L -->|No| M[Display Text]
        L -->|Yes| N[Execute Tools]
        N --> P[Send Results to Model]
        P --> J
        M --> G
    end
```

A tool is a **name**, an **input schema** (what arguments it takes) and a **function** (what it does). The schema is what tells the model how to call it. `internal/tools` writes schemas by hand as plain maps, so the agent's only third-party dependency is the shell parser used by the guard.

---

## 🐞 Troubleshooting

**Can’t reach Ollama?** Make sure `ollama serve` is running, check `OLLAMA_HOST` if you changed it, and test with `curl http://localhost:11434/api/tags`.

**Model not found?** Download it with `ollama pull <model>` and make sure `OLLAMA_MODEL` matches a name from `ollama list`.

**The model answers but never uses tools?** Use a model that supports tool calling (`qwen3.5:4b` is the tested default). Run with `-verbose` to see what is sent.

**Code search fails?** Make sure `rg` is installed (`rg --version`).

**Go errors?** Run `go mod tidy` and check that you are on Go 1.24.2 or later.

---

## 🛠️ Development

**Prerequisites:** Go 1.24.2+, [ripgrep](https://github.com/BurntSushi/ripgrep) (`rg`), and a running [Ollama](https://ollama.com) with a tool-calling model (`ollama pull qwen3.5:4b`).

**1. Set up the environment.** Either install the prerequisites yourself, or use the included [`devenv`](https://devenv.sh/) setup, which provides Go and `rg` (Ollama is not included):

```bash
devenv shell   # optional: loads Go, make and ripgrep
devenv test    # runs gofmt, go vet and go test
```

**2. Run the agent from source** (from the project root, so sample files under `example/` are found):

```bash
go run ./cmd/minicode -verbose   # -verbose logs each request and tool call to stderr
make run                         # same as go run ./cmd/minicode
```

Pass flags directly, for example `go run ./cmd/minicode -model qwen3.5:4b -num-ctx 8192`. Do not add `main.go` after the package path.

**3. Check your changes** before committing. CI runs the same steps:

```bash
gofmt -l cmd internal                  # must print nothing
go vet ./cmd/... ./internal/...
go test -race ./cmd/... ./internal/...
make build                             # builds bin/minicode and the learn/ programs
```

`make fmt` formats the code, `make check` runs vet, tests and `go mod tidy`, and `make all` does fmt, check and build. Use `make build VERSION=x.y.z` to stamp a version shown by `minicode -version`.

**Conventions:** Go code in `cmd/` and `internal/` follows [Practical Go](https://dave.cheney.net/practical-go/presentations/qcon-china.html). See [AGENTS.md](AGENTS.md) for where the rules are and [SPEC.md](SPEC.md) for how the agent should behave. Releases are cut by pushing a `v*` tag; see `.github/workflows/release.yml`.

Questions or ideas? Fork the repo or open an issue.
