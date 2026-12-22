// Package agent runs the chat loop: it sends the conversation to a model, runs
// the tools the model asks for, and feeds the results back until the model
// answers in plain text.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/subashcs/minicode/internal/ollama"
	"github.com/subashcs/minicode/internal/tools"
)

const (
	maxToolRounds    = 25        // model calls allowed per user message
	maxToolResult    = 12 * 1024 // bytes of any tool result sent to the model
	maxRepeatedCalls = 2         // identical tool calls allowed per user message
	modelRetries     = 1         // extra attempts after a failed model request
	retryDelay       = time.Second
)

var errEmptyReply = errors.New("the model returned an empty response")

// Chatter is the part of a model client the agent needs. *ollama.Client
// implements it.
type Chatter interface {
	Chat(ctx context.Context, req ollama.Request) (ollama.Message, error)
}

// Agent chats with a model and runs tools on its behalf. Client, Tools and
// Term are required; Log is optional.
type Agent struct {
	Client Chatter
	Tools  *tools.Registry
	Term   *Terminal
	Log    *slog.Logger // nil discards logs

	specs []ollama.ToolSpec

	mu     sync.Mutex
	cancel context.CancelFunc // cancels the turn in flight; nil while idle
}

// Run reads messages from the terminal and answers them until the input ends
// or ctx is cancelled. A failed or cancelled turn is reported and dropped; it
// does not stop the session.
func (a *Agent) Run(ctx context.Context) error {
	if a.Log == nil {
		a.Log = slog.New(slog.DiscardHandler)
	}
	a.specs = a.toolSpecs()
	conv := newConversation(systemPrompt)

	for ctx.Err() == nil {
		input, ok := a.Term.Prompt()
		if !ok {
			break
		}
		if strings.TrimSpace(input) == "" {
			continue
		}
		a.handle(ctx, conv, input)
	}
	a.Log.Debug("chat session ended")
	return ctx.Err()
}

// Interrupt cancels the turn that is running. It reports false when the agent
// is idle, so the caller can decide to quit instead.
func (a *Agent) Interrupt() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel == nil {
		return false
	}
	a.cancel()
	return true
}

func (a *Agent) setCancel(cancel context.CancelFunc) {
	a.mu.Lock()
	a.cancel = cancel
	a.mu.Unlock()
}

// handle answers one user message. It is where turn errors are reported, so
// each error is handled exactly once.
func (a *Agent) handle(ctx context.Context, conv *conversation, input string) {
	start := conv.mark()
	conv.add(ollama.Message{Role: ollama.RoleUser, Content: input})

	turnCtx, cancel := context.WithCancel(ctx)
	a.setCancel(cancel)
	err := a.runTurn(turnCtx, conv)
	a.setCancel(nil)
	cancelled := turnCtx.Err() != nil
	cancel()

	switch {
	case cancelled:
		a.Term.Notice("cancelled")
		conv.rollback(start)
	case err != nil:
		a.Term.Error(err.Error())
		conv.rollback(start)
	}
}

// runTurn keeps calling the model until it answers without asking for a tool.
func (a *Agent) runTurn(ctx context.Context, conv *conversation) error {
	repeats := callCounter{}

	for round := 1; round <= maxToolRounds; round++ {
		conv.compact()
		reply, err := a.complete(ctx, conv)
		if err != nil {
			return err
		}
		conv.add(reply)

		if len(reply.ToolCalls) == 0 {
			if reply.Content == "" {
				return errEmptyReply
			}
			return nil
		}
		if err := a.runTools(ctx, conv, reply.ToolCalls, repeats); err != nil {
			return err
		}
	}

	a.Term.Error(fmt.Sprintf("stopped after %d tool rounds", maxToolRounds))
	return nil
}

// complete asks the model for its next message, retrying once if the failure
// might be temporary.
func (a *Agent) complete(ctx context.Context, conv *conversation) (ollama.Message, error) {
	req := ollama.Request{Messages: conv.messages, Tools: a.specs, OnText: a.Term.Text}

	for attempt := 0; ; attempt++ {
		a.Log.Debug("chat request", "messages", len(conv.messages), "tools", len(a.specs))
		reply, err := a.Client.Chat(ctx, req)
		a.Term.EndText()
		if err == nil {
			return reply, nil
		}
		if ctx.Err() != nil || !ollama.Retryable(err) || attempt >= modelRetries {
			return ollama.Message{}, err
		}

		a.Term.Error(err.Error() + " (retrying)")
		select {
		case <-time.After(retryDelay):
		case <-ctx.Done():
			return ollama.Message{}, ctx.Err()
		}
	}
}

// runTools runs each requested tool and adds its result to the conversation.
func (a *Agent) runTools(ctx context.Context, conv *conversation, calls []ollama.ToolCall, repeats callCounter) error {
	for _, call := range calls {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, args := call.Function.Name, call.Function.Arguments
		a.Term.ToolCall(name, args)

		result := a.callTool(ctx, name, args, repeats)
		conv.add(ollama.Message{Role: ollama.RoleTool, Content: result, ToolName: name})
	}
	return nil
}

// callTool runs one tool and returns the text to send back to the model.
// Failures come back as text too, so the model can read them and adjust.
func (a *Agent) callTool(ctx context.Context, name string, args json.RawMessage, repeats callCounter) string {
	if !repeats.allow(name, args) {
		a.Term.Error("repeated call blocked")
		return fmt.Sprintf("error: you already called %s with these exact arguments %d times. Do not repeat it. Use a different tool or different arguments, or answer with what you have.", name, maxRepeatedCalls)
	}

	a.Log.Debug("running tool", "name", name)
	out, err := a.Tools.Execute(ctx, name, args)
	if err != nil {
		a.Term.Error(err.Error())
		return "error: " + err.Error()
	}
	a.Term.ToolResult(out)

	if a.Tools.Mutates(name) && !tools.Denied(out) {
		repeats.reset() // the file changed, so reading it again is legitimate
	}
	if strings.TrimSpace(out) == "" {
		return "(no output)"
	}
	return tools.Truncate(out, maxToolResult)
}

// toolSpecs describes the registered tools in the form the model expects.
func (a *Agent) toolSpecs() []ollama.ToolSpec {
	all := a.Tools.All()
	specs := make([]ollama.ToolSpec, len(all))
	for i, t := range all {
		specs[i] = ollama.FunctionTool(t.Name, t.Description, t.Parameters)
	}
	return specs
}
