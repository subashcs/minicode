package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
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

	tools := []ToolDefinition{WebSearchDefinition}

	agent := NewAgent(model, getUserMessage, tools, *verbose)
	if err := agent.Run(context.TODO()); err != nil {
		fmt.Printf("Error: %s\n", err.Error())
		os.Exit(1)
	}
}

func (a *Agent) Run(ctx context.Context) error {
	conversation := []OllamaMessage{}
	fmt.Println("Chat with Ollama Web Search Agent (use 'ctrl-c' to quit)")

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

		for {
			if a.verbose {
				log.Printf("Sending request to Ollama (%s), conversation length: %d", a.model, len(conversation))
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

var WebSearchDefinition = ToolDefinition{
	Name:        "web_search",
	Description: "Search the web for current information and return the top results (title, URL, and snippet).",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "The search query to look up on the web.",
			},
			"max_results": map[string]any{
				"type":        "integer",
				"description": "Maximum number of results to return (default 5, max 10).",
			},
		},
		"required": []string{"query"},
	},
	Function: WebSearch,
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
	linkRegex    = regexp.MustCompile(`<a[^>]*class="result__a"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	snippetRegex = regexp.MustCompile(`<a[^>]*class="result__snippet"[^>]*>(.*?)</a>|<div[^>]*class="result__snippet"[^>]*>(.*?)</div>`)
	tagRegex     = regexp.MustCompile(`<[^>]+>`)
)

func WebSearch(input json.RawMessage) (string, error) {
	var in WebSearchInput
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Query) == "" {
		return "", fmt.Errorf("query cannot be empty")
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

	resp, err := http.DefaultClient.Do(req)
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
		rawURL := html.UnescapeString(m[1])
		title := cleanHTML(m[2])
		snip := ""
		if i < len(snippets) {
			if snippets[i][1] != "" {
				snip = cleanHTML(snippets[i][1])
			} else {
				snip = cleanHTML(snippets[i][2])
			}
		}

		results = append(results, SearchResult{
			Title:   title,
			URL:     rawURL,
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
