package main

// Tool-chain example: one user request can cause several tools to run in
// sequence. The model uses each tool's result as input to the next one.
//
// Typical chains this agent is set up for:
//   web_search → write_file → read_file   (look up, save, verify)
//   read_file  → write_file → read_file   (inspect, note, confirm)
//
//	go run learn/tool_chain.go
//	go run learn/tool_chain.go --verbose

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxToolRounds = 10
	systemPrompt  = `You are a research assistant that chains tools. One user request often needs several tools in sequence. Use each tool's output as input to the next. Do not skip steps.

Typical chains:
- Look up and save: web_search, then write_file, then read_file to confirm.
- Inspect then note: read_file, then write_file, then read_file.

Prefer relative paths under example/. Keep saved notes short. After the chain finishes, reply with a brief summary of what you did.`
)

type OllamaMessage struct {
	Role      string     `json:"role"`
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
	Type     string `json:"type"`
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
	Name        string
	Description string
	Parameters  map[string]any
	Function    func(input json.RawMessage) (string, error)
}

type Agent struct {
	model          string
	ollamaURL      string
	getUserMessage func() (string, bool)
	tools          []ToolDefinition
	verbose        bool
}

func NewAgent(model string, getUserMessage func() (string, bool), tools []ToolDefinition, verbose bool) *Agent {
	return &Agent{
		model:          model,
		ollamaURL:      "http://localhost:11434/api/chat",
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

	scanner := bufio.NewScanner(os.Stdin)
	getUserMessage := func() (string, bool) {
		if !scanner.Scan() {
			return "", false
		}
		return scanner.Text(), true
	}

	tools := []ToolDefinition{WebSearchDefinition, WriteFileDefinition, ReadFileDefinition}
	agent := NewAgent(model, getUserMessage, tools, *verbose)
	if err := agent.Run(context.TODO()); err != nil {
		fmt.Printf("Error: %s\n", err.Error())
		os.Exit(1)
	}
}

func (a *Agent) Run(ctx context.Context) error {
	conversation := []OllamaMessage{{Role: "system", Content: systemPrompt}}
	fmt.Println("Tool-chain agent (use 'ctrl-c' to quit)")
	fmt.Println("Try: look something up and save a short note under example/")

	for {
		fmt.Print("\u001b[94mYou\u001b[0m: ")
		userInput, ok := a.getUserMessage()
		if !ok {
			break
		}
		if userInput == "" {
			continue
		}

		conversation = append(conversation, OllamaMessage{
			Role:    "user",
			Content: userInput,
		})

		for round := 1; ; round++ {
			if round > maxToolRounds {
				fmt.Printf("\u001b[91merror\u001b[0m: stopped after %d tool rounds\n", maxToolRounds)
				break
			}

			msg, err := a.runInference(ctx, conversation)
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
				fmt.Printf("\u001b[96mtool\u001b[0m: %s(%s)\n", call.Function.Name, string(call.Function.Arguments))

				result, err := a.executeTool(call.Function.Name, call.Function.Arguments)
				if err != nil {
					fmt.Printf("\u001b[91merror\u001b[0m: %s\n", err.Error())
					result = err.Error()
				} else {
					fmt.Printf("\u001b[92mresult\u001b[0m: %s\n", result)
				}

				conversation = append(conversation, OllamaMessage{
					Role:    "tool",
					Content: result,
				})
			}
		}
	}
	return nil
}

