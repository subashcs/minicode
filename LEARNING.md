# Learn by Building Minicode

This repo is also a **hands-on way to learn how coding agents work**. Start from a basic chatbot and add tools (file reading, shell commands, code search, web search) and guardrails, until you have built the full agent yourself. No AI expertise needed. For a deeper overview of how agents work, see [ghuntley.com/agent](https://ghuntley.com/agent/).

To install and run the finished agent, see [README.md](README.md).

Each step adds one capability and is runnable on its own. Add `--verbose` to any step to see detailed logs. Run every command from the project root so sample files under `example` folder are found.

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

---

## How the workshop loop works

Every program in `learn/` runs the same loop:

1. Wait for your input
2. Send the conversation to the local model through Ollama
3. The model either answers or asks to use a tool
4. The agent runs the tool (for example, reads a file) and sends the result back
5. Repeat until the model answers in plain text

A tool is a **name**, an **input schema** (what arguments it takes) and a **function** (what it does). The schema is what tells the model how to call it:

```go
var ToolDefinition = ToolDefinition{
    Name:        "read_file",
    Description: "Reads the contents of a file",
    InputSchema: GenerateSchema[ReadFileInput](),
    Function:    ReadFile,
}
```

The `learn/` programs generate schemas from Go structs. The shipped agent in `internal/tools` writes them by hand as plain maps.

---

## 1. Basic Chat

A simple chatbot that talks to your local model. Thinking is turned off so replies come back quickly.

```bash
go run learn/chat.go
```

* ➡️ Try: “Hello!”

## 2. Read Files

The model can read files from your computer.

```bash
go run learn/read.go
```

* ➡️ Try: Reading a file by creating one under example folder

## 3. Explore Folders

The model can look around your directory.

```bash
go run learn/list_files.go
```

* ➡️ Try: “List all files in this folder”
* ➡️ Try: “What’s in example/sample.txt?”

## 4. Run Shell Commands

The model can run terminal commands.

```bash
go run learn/bash_tool.go
```

* ➡️ Try: “Run git status”
* ➡️ Try: “List all .go files using bash”

> ⚠️ This `bash` tool runs whatever command the model asks for. Only use it in folders you trust.

### 4b. Guardrails for Bash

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

## 5. Edit Files

The model can now **modify code** and create files.

```bash
go run learn/edit_tool.go
```

* ➡️ Try: “Create a Python hello world script” / "Update some file with new data" 

## 6. Search Code

Pattern search powered by [ripgrep](https://github.com/BurntSushi/ripgrep).

```bash
go run learn/code_search_tool.go
```

* ➡️ Try: “Find all function definitions in Go files”
* ➡️ Try: “Search for TODO comments”

## 7. Chain Several Tools

Earlier steps add tools one at a time. This one shows **tool chaining**: one request causes several tools to run in sequence, and each result feeds the next call. The agent has three tools on purpose: `web_search`, `write_file` and `read_file`.

```bash
go run learn/tool_chain.go
```

* ➡️ Try: “Look up Kathmandu Marriott Hotel, save a short summary to example/hotel.md, then read that file back”
* ➡️ Try: “Read riddle.txt, write your answer to example/riddle-answer.txt, then confirm by reading it”

## 8. Everything Together

`cmd/minicode` combines these tools with `repo_map`, `ask_user` and the parser-based guard. See [README.md](README.md) to install and run it.

---

## What's Next?

* Custom tools (an API caller, a web scraper)
* Memory across sessions
* A web UI for your agent
* Trying other local models and comparing how well they use tools
