// Package ollama is a small client for Ollama's streaming /api/chat endpoint.
//
// It knows nothing about agents or tools beyond the wire format: callers hand
// it a conversation and the tool specs the model may use, and get back the
// assistant's reply, including any tool calls it asked for.
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultHost is where Ollama listens unless told otherwise.
const DefaultHost = "http://localhost:11434"

// Message roles.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Message is one entry in a conversation.
type Message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`

	// ToolName is set on RoleTool messages so the model can match a result to
	// the call that produced it.
	ToolName string `json:"tool_name,omitempty"`
}

// ToolCall is a request from the model to run a tool.
type ToolCall struct {
	Function FunctionCall `json:"function"`
}

// FunctionCall names the tool and carries its JSON arguments.
type FunctionCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolSpec describes a tool to the model.
type ToolSpec struct {
	Type     string       `json:"type"` // always "function"
	Function FunctionSpec `json:"function"`
}

// FunctionSpec is the name, description and JSON schema of a tool.
type FunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// FunctionTool builds a ToolSpec for a function-style tool.
func FunctionTool(name, description string, parameters map[string]any) ToolSpec {
	return ToolSpec{
		Type:     "function",
		Function: FunctionSpec{Name: name, Description: description, Parameters: parameters},
	}
}

// Request is one call to the model.
type Request struct {
	Messages []Message
	Tools    []ToolSpec

	// OnText, if set, receives the reply's text as it streams in.
	OnText func(chunk string)
}

// Client talks to an Ollama server. Only Model is required; the zero value of
// every other field is usable.
type Client struct {
	Host   string       // base URL; empty means DefaultHost
	Model  string       // e.g. "qwen3.5:4b"
	NumCtx int          // context window in tokens; 0 lets Ollama choose
	HTTP   *http.Client // nil means http.DefaultClient

	// IdleTimeout is the longest wait for the next byte of a reply, including
	// the first, which covers loading the model. 0 means wait forever.
	IdleTimeout time.Duration
}

// TimeoutError means Ollama sent nothing for longer than the idle timeout.
type TimeoutError struct {
	After time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("ollama sent nothing for %s and the request was stopped; try again or raise -timeout", e.After)
}

// APIError is an error reported by the Ollama server. Status is the HTTP
// status, or zero when the error arrived in the middle of a stream.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Status == 0 {
		return "ollama: " + e.Message
	}
	return fmt.Sprintf("ollama returned %d %s: %s", e.Status, http.StatusText(e.Status), e.Message)
}

// Retryable reports whether trying the same request again might succeed.
// Network failures and 5xx responses are worth another attempt; client errors
// (such as "model not found"), in-stream errors and timeouts are not.
func Retryable(err error) bool {
	var timeout *TimeoutError
	if errors.As(err, &timeout) {
		return false // a stuck model would only make the user wait twice
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status >= 500
	}
	return true
}

// NormalizeHost turns a value like "localhost:11434", as used by the
// OLLAMA_HOST environment variable, into a base URL.
func NormalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return DefaultHost
	}
	if !strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://") {
		host = "http://" + host
	}
	return strings.TrimRight(host, "/")
}

// The wire format of a chat request and of each streamed response line.
type chatRequest struct {
	Model    string      `json:"model"`
	Messages []Message   `json:"messages"`
	Tools    []ToolSpec  `json:"tools,omitempty"`
	Stream   bool        `json:"stream"`
	Think    bool        `json:"think"`
	Options  chatOptions `json:"options"`
}

type chatOptions struct {
	Temperature float64 `json:"temperature"`
	NumCtx      int     `json:"num_ctx,omitempty"`
}

type chatChunk struct {
	Message Message `json:"message"`
	Error   string  `json:"error,omitempty"`
}

// Chat sends the request and streams the reply. The returned message holds the
// complete text and every tool call the model made.
func (c *Client) Chat(ctx context.Context, req Request) (Message, error) {
	body, err := json.Marshal(chatRequest{
		Model:    c.Model,
		Messages: req.Messages,
		Tools:    req.Tools,
		Stream:   true,
		Think:    false, // thinking makes small models slow without helping tool use
		Options:  chatOptions{Temperature: 0, NumCtx: c.NumCtx},
	})
	if err != nil {
		return Message{}, fmt.Errorf("encode request: %w", err)
	}

	// The timer cancels the request unless the reply keeps arriving.
	reqCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var idle *time.Timer
	if c.IdleTimeout > 0 {
		idle = time.AfterFunc(c.IdleTimeout, func() { cancel(&TimeoutError{After: c.IdleTimeout}) })
		defer idle.Stop()
	}
	// stopped explains a failure caused by the timer or by the caller.
	stopped := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var timeout *TimeoutError
		if errors.As(context.Cause(reqCtx), &timeout) {
			return timeout
		}
		return nil
	}

	host := NormalizeHost(c.Host)
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, host+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return Message{}, fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		if cause := stopped(); cause != nil {
			return Message{}, cause
		}
		return Message{}, fmt.Errorf("could not reach ollama at %s (is `ollama serve` running?): %w", host, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return Message{}, &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	var reply io.Reader = resp.Body
	if idle != nil {
		reply = &idleReader{r: resp.Body, timer: idle, timeout: c.IdleTimeout}
	}
	msg, err := readStream(reply, req.OnText)
	if err != nil {
		if cause := stopped(); cause != nil {
			return Message{}, cause
		}
		return Message{}, err
	}
	return msg, nil
}

// idleReader restarts the idle timer each time data arrives.
type idleReader struct {
	r       io.Reader
	timer   *time.Timer
	timeout time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.timer.Reset(r.timeout)
	}
	return n, err
}

// readStream reads the newline-delimited JSON stream into one message.
func readStream(body io.Reader, onText func(string)) (Message, error) {
	reply := Message{Role: RoleAssistant}
	var text strings.Builder

	dec := json.NewDecoder(body)
	for {
		var chunk chatChunk
		err := dec.Decode(&chunk)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Message{}, fmt.Errorf("decode response: %w", err)
		}
		if chunk.Error != "" {
			return Message{}, &APIError{Message: chunk.Error}
		}

		if t := chunk.Message.Content; t != "" {
			text.WriteString(t)
			if onText != nil {
				onText(t)
			}
		}
		reply.ToolCalls = append(reply.ToolCalls, chunk.Message.ToolCalls...)
	}

	reply.Content = strings.TrimSpace(text.String())
	return reply, nil
}
