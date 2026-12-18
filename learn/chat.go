package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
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
}

type ChatResponse struct {
	Message OllamaMessage `json:"message"`
}

type ToolDefinition struct {
	Schema   ToolSchema
	Function func(args json.RawMessage) (string, error)
}

type Agent struct {
	getUserMessage func() (string, bool)
	tools          []ToolDefinition
	model          string
	ollamaURL      string
	verbose        bool
}

func NewAgent(model string, getUserMessage func() (string, bool), tools []ToolDefinition, verbose bool) *Agent {
	return &Agent{
		getUserMessage: getUserMessage,
		tools:          tools,
		model:          model,
		ollamaURL:      "http://localhost:11434/api/chat",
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

	tools := []ToolDefinition{
		readFileTool(),
	}

	agent := NewAgent(model, getUserMessage, tools, *verbose)
	if err := agent.Run(context.TODO()); err != nil {
		fmt.Printf("Error: %s\n", err.Error())
		os.Exit(1)
	}
}

func (a *Agent) Run(ctx context.Context) error {
	conversation := []OllamaMessage{}

	if a.verbose {
		log.Printf("Starting chat session with model %s", a.model)
	}
	fmt.Println("Chat with agent (use 'ctrl-c' to quit)")

	for {
		fmt.Print("\u001b[94mYou\u001b[0m: ")
		userInput, ok := a.getUserMessage()
		if !ok {
			if a.verbose {
				log.Println("User input ended, breaking from chat loop")
			}
			break
		}

		if userInput == "" {
			if a.verbose {
				log.Println("Skipping empty message")
			}
			continue
		}

		if a.verbose {
			log.Printf("User input received: %q", userInput)
		}

		conversation = append(conversation, OllamaMessage{
			Role:    "user",
			Content: userInput,
		})

		// Loop until the assistant finishes calling tools and replies with text.
		for {
			if a.verbose {
				log.Printf("Sending request to Ollama, conversation length: %d", len(conversation))
			}

			msg, err := a.runInference(ctx, conversation)
			if err != nil {
				if a.verbose {
					log.Printf("Error during inference: %v", err)
				}
				return err
			}
			conversation = append(conversation, msg)

			if len(msg.ToolCalls) == 0 {
				fmt.Printf("\u001b[93mAssistant\u001b[0m: %s\n", msg.Content)
				break
			}

			for _, call := range msg.ToolCalls {
				fmt.Printf("\u001b[92mTool\u001b[0m: %s(%s)\n", call.Function.Name, string(call.Function.Arguments))
				result := a.executeTool(call.Function.Name, call.Function.Arguments)

				conversation = append(conversation, OllamaMessage{
					Role:    "tool",
					Content: result,
				})
			}
		}
	}

	if a.verbose {
		log.Println("Chat session ended")
	}
	return nil
}

func (a *Agent) runInference(ctx context.Context, conversation []OllamaMessage) (OllamaMessage, error) {
	schemas := make([]ToolSchema, len(a.tools))
	for i, t := range a.tools {
		schemas[i] = t.Schema
	}

	reqBody := ChatRequest{
		Model:    a.model,
		Messages: conversation,
		Tools:    schemas,
		Stream:   false,
		Think:    false,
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

func (a *Agent) executeTool(name string, args json.RawMessage) string {
	for _, tool := range a.tools {
		if tool.Schema.Function.Name == name {
			if a.verbose {
				log.Printf("Executing tool %s with args: %s", name, string(args))
			}
			res, err := tool.Function(args)
			if err != nil {
				return fmt.Sprintf("error: %s", err.Error())
			}
			return res
		}
	}
	return fmt.Sprintf("error: unknown tool %q", name)
}

func readFileTool() ToolDefinition {
	var schema ToolSchema
	schema.Type = "function"
	schema.Function.Name = "read_file"
	schema.Function.Description = "Read the contents of a file at the given relative path."
	schema.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "The relative path of the file to read.",
			},
		},
		"required": []string{"path"},
	}

	return ToolDefinition{
		Schema: schema,
		Function: func(args json.RawMessage) (string, error) {
			var input struct {
				Path string `json:"path"`
			}
			if err := json.Unmarshal(args, &input); err != nil {
				return "", err
			}
			content, err := os.ReadFile(input.Path)
			if err != nil {
				return "", err
			}
			return string(content), nil
		},
	}
}
