package main

// A single coding agent that brings together every tool built in this
// workshop: read_file, list_files, bash, edit_file and code_search.
// It talks to a local Ollama model over the /api/chat HTTP endpoint with
// thinking turned off. Standard library only.
//
// Run from the directory you want the agent to work in:
//
//	go run src/main.go
//	go run src/main.go -model gemma3:4b -verbose
//
// Or build a binary and run it from any project folder:
//
//	make build && cd ~/my-project && /path/to/bin/agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultModel   = "qwen3.5:4b"
	defaultHost    = "http://localhost:11434"
	maxToolRounds  = 25 // tool-call rounds allowed per user message
	maxSearchLines = 50 // matches shown from code_search before truncating

	systemPrompt = `You are a coding agent working in the user's current directory. Use the tools to read files, list files, search code, run commands and edit files instead of guessing. Use relative paths. Keep answers short. When you have enough information, reply in plain text without calling more tools.`
)

// ----- Ollama API types -----

type Message struct {
	Role      string     `json:"role"` // "system", "user", "assistant" or "tool"
	Content   string     `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type functionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type toolSpec struct {
	Type     string       `json:"type"` // always "function"
	Function functionSpec `json:"function"`
}

type chatRequest struct {
	Model    string         `json:"model"`
	Messages []Message      `json:"messages"`
	Tools    []toolSpec     `json:"tools,omitempty"`
	Stream   bool           `json:"stream"`
	Think    bool           `json:"think"`
	Options  map[string]any `json:"options,omitempty"`
}

type chatResponse struct {
	Message Message `json:"message"`
	Error   string  `json:"error,omitempty"`
}

// ----- Tools -----

type Tool struct {
	Name        string
	Description string
	Parameters  map[string]any
	Run         func(args json.RawMessage) (string, error)
}

func builtinTools() []Tool {
	return []Tool{
		{
			Name:        "read_file",
			Description: "Read the contents of a file at a given relative path. Use this to see what is inside a file. Do not use it with directory names.",
			Parameters: objectSchema(map[string]any{
				"path": prop("string", "The relative path of the file to read."),
			}, "path"),
			Run: readFile,
		},
		{
			Name:        "list_files",
			Description: "List files and directories at a given path. If no path is provided, lists the current directory. Skips .git and .devenv.",
			Parameters: objectSchema(map[string]any{
				"path": prop("string", "Optional relative path to list. Defaults to the current directory."),
			}),
			Run: listFiles,
		},
		{
			Name:        "bash",
			Description: "Execute a bash command in the current directory and return its output. Use this to run shell commands such as git status or go test.",
			Parameters: objectSchema(map[string]any{
				"command": prop("string", "The bash command to execute."),
			}, "command"),
			Run: runBash,
		},
		{
			Name: "edit_file",
			Description: "Make edits to a text file. Replaces old_str with new_str in the file. old_str must match exactly and appear only once. " +
				"If old_str is empty and the file exists, new_str is appended to it. If old_str is empty and the file does not exist, the file is created with new_str. " +
				"old_str and new_str must be different.",
			Parameters: objectSchema(map[string]any{
				"path":    prop("string", "The path to the file."),
				"old_str": prop("string", "Text to search for. Must match exactly and occur exactly once. Leave empty to append or create."),
				"new_str": prop("string", "Text to replace old_str with."),
			}, "path", "old_str", "new_str"),
			Run: editFile,
		},
		{
			Name:        "code_search",
			Description: "Search for code patterns with ripgrep (rg). Use it to find function definitions, variable usage, TODOs or any text in the codebase.",
			Parameters: objectSchema(map[string]any{
				"pattern":        prop("string", "The search pattern or regex."),
				"path":           prop("string", "Optional file or directory to search in. Defaults to the current directory."),
				"file_type":      prop("string", "Optional ripgrep file type to limit the search to, such as 'go', 'js' or 'py'."),
				"case_sensitive": prop("boolean", "Whether the search is case sensitive. Defaults to false."),
			}, "pattern"),
			Run: codeSearch,
		},
	}
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

func objectSchema(props map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func readFile(args json.RawMessage) (string, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	if in.Path == "" {
		return "", errors.New("path is required")
	}

	content, err := os.ReadFile(in.Path)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

func listFiles(args json.RawMessage) (string, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	dir := "."
	if in.Path != "" {
		dir = in.Path
	}

	files := []string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if info.IsDir() && (info.Name() == ".git" || info.Name() == ".devenv") {
			return filepath.SkipDir
		}
		if info.IsDir() {
			rel += "/"
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return "", err
	}

	out, err := json.Marshal(files)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func runBash(args json.RawMessage) (string, error) {
	var in struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Command) == "" {
		return "", errors.New("command is required")
	}

	out, err := exec.Command("bash", "-c", in.Command).CombinedOutput()
	if err != nil {
		// Report failures back to the model rather than stopping the agent.
		return fmt.Sprintf("command failed: %v\noutput:\n%s", err, out), nil
	}
	return strings.TrimSpace(string(out)), nil
}

func editFile(args json.RawMessage) (string, error) {
	var in struct {
		Path   string `json:"path"`
		OldStr string `json:"old_str"`
		NewStr string `json:"new_str"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	if in.Path == "" {
		return "", errors.New("path is required")
	}
	if in.OldStr == in.NewStr {
		return "", errors.New("old_str and new_str must be different")
	}

	content, err := os.ReadFile(in.Path)
	if err != nil {
		if os.IsNotExist(err) && in.OldStr == "" {
			if dir := filepath.Dir(in.Path); dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return "", err
				}
			}
			if err := os.WriteFile(in.Path, []byte(in.NewStr), 0o644); err != nil {
				return "", err
			}
			return "created " + in.Path, nil
		}
		return "", err
	}

	old := string(content)
	var updated string
	if in.OldStr == "" {
		updated = old + in.NewStr // empty old_str means append
	} else {
		switch count := strings.Count(old, in.OldStr); {
		case count == 0:
			return "", fmt.Errorf("old_str not found in %s", in.Path)
		case count > 1:
			return "", fmt.Errorf("old_str appears %d times in %s; make it unique", count, in.Path)
		}
		updated = strings.Replace(old, in.OldStr, in.NewStr, 1)
	}

	if err := os.WriteFile(in.Path, []byte(updated), 0o644); err != nil {
		return "", err
	}
	return "OK", nil
}

