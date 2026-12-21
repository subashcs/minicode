# Minicode: A minimalist coding agent optimized to run with your Local LLMs

**Minicode** is a minimalist coding agent written in Go. It runs against your local LLMs through [Ollama](https://ollama.com): no cloud account, no API key, and your code stays on your computer. The only thing that goes online is a search query when the model uses the web search tool.

It is also a **hands-on way to learn how coding agents work**. The codebase doubles as a step-by-step workshop: start from a basic chatbot and add tools (file reading, shell commands, code search, web search) and guardrails, until you have built the full agent yourself. No AI expertise needed. For a deeper overview of how agents work, see [ghuntley.com/agent](https://ghuntley.com/agent/).

---

## ⚡ Install

You need [Ollama](https://ollama.com) and [ripgrep](https://github.com/BurntSushi/ripgrep) (`rg`, used for code search). Minicode runs on macOS and Linux. On Windows, use WSL, because the `bash` tool needs `bash`.

**Option 1: download a binary** from the [releases page](https://github.com/subashcs/minicode/releases) and put `minicode` on your `PATH`.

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

From a source checkout you can also use `go run ./cmd/minicode`.

**Flags and settings** (all optional):

| Setting | Default | Purpose |
| ------- | ------- | ------- |
| `-model` / `OLLAMA_MODEL` | `qwen3.5:4b` | Ollama model to use. The flag wins over the variable |
| `-num-ctx` / `OLLAMA_NUM_CTX` | `8192` | Context window requested from Ollama. Ollama's own default is small and silently drops early messages |
| `OLLAMA_HOST` | `localhost:11434` | Ollama server address |
| `-verbose` | off | Log each request and tool call to stderr |
| `-version` | | Print the version and exit |

Pick a model that supports tool calling. Run `ollama list` to see what you have installed.

### What the agent can do

Minicode is one agent with six tools: `read_file`, `list_files`, `bash`, `edit_file`, `code_search` and `web_search`.

It is guarded. Shell commands are parsed with a real shell parser ([`mvdan.cc/sh`](https://github.com/mvdan/sh)), so quoting, pipes, `&`, `$(...)`, heredocs and loops are understood rather than pattern-matched. Only commands proven read-only run silently, every file edit asks first, and dangerous commands are blocked.

* ➡️ Try: “Read riddle.txt and summarize it”
* ➡️ Try: “Find where fizzbuzz is defined and add a comment above it”
* ➡️ Try: “Search the web for Kathmandu Marriott Hotel”

> This is a guardrail, not a sandbox. An approved command still runs with your full permissions, so read what you approve.

**Built for small local models.** Replies stream as they are generated, and ctrl-c cancels a running request (or quits when idle). Tool arguments are checked against each tool's schema, and errors tell the model the correct usage so it can fix its own call. Identical repeated calls are blocked, large tool results are capped, and old results are trimmed from the history so long sessions stay inside the context window.

---

## 📁 Project Layout

```
minicode/
├── cmd/minicode/    # The CLI (the one you ship): flags and wiring only
├── internal/
│   ├── ollama/      # Streaming client for Ollama's chat API
│   ├── tools/       # The six tools, the registry that validates calls, and the shell guard
│   └── agent/       # The chat loop, history trimming and the terminal
├── learn/           # Step-by-step workshop programs, each runnable on its own
│   ├── chat.go
│   ├── read.go
│   ├── list_files.go
│   ├── bash_tool.go
│   ├── bash_tool_with_guards.go
│   ├── edit_tool.go
│   ├── code_search_tool.go
│   ├── web_search.go
│   ├── tool_chain.go
│   └── prompts/     # Example prompts for each step (00-weather.md shows tool calling by hand)
├── example/         # Sample files for the exercises (fizzbuzz.js)
├── riddle.txt       # A text file to explore
├── AGENT.md         # Notes about the project environment
├── Makefile         # build / check / run helpers
└── go.mod
```

Run every command from the project root so sample files like `example/fizzbuzz.js` are found.

---

## 🧱 How It Works

Every agent in this repo runs the same loop:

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

### How tools work

A tool is a **name**, an **input schema** (what arguments it takes) and a **function** (what it does). The schema is what tells the model how to call it:

```go
var ToolDefinition = ToolDefinition{
    Name:        "read_file",
    Description: "Reads the contents of a file",
    InputSchema: GenerateSchema[ReadFileInput](),
    Function:    ReadFile,
}
```

The `learn/` programs generate schemas from Go structs. `internal/tools` writes them by hand as plain maps, so its only third-party dependency is the shell parser used by the guard.

---

## 🎓 Learn by Building

Each step adds one capability and is runnable on its own. Add `--verbose` to any step to see detailed logs.

| Step | Program | What it teaches |
| ---- | ------- | --------------- |
| 1 | `learn/chat.go` | Ollama integration and response handling |
| 2 | `learn/read.go` | The tool system and schema generation |
| 3 | `learn/list_files.go` | Multiple tools and the file system |
| 4 | `learn/bash_tool.go` | Shell execution and error capture |
| 4b | `learn/bash_tool_with_guards.go` | Allow / ask / deny guardrails |
| 5 | `learn/edit_tool.go` | File editing and safety checks |
| 6 | `learn/code_search_tool.go` | Pattern search with ripgrep |
| 7 | `learn/tool_chain.go` | Running several tools in sequence |
| 8 | `cmd/minicode` | Everything together, with a real shell parser guard |

`learn/web_search.go` is a standalone example of the web search tool used in steps 7 and 8.

### 1. Basic Chat

A simple chatbot that talks to your local model. Thinking is turned off so replies come back quickly.

```bash
go run learn/chat.go
```

* ➡️ Try: “Hello!”

### 2. Read Files

The model can read files from your computer.

```bash
go run learn/read.go
```

* ➡️ Try: “Read example/fizzbuzz.js”

### 3. Explore Folders

The model can look around your directory.

```bash
go run learn/list_files.go
```

* ➡️ Try: “List all files in this folder”
* ➡️ Try: “What’s in example/fizzbuzz.js?”

### 4. Run Shell Commands

The model can run terminal commands.

```bash
go run learn/bash_tool.go
```

* ➡️ Try: “Run git status”
* ➡️ Try: “List all .go files using bash”

> ⚠️ This `bash` tool runs whatever command the model asks for. Only use it in folders you trust.

#### 4b. Guardrails for Bash

The same tool, but every command is judged before it runs:

| Verdict | What happens | Examples |
| ------- | ------------ | -------- |
| **Deny** | Blocked, never runs. The model is told why | `sudo`, `rm -rf ~`, `curl … \| sh`, `git reset --hard` |
| **Allow** | Runs silently, only when *every* part is a known read-only command inside the project | `ls`, `cat`, `rg`, `git status`, `git log` |
| **Ask** | Shows the command and waits for `y/n`. This is the default for anything not proven read-only | `mkdir`, `git commit`, `npm test`, `>` redirects, `cat /etc/passwd`, `ls ..` |

It also adds a 30 second timeout and a 16 KB output cap. Compound commands are split on `&&`, `||`, `;` and `|`, so `git status && rm file` is not auto-approved just because it starts with a safe command.

```bash
go run learn/bash_tool_with_guards.go
```

* ➡️ Try: “List the files here” (allowed)
* ➡️ Try: “Create a folder called tmp_test” (asks you)
* ➡️ Try: “Delete everything with rm -rf ~” (blocked)

> This step deliberately uses regexes so the idea fits on one page, but regexes are easy to get around (a lone `&`, `git branch -D`, `rg --pre`). `internal/tools/guard.go` does the same job with a real shell parser.

### 5. Edit Files

The model can now **modify code** and create files.

```bash
go run learn/edit_tool.go
```

* ➡️ Try: “Create a Python hello world script”
* ➡️ Try: “Add a comment to the top of example/fizzbuzz.js”

### 6. Search Code

Pattern search powered by [ripgrep](https://github.com/BurntSushi/ripgrep).

```bash
go run learn/code_search_tool.go
```

* ➡️ Try: “Find all function definitions in Go files”
* ➡️ Try: “Search for TODO comments”

### 7. Chain Several Tools

Earlier steps add tools one at a time. This one shows **tool chaining**: one request causes several tools to run in sequence, and each result feeds the next call. The agent has three tools on purpose: `web_search`, `write_file` and `read_file`.

```bash
go run learn/tool_chain.go
```

* ➡️ Try: “Look up Kathmandu Marriott Hotel, save a short summary to example/hotel.md, then read that file back”
* ➡️ Try: “Read riddle.txt, write your answer to example/riddle-answer.txt, then confirm by reading it”

### 8. Everything Together

`cmd/minicode` combines all six tools with the parser-based guard. See [Run](#️-run) to start it.

---

## 🐞 Troubleshooting

**Can’t reach Ollama?** Make sure `ollama serve` is running, check `OLLAMA_HOST` if you changed it, and test with `curl http://localhost:11434/api/tags`.

**Model not found?** Download it with `ollama pull <model>` and make sure `OLLAMA_MODEL` matches a name from `ollama list`.

**The model answers but never uses tools?** Use a model that supports tool calling (`qwen3.5:4b` is the tested default). Run with `--verbose` (`-verbose` for `minicode`) to see what is sent.

**Code search fails?** Make sure `rg` is installed (`rg --version`).

**Go errors?** Run `go mod tidy` and check that you are on Go 1.24.2 or later.

---

## 🛠️ Developer Environment (Optional)

The repo includes a [`devenv`](https://devenv.sh/) setup that provides Go and ripgrep (Ollama is not included, so install it separately):

```bash
devenv shell   # load the environment
devenv test    # run checks
```

---

## 🚀 What's Next?

* Custom tools (an API caller, a web scraper)
* Memory across sessions
* A web UI for your agent
* Trying other local models and comparing how well they use tools

Questions or ideas? Fork the repo or open an issue.
