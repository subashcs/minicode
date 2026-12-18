# 🧠 Build Your Own Coding Agent via a Step-by-Step Workshop

Welcome! 👋 This workshop will guide you through building your own **AI-powered coding assistant** that runs entirely on your own machine. You start from a basic chatbot and add powerful tools like file reading, shell command execution, and code searching.

The assistant talks to a **local model through [Ollama](https://ollama.com)**. No cloud account, no API key, and your code never leaves your computer.

You don’t need to be an AI expert. Just follow along and build step-by-step!

🌐 **Want a detailed overview?** Check out the blog post: [ghuntley.com/agent](https://ghuntley.com/agent/)

---

## 🎯 What You'll Learn

By the end of this workshop, you’ll understand how to:

- ✅ Connect to a local model through Ollama’s chat API
- ✅ Build a simple AI chatbot
- ✅ Add tools like reading files, editing code, and running commands
- ✅ Handle tool requests and errors
- ✅ Build an agent that gets smarter with each step

---

## 🛠️ What We're Building

You’ll build 6 versions of a coding assistant, then combine them all into one.

Each version adds more features:

1. **Basic Chat** — talk to a local model
2. **File Reader** — read code files
3. **File Explorer** — list files in folders
4. **Command Runner** — run shell commands
5. **File Editor** — modify files
6. **Code Search** — search your codebase with patterns
7. **Everything Together** — `src/main.go` combines all of the above

```mermaid
graph LR
    subgraph "Application Progression"
        A[learn/chat.go<br/>Basic Chat] --> B[learn/read.go<br/>+ File Reading]
        B --> C[learn/list_files.go<br/>+ Directory Listing]
        C --> D[learn/bash_tool.go<br/>+ Shell Commands]
        D --> E[learn/edit_tool.go<br/>+ File Editing]
        E --> F[learn/code_search_tool.go<br/>+ Code Search]
        F --> G[main.go<br/>Everything Together]
    end

    subgraph "Tool Capabilities"
        H[No Tools] --> I[read_file]
        I --> J[read_file<br/>list_files]
        J --> K[read_file<br/>list_files<br/>bash]
        K --> L[read_file<br/>list_files<br/>bash<br/>edit_file]
        L --> M[read_file<br/>list_files<br/>bash<br/>edit_file<br/>code_search]
    end

    A -.-> H
    B -.-> I
    C -.-> J
    D -.-> K
    E -.-> L
    F -.-> M
    G -.-> M
```

At the end, you’ll have a powerful local developer assistant that never needs the internet!

### 📁 Project Layout

```
.
├── src/main.go      # The full agent: every tool in one file (this is the one you ship)
├── learn/           # Step-by-step workshop programs, each runnable on its own
│   ├── chat.go
│   ├── read.go
│   ├── list_files.go
│   ├── bash_tool.go
│   ├── edit_tool.go
│   ├── code_search_tool.go
│   ├── web_search.go
│   └── prompts/     # Example prompts for each step
├── example/         # Sample files for the workshop exercises
│   └── fizzbuzz.js
├── Makefile         # build / check / run helpers
└── go.mod
```

Run every command from the project root so sample files like `example/fizzbuzz.js` are found.

---

## 🧱 How It Works (Architecture)

Each agent works like this:

1. Waits for your input
2. Sends the conversation to the local model through Ollama
3. The model may respond directly or ask to use a tool
4. The agent runs the tool (e.g., read a file)
5. Sends the result back to the model
6. The model gives you the final answer

We call this the **event loop** — it's like the agent's heartbeat.

```mermaid
graph TB
    subgraph "Agent Architecture"
        A[Agent] --> B[Ollama Client]
        A --> C[Tool Registry]
        A --> D[getUserMessage Function]
        A --> E[Verbose Logging]
    end

    subgraph "Shared Event Loop"
        F[Start Chat Session] --> G[Get User Input]
        G --> H{Empty Input?}
        H -->|Yes| G
        H -->|No| I[Add to Conversation]
        I --> J[runInference]
        J --> K[Model Response]
        K --> L{Tool Call?}
        L -->|No| M[Display Text]
        L -->|Yes| N[Execute Tools]
        N --> O[Collect Results]
        O --> P[Send Results to Model]
        P --> J
        M --> G
    end

    subgraph "Tool Execution Loop"
        N --> Q[Find Tool by Name]
        Q --> R[Execute Tool Function]
        R --> S[Capture Result/Error]
        S --> T[Add to Tool Results]
        T --> U{More Tools?}
        U -->|Yes| Q
        U -->|No| O
    end
```

## 🚀 Getting Started

### ✅ Prerequisites

* Go 1.24.2+ or [devenv](https://devenv.sh/) (recommended for easy setup)
* [Ollama](https://ollama.com) installed on your machine (devenv does not install it)
* [ripgrep](https://github.com/BurntSushi/ripgrep) (`rg`) for code search (included in devenv)

### 🔧 Set Up Your Environment

**Option 1: Recommended (using devenv)**

```bash
devenv shell  # Loads Go, git, ripgrep and the other tools
```

**Option 2: Manual setup**

```bash
# Make sure Go is installed
go mod tidy
```

### 🦙 Start Ollama and Download a Model

```bash
ollama serve             # Leave this running (skip if Ollama already runs in the background)
ollama pull qwen3.5:4b   # The default model used by these examples
```

Check that the server is reachable:

```bash
curl http://localhost:11434/api/tags
```

### ⚙️ Optional Settings

No API key is needed. These environment variables are optional:

```bash
export OLLAMA_MODEL="qwen3.5:4b"       # Model to use (default: qwen3.5:4b)
export OLLAMA_HOST="localhost:11434"   # Ollama server address (default: localhost:11434)
```

To see which models you have installed, run `ollama list`.

---

## 🏁 Start with the Basics

### 1. `learn/chat.go` — Basic Chat

A simple chatbot that talks to your local model. Thinking is turned off so replies come back quickly.

```bash
go run learn/chat.go
```

* ➡️ Try: “Hello!”
* ➡️ Add `--verbose` to see detailed logs

---

## 🛠️ Add Tools (One Step at a Time)

### 2. `learn/read.go` — Read Files

Now the model can read files from your computer.

```bash
go run learn/read.go
```

* ➡️ Try: “Read example/fizzbuzz.js”

---

### 3. `learn/list_files.go` — Explore Folders

Lets the model look around your directory.

```bash
go run learn/list_files.go
```

* ➡️ Try: “List all files in this folder”
* ➡️ Try: “What’s in example/fizzbuzz.js?”

---

### 4. `learn/bash_tool.go` — Run Shell Commands

Allows the model to run terminal commands.

```bash
go run learn/bash_tool.go
```

* ➡️ Try: “Run git status”
* ➡️ Try: “List all .go files using bash”

> ⚠️ The `bash` tool runs whatever command the model asks for. Only use it in folders you trust.

---

### 5. `learn/edit_tool.go` — Edit Files

The model can now **modify code**, create files, and make changes.

```bash
go run learn/edit_tool.go
```

* ➡️ Try: “Create a Python hello world script”
* ➡️ Try: “Add a comment to the top of example/fizzbuzz.js”

---

### 6. `learn/code_search_tool.go` — Search Code

Use pattern search (powered by [ripgrep](https://github.com/BurntSushi/ripgrep)).

```bash
go run learn/code_search_tool.go
```

* ➡️ Try: “Find all function definitions in Go files”
* ➡️ Try: “Search for TODO comments”

---

### 7. `main.go` — Everything Together

One agent with all five tools: `read_file`, `list_files`, `bash`, `edit_file` and `code_search`. It lives in the project root and is the program you would ship.

```bash
go run src/main.go                             # from the project root
go run src/main.go -model gemma3:4b -verbose   # optional flags
```

To use it on another project, build a binary and run it from that project’s folder:

```bash
make build                        # creates bin/agent
cd ~/my-project && /path/to/bin/agent
```

* `-model` picks an Ollama model (overrides `OLLAMA_MODEL`)
* `-verbose` logs each request and tool call to stderr

* ➡️ Try: “Read riddle.txt and summarize it”
* ➡️ Try: “Find where fizzbuzz is defined and add a comment above it”

---

## 🧪 Sample Files (Already Included)

1. `example/fizzbuzz.js`: for file reading and editing
1. `riddle.txt`: a fun text file to explore
1. `AGENT.md`: info about the project environment
1. `learn/prompts/`: example prompts for each step, starting with `00-weather.md`, which shows tool calling by hand

---

## 🐞 Troubleshooting

**Can’t reach Ollama?**

* Make sure `ollama serve` is running
* Check `OLLAMA_HOST` if you changed it
* Test the server with `curl http://localhost:11434/api/tags`

**Model not found?**

* Download it with `ollama pull <model>`
* Make sure `OLLAMA_MODEL` matches a name from `ollama list`

**The model answers but never uses tools?**

* Use a model that supports tool calling. `qwen3.5:4b` is the tested default
* Run with `--verbose` (or `-verbose` for `main.go`) to see what is sent

**Go errors?**

* Run `go mod tidy`
* Make sure you’re using Go 1.24.2 or later

**Tool errors?**

* Use `--verbose` for full error logs
* Check file paths and permissions
* For code search, make sure `rg` is installed (`rg --version`)

**Environment issues?**

* Use `devenv shell` to avoid config problems

---

## 💡 How Tools Work (Under the Hood)

Tools are like plugins. You define:

* **Name** (e.g., `read_file`)
* **Input Schema** (what info it needs)
* **Function** (what it does)

Example tool definition in Go:

```go
var ToolDefinition = ToolDefinition{
    Name:        "read_file",
    Description: "Reads the contents of a file",
    InputSchema: GenerateSchema[ReadFileInput](),
    Function:    ReadFile,
}
```

The schema tells the model what arguments a tool takes. The workshop files generate it from Go structs, so it’s easy to define and reuse. `main.go` writes its schemas by hand as plain maps, which avoids an extra dependency.

---

## 🧭 Workshop Path: Learn by Building

| Phase | What to Focus On                                      |
| ----- | ----------------------------------------------------- |
| **1** | `learn/chat.go`: Ollama integration and response handling   |
| **2** | `learn/read.go`: Tool system, schema generation             |
| **3** | `learn/list_files.go`: Multiple tools, file system          |
| **4** | `learn/bash_tool.go`: Shell execution, error capture        |
| **5** | `learn/edit_tool.go`: File editing, safety checks           |
| **6** | `learn/code_search_tool.go`: Pattern search, ripgrep        |
| **7** | `main.go`: Putting every tool into one agent                |

---

## 🛠️ Developer Environment (Optional)

If you use [`devenv`](https://devenv.sh/), it gives you:

* Go, Node, Python, Rust
* Git and other dev tools
* ripgrep for code search

Ollama is not included, so install it separately.

```bash
devenv shell   # Load everything
devenv test    # Run checks
hello          # Greeting script
```

---

## 🚀 What's Next?

Once you complete the workshop, try building:

* Custom tools (e.g., API caller, web scraper)
* Tool chains (run tools in a sequence)
* Memory features (remember things across sessions)
* A web UI for your agent
* Trying other local models and comparing how well they use tools

---

## 📦 Summary

This workshop helps you:

* Understand agent architecture
* Learn to build smart assistants that run on your own machine
* Grow capabilities step-by-step
* Practice using a local model and Go together

---

Have fun exploring and building your own AI-powered tools! 💻✨

If you have questions or ideas, feel free to fork the repo, open issues, or connect with the community!