func codeSearch(args json.RawMessage) (string, error) {
	var in struct {
		Pattern       string `json:"pattern"`
		Path          string `json:"path"`
		FileType      string `json:"file_type"`
		CaseSensitive bool   `json:"case_sensitive"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	if in.Pattern == "" {
		return "", errors.New("pattern is required")
	}

	rgArgs := []string{"--line-number", "--with-filename", "--color=never"}
	if !in.CaseSensitive {
		rgArgs = append(rgArgs, "--ignore-case")
	}
	if in.FileType != "" {
		rgArgs = append(rgArgs, "--type", in.FileType)
	}
	target := "."
	if in.Path != "" {
		target = in.Path
	}
	rgArgs = append(rgArgs, "--", in.Pattern, target)

	out, err := exec.Command("rg", rgArgs...).Output()
	if err != nil {
		// ripgrep exits with 1 when nothing matches; that is not an error.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "No matches found", nil
		}
		return "", fmt.Errorf("ripgrep failed (is rg installed?): %w", err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > maxSearchLines {
		return strings.Join(lines[:maxSearchLines], "\n") +
			fmt.Sprintf("\n... (showing first %d of %d matches)", maxSearchLines, len(lines)), nil
	}
	return strings.TrimSpace(string(out)), nil
}

// ----- Agent -----

type Agent struct {
	host           string
	model          string
	tools          []Tool
	verbose        bool
	client         *http.Client
	getUserMessage func() (string, bool)
}

func (a *Agent) vlogf(format string, args ...any) {
	if a.verbose {
		log.Printf(format, args...)
	}
}

func (a *Agent) Run(ctx context.Context) error {
	conversation := []Message{{Role: "system", Content: systemPrompt}}
	fmt.Printf("Coding agent using %s (ctrl-c to quit)\n", a.model)

	for {
		fmt.Print("\u001b[94mYou\u001b[0m: ")
		userInput, ok := a.getUserMessage()
		if !ok {
			break
		}
		if strings.TrimSpace(userInput) == "" {
			continue
		}
		conversation = append(conversation, Message{Role: "user", Content: userInput})

		// Keep going until the model answers without calling a tool.
		for round := 1; ; round++ {
			if round > maxToolRounds {
				fmt.Printf("\u001b[91merror\u001b[0m: stopped after %d tool rounds\n", maxToolRounds)
				break
			}

			msg, err := a.chat(ctx, conversation)
			if err != nil {
				return err
			}
			conversation = append(conversation, msg)

			if msg.Content != "" {
				fmt.Printf("\u001b[93mAssistant\u001b[0m: %s\n", msg.Content)
			}
			if len(msg.ToolCalls) == 0 {
				break
			}

			for _, call := range msg.ToolCalls {
				name := call.Function.Name
				fmt.Printf("\u001b[96mtool\u001b[0m: %s(%s)\n", name, string(call.Function.Arguments))

				result, err := a.execute(name, call.Function.Arguments)
				if err != nil {
					fmt.Printf("\u001b[91merror\u001b[0m: %s\n", err)
					result = "error: " + err.Error()
				} else {
					fmt.Printf("\u001b[92mresult\u001b[0m: %s\n", result)
				}

				conversation = append(conversation, Message{Role: "tool", Content: result})
			}
		}
	}

	a.vlogf("chat session ended")
	return nil
}

func (a *Agent) chat(ctx context.Context, conversation []Message) (Message, error) {
	specs := make([]toolSpec, 0, len(a.tools))
	for _, t := range a.tools {
		specs = append(specs, toolSpec{
			Type: "function",
			Function: functionSpec{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
			},
		})
	}

	body, err := json.Marshal(chatRequest{
		Model:    a.model,
		Messages: conversation,
		Tools:    specs,
		Stream:   false,
		Think:    false,
		Options:  map[string]any{"temperature": 0},
	})
	if err != nil {
		return Message{}, fmt.Errorf("marshal request: %w", err)
	}

	a.vlogf("POST %s/api/chat model=%s messages=%d tools=%d", a.host, a.model, len(conversation), len(specs))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.host+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return Message{}, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return Message{}, fmt.Errorf("could not reach ollama at %s (is `ollama serve` running?): %w", a.host, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Message{}, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Message{}, fmt.Errorf("ollama returned %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}

	var out chatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Message{}, fmt.Errorf("decode response: %w", err)
	}
	if out.Error != "" {
		return Message{}, fmt.Errorf("ollama: %s", out.Error)
	}
	return out.Message, nil
}

func (a *Agent) execute(name string, args json.RawMessage) (string, error) {
	for _, t := range a.tools {
		if t.Name == name {
			a.vlogf("executing tool %s", name)
			return t.Run(args)
		}
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// ----- main -----

func ollamaHost() string {
	h := os.Getenv("OLLAMA_HOST")
	if h == "" {
		return defaultHost
	}
	if !strings.HasPrefix(h, "http://") && !strings.HasPrefix(h, "https://") {
		h = "http://" + h
	}
	return strings.TrimRight(h, "/")
}

func main() {
	modelFlag := flag.String("model", "", "Ollama model to use (default: $OLLAMA_MODEL or "+defaultModel+")")
	verbose := flag.Bool("verbose", false, "enable verbose logging to stderr")
	flag.Parse()

	log.SetOutput(os.Stderr)
	if *verbose {
		log.SetFlags(log.LstdFlags | log.Lshortfile)
	} else {
		log.SetFlags(0)
	}

	model := *modelFlag
	if model == "" {
		model = os.Getenv("OLLAMA_MODEL")
	}
	if model == "" {
		model = defaultModel
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	getUserMessage := func() (string, bool) {
		if !scanner.Scan() {
			return "", false
		}
		return scanner.Text(), true
	}

	agent := &Agent{
		host:           ollamaHost(),
		model:          model,
		tools:          builtinTools(),
		verbose:        *verbose,
		client:         &http.Client{Timeout: 10 * time.Minute},
		getUserMessage: getUserMessage,
	}
	if err := agent.Run(context.Background()); err != nil {
		fmt.Printf("Error: %s\n", err)
		os.Exit(1)
	}
}
