package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
)

const (
	maxSearchMatches = 50
	maxSearchBytes   = 16 * 1024
	searchTimeout    = 5 * time.Second
)

type OllamaMessage struct {
	Role      string     `json:"role"` // "user", "assistant", "tool"
	Content   string     `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type ToolSchema struct {
	Type     string `json:"type"` // always "function"
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type ChatRequest struct {
	Model    string          `json:"model"`
	Messages []OllamaMessage `json:"messages"`
	Tools    []ToolSchema    `json:"tools,omitempty"`
	Stream   bool            `json:"stream"`
	Think    bool            `json:"think"`
	Options  map[string]any  `json:"options,omitempty"`
}

type ChatResponse struct {
	Message OllamaMessage `json:"message"`
}

type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
	Function    func(ctx context.Context, input json.RawMessage) (string, error)
}

type Agent struct {
	model          string
	ollamaURL      string
	getUserMessage func() (string, bool)
	tools          []ToolDefinition
	verbose        bool
}

func NewAgent(
	model string,
	getUserMessage func() (string, bool),
	tools []ToolDefinition,
	verbose bool,
) *Agent {
	ollamaURL := os.Getenv("OLLAMA_URL")
	if ollamaURL == "" {
		ollamaURL = "http://localhost:11434/api/chat"
	}
	return &Agent{
		model:          model,
		ollamaURL:      ollamaURL,
		getUserMessage: getUserMessage,
		tools:          tools,
		verbose:        verbose,
	}
}

func main() {
	verbose := flag.Bool("verbose", false, "enable verbose logging")
	flag.Parse()

	if *verbose {
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags | log.Lshortfile)
		log.Println("Verbose logging enabled")
	} else {
		log.SetOutput(os.Stdout)
		log.SetFlags(0)
		log.SetPrefix("")
	}

	model := os.Getenv("OLLAMA_MODEL")
	if model == "" {
		model = "qwen3.5:4b"
	}
	if *verbose {
		log.Printf("Using Ollama model: %s", model)
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	getUserMessage := func() (string, bool) {
		if !scanner.Scan() {
			return "", false
		}
		return scanner.Text(), true
	}

	tools := []ToolDefinition{
		ReadFileDefinition,
		ListFilesDefinition,
		BashDefinition,
		CodeSearchDefinition,
	}
	if *verbose {
		log.Printf("Initialized %d tools", len(tools))
	}

	agent := NewAgent(model, getUserMessage, tools, *verbose)
	if err := agent.Run(context.Background()); err != nil {
		fmt.Printf("Error: %s\n", err.Error())
		os.Exit(1)
	}
}

func (a *Agent) Run(ctx context.Context) error {
	conversation := []OllamaMessage{}

	if a.verbose {
		log.Println("Starting chat session with tools enabled")
	}
	fmt.Println("Chat with Ollama (use 'ctrl-c' to quit)")

	for {
		fmt.Print("\u001b[94mYou\u001b[0m: ")
		userInput, ok := a.getUserMessage()
		if !ok {
			if a.verbose {
				log.Println("User input ended, breaking from chat loop")
			}
			break
		}

		if strings.TrimSpace(userInput) == "" {
			if a.verbose {
				log.Println("Skipping empty message")
			}
			continue
		}

		conversation = append(conversation, OllamaMessage{
			Role:    "user",
			Content: userInput,
		})

		for {
			if a.verbose {
				log.Printf("Sending message to Ollama, conversation length: %d", len(conversation))
			}

			message, err := a.runInference(ctx, conversation)
			if err != nil {
				if a.verbose {
					log.Printf("Error during inference: %v", err)
				}
				return err
			}
			conversation = append(conversation, message)

			if message.Content != "" {
				fmt.Printf("\u001b[93mAssistant\u001b[0m: %s\n", message.Content)
			}

			if len(message.ToolCalls) == 0 {
				break
			}

			for _, call := range message.ToolCalls {
				if a.verbose {
					log.Printf("Tool use detected: %s with input: %s", call.Function.Name, string(call.Function.Arguments))
				}
				fmt.Printf("\u001b[96mtool\u001b[0m: %s(%s)\n", call.Function.Name, string(call.Function.Arguments))

				toolResult, toolError := a.executeTool(ctx, call.Function.Name, call.Function.Arguments)
				if toolError != nil {
					fmt.Printf("\u001b[91merror\u001b[0m: %s\n", toolError.Error())
					toolResult = toolError.Error()
				} else {
					fmt.Printf("\u001b[92mresult\u001b[0m: %s\n", toolResult)
				}

				conversation = append(conversation, OllamaMessage{
					Role:    "tool",
					Content: toolResult,
				})
			}
		}
	}

	if a.verbose {
		log.Println("Chat session ended")
	}
	return nil
}

func (a *Agent) executeTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	for _, tool := range a.tools {
		if tool.Name == name {
			if a.verbose {
				log.Printf("Executing tool: %s", tool.Name)
			}
			return tool.Function(ctx, args)
		}
	}
	return "", fmt.Errorf("tool '%s' not found", name)
}

func (a *Agent) runInference(ctx context.Context, conversation []OllamaMessage) (OllamaMessage, error) {
	ollamaTools := make([]ToolSchema, 0, len(a.tools))
	for _, tool := range a.tools {
		var schema ToolSchema
		schema.Type = "function"
		schema.Function.Name = tool.Name
		schema.Function.Description = tool.Description
		schema.Function.Parameters = tool.InputSchema
		ollamaTools = append(ollamaTools, schema)
	}

	reqBody := ChatRequest{
		Model:    a.model,
		Messages: conversation,
		Tools:    ollamaTools,
		Stream:   false,
		Think:    false,
		Options: map[string]any{
			"temperature": 0,
		},
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return OllamaMessage{}, fmt.Errorf("marshal request error: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.ollamaURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return OllamaMessage{}, fmt.Errorf("create request error: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return OllamaMessage{}, fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return OllamaMessage{}, fmt.Errorf("ollama returned %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var chatResp ChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&chatResp); err != nil {
		return OllamaMessage{}, fmt.Errorf("decode response error: %w", err)
	}

	return chatResp.Message, nil
}

// --- Tool Definitions ---

var ReadFileDefinition = ToolDefinition{
	Name:        "read_file",
	Description: "Read the contents of a given relative file path inside the workspace. Do not use this with directory names.",
	InputSchema: GenerateSchema[ReadFileInput](),
	Function:    ReadFile,
}

var ListFilesDefinition = ToolDefinition{
	Name:        "list_files",
	Description: "List files under a relative path inside the workspace. Defaults to '.' if omitted.",
	InputSchema: GenerateSchema[ListFilesInput](),
	Function:    ListFiles,
}

var BashDefinition = ToolDefinition{
	Name:        "bash",
	Description: "Execute a bash command and return its output. Use this to run shell commands.",
	InputSchema: GenerateSchema[BashInput](),
	Function:    Bash,
}

var CodeSearchDefinition = ToolDefinition{
	Name:        "code_search",
	Description: "Search for code patterns or literal strings inside the workspace using regex, file type filters, and context lines.",
	InputSchema: GenerateSchema[CodeSearchInput](),
	Function:    CodeSearch,
}

type ReadFileInput struct {
	Path string `json:"path" jsonschema_description:"Relative path of a file in the workspace."`
}

type ListFilesInput struct {
	Path string `json:"path,omitempty" jsonschema_description:"Optional relative path to list files from."`
}

type BashInput struct {
	Command string `json:"command" jsonschema_description:"The bash command to execute."`
}

type CodeSearchInput struct {
	Pattern       string `json:"pattern" jsonschema_description:"Regex or literal pattern to search for"`
	Path          string `json:"path,omitempty" jsonschema_description:"Optional relative path (file or directory) within the workspace"`
	FileType      string `json:"file_type,omitempty" jsonschema_description:"Optional file extension without dot (e.g. 'go', 'ts', 'py')"`
	CaseSensitive bool   `json:"case_sensitive,omitempty" jsonschema_description:"Case-sensitive matching (default false)"`
	ContextLines  int    `json:"context_lines,omitempty" jsonschema_description:"Number of surrounding context lines (0-5, default 0)"`
	FixedStrings  bool   `json:"fixed_strings,omitempty" jsonschema_description:"Treat pattern as literal text instead of regex"`
}

func ReadFile(_ context.Context, input json.RawMessage) (string, error) {
	var in ReadFileInput
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid read_file input: %w", err)
	}
	target, err := resolveWorkspacePath(".", in.Path)
	if err != nil {
		return "", err
	}
	content, err := os.ReadFile(target)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

func ListFiles(_ context.Context, input json.RawMessage) (string, error) {
	var in ListFilesInput
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid list_files input: %w", err)
	}
	root, err := resolveWorkspacePath(".", in.Path)
	if err != nil {
		return "", err
	}

	skipDirs := map[string]bool{
		".git": true, ".devenv": true, "node_modules": true, "vendor": true,
	}
	var files []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			rel, err := filepath.Rel(root, p)
			if err == nil {
				files = append(files, filepath.ToSlash(rel))
			}
		}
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

func Bash(ctx context.Context, input json.RawMessage) (string, error) {
	var in BashInput
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid bash input: %w", err)
	}
	if strings.TrimSpace(in.Command) == "" {
		return "", fmt.Errorf("command is required")
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "bash", "-c", in.Command)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("Command failed with error: %s\nOutput: %s", err.Error(), string(output)), nil
	}
	return strings.TrimSpace(string(output)), nil
}

func CodeSearch(ctx context.Context, input json.RawMessage) (string, error) {
	var in CodeSearchInput
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid code_search input: %w", err)
	}
	if strings.TrimSpace(in.Pattern) == "" {
		return "", fmt.Errorf("pattern is required")
	}

	target, err := resolveWorkspacePath(".", in.Path)
	if err != nil {
		return "", err
	}

	searchCtx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()

	expr := in.Pattern
	if in.FixedStrings {
		expr = regexp.QuoteMeta(expr)
	}
	if !in.CaseSensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return "", fmt.Errorf("invalid pattern: %w", err)
	}

	ctxLines := clampInt(in.ContextLines, 0, 5)
	extFilter := strings.TrimPrefix(strings.TrimSpace(in.FileType), ".")

	skipDirs := map[string]bool{
		".git": true, ".devenv": true, "node_modules": true, "vendor": true,
	}

	var (
		lines     []string
		truncated bool
		bytesUsed int
	)

	appendLine := func(line string) bool {
		if len(lines) >= maxSearchMatches || bytesUsed+len(line)+1 > maxSearchBytes {
			truncated = true
			return false
		}
		lines = append(lines, line)
		bytesUsed += len(line) + 1
		return true
	}

	walkErr := filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
		if searchCtx.Err() != nil {
			return searchCtx.Err()
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != target && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if extFilter != "" && strings.TrimPrefix(filepath.Ext(p), ".") != extFilter {
			return nil
		}

		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()

		head := make([]byte, 512)
		n, _ := f.Read(head)
		if bytes.IndexByte(head[:n], 0) != -1 {
			return nil
		}
		if _, err := f.Seek(0, 0); err != nil {
			return nil
		}

		var fileLines []string
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			fileLines = append(fileLines, scanner.Text())
		}

		displayPath := filepath.ToSlash(p)
		for i, line := range fileLines {
			if !re.MatchString(line) {
				continue
			}
			start := maxInt(0, i-ctxLines)
			end := minInt(len(fileLines)-1, i+ctxLines)
			for j := start; j <= end; j++ {
				sep := ":"
				if j == i {
					sep = ":>"
				}
				entry := fmt.Sprintf("%s:%d%s%s", displayPath, j+1, sep, fileLines[j])
				if !appendLine(entry) {
					return filepath.SkipAll
				}
			}
			if ctxLines > 0 && !appendLine("--") {
				return filepath.SkipAll
			}
		}
		return nil
	})

	if walkErr != nil && !errors.Is(walkErr, filepath.SkipAll) && searchCtx.Err() == nil {
		return "", fmt.Errorf("code_search failed: %w", walkErr)
	}
	if errors.Is(searchCtx.Err(), context.DeadlineExceeded) && len(lines) == 0 {
		return "", fmt.Errorf("code_search timed out after %s", searchTimeout)
	}
	if len(lines) == 0 {
		return "No matches found", nil
	}

	out := strings.Join(lines, "\n")
	if truncated {
		out += fmt.Sprintf("\n... (truncated at %d lines / %d bytes; narrow path or file_type)", maxSearchMatches, maxSearchBytes)
	}
	return out, nil
}

func resolveWorkspacePath(root, rel string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(rel) == "" {
		return absRoot, nil
	}
	absTarget, err := filepath.Abs(filepath.Join(absRoot, rel))
	if err != nil {
		return "", err
	}
	if absTarget != absRoot && !strings.HasPrefix(absTarget, absRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes workspace root", rel)
	}
	return absTarget, nil
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func GenerateSchema[T any]() map[string]any {
	reflector := jsonschema.Reflector{
		AllowAdditionalProperties: false,
		DoNotReference:            true,
	}
	var v T
	schema := reflector.Reflect(v)

	b, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	var result map[string]any
	if err := json.Unmarshal(b, &result); err != nil {
		panic(err)
	}
	return result
}