func (a *Agent) runInference(ctx context.Context, conversation []OllamaMessage) (OllamaMessage, error) {
	schemas := make([]ToolSchema, 0, len(a.tools))
	for _, t := range a.tools {
		var s ToolSchema
		s.Type = "function"
		s.Function.Name = t.Name
		s.Function.Description = t.Description
		s.Function.Parameters = t.Parameters
		schemas = append(schemas, s)
	}

	reqBody := ChatRequest{
		Model:    a.model,
		Messages: conversation,
		Tools:    schemas,
		Stream:   false,
		Think:    false,
		Options:  map[string]any{"temperature": 0},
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

func (a *Agent) executeTool(name string, args json.RawMessage) (string, error) {
	for _, tool := range a.tools {
		if tool.Name == name {
			if a.verbose {
				log.Printf("Executing tool %s with args: %s", name, string(args))
			}
			return tool.Function(args)
		}
	}
	return "", fmt.Errorf("tool '%s' not found", name)
}

func objectSchema(props map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

var WebSearchDefinition = ToolDefinition{
	Name:        "web_search",
	Description: "Search the web for current information and return the top results (title, URL, and snippet). Use this first when the user asks you to look something up.",
	Parameters: objectSchema(map[string]any{
		"query":       prop("string", "The search query to look up on the web."),
		"max_results": prop("integer", "Maximum number of results to return (default 5, max 10)."),
	}, "query"),
	Function: WebSearch,
}

var WriteFileDefinition = ToolDefinition{
	Name:        "write_file",
	Description: "Create or overwrite a text file with the given content. Use this after gathering information, to save a short note.",
	Parameters: objectSchema(map[string]any{
		"path":    prop("string", "Relative path of the file to write, for example example/notes.md."),
		"content": prop("string", "Full text to write to the file."),
	}, "path", "content"),
	Function: WriteFile,
}

var ReadFileDefinition = ToolDefinition{
	Name:        "read_file",
	Description: "Read the contents of a file at a given relative path. Use this to inspect a file, or to confirm what write_file just saved.",
	Parameters: objectSchema(map[string]any{
		"path": prop("string", "The relative path of the file to read."),
	}, "path"),
	Function: ReadFile,
}

type WebSearchInput struct {
	Query      string `json:"query"`
	MaxResults int    `json:"max_results,omitempty"`
}

type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

var (
	webSearchClient = &http.Client{Timeout: 15 * time.Second}
	linkRegex       = regexp.MustCompile(`<a[^>]*class="result__a"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	snippetRegex    = regexp.MustCompile(`<a[^>]*class="result__snippet"[^>]*>(.*?)</a>|<div[^>]*class="result__snippet"[^>]*>(.*?)</div>`)
	tagRegex        = regexp.MustCompile(`<[^>]+>`)
)

func WebSearch(input json.RawMessage) (string, error) {
	var in WebSearchInput
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Query) == "" {
		return "", errors.New("query cannot be empty")
	}

	limit := in.MaxResults
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
	}

	searchURL := "https://html.duckduckgo.com/html/?q=" + url.QueryEscape(in.Query)
	req, err := http.NewRequest(http.MethodGet, searchURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; GoOllamaAgent/1.0)")

	resp, err := webSearchClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("search request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("search returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	page := string(body)

	links := linkRegex.FindAllStringSubmatch(page, limit)
	snippets := snippetRegex.FindAllStringSubmatch(page, limit)

	results := make([]SearchResult, 0, len(links))
	for i, m := range links {
		snip := ""
		if i < len(snippets) {
			if snippets[i][1] != "" {
				snip = cleanHTML(snippets[i][1])
			} else {
				snip = cleanHTML(snippets[i][2])
			}
		}
		results = append(results, SearchResult{
			Title:   cleanHTML(m[2]),
			URL:     html.UnescapeString(m[1]),
			Snippet: snip,
		})
	}

	if len(results) == 0 {
		return "No search results found.", nil
	}

	out, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func cleanHTML(s string) string {
	s = tagRegex.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(s)
}

func WriteFile(input json.RawMessage) (string, error) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("path is required")
	}

	if dir := filepath.Dir(in.Path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(in.Path, []byte(in.Content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(in.Content), in.Path), nil
}

func ReadFile(input json.RawMessage) (string, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("path is required")
	}

	content, err := os.ReadFile(in.Path)
	if err != nil {
		return "", err
	}
	return string(content), nil
}
