package agent

import (
	"encoding/json"
	"fmt"

	"github.com/subashcs/minicode/src/internal/ollama"
)

const (
	keepRecentResults = 6   // newest tool results kept in full; older ones are stubbed
	staleResultMin    = 300 // tool results shorter than this are never stubbed
)

// conversation is the message history sent to the model.
type conversation struct {
	messages []ollama.Message
}

func newConversation(system string) *conversation {
	return &conversation{messages: []ollama.Message{{Role: ollama.RoleSystem, Content: system}}}
}

func (c *conversation) add(m ollama.Message) {
	c.messages = append(c.messages, m)
}

// mark returns a position that rollback can return to.
func (c *conversation) mark() int { return len(c.messages) }

// rollback drops every message added after mark. It is used to discard a turn
// that failed or was cancelled, so no half-finished tool calls are left behind.
func (c *conversation) rollback(mark int) {
	c.messages = c.messages[:mark]
}

// compact replaces old, large tool results with a short stub so a long session
// does not fill the model's context window. The newest results stay intact.
func (c *conversation) compact() {
	kept := 0
	for i := len(c.messages) - 1; i >= 0; i-- {
		m := &c.messages[i]
		if m.Role != ollama.RoleTool {
			continue
		}
		kept++
		if kept <= keepRecentResults || len(m.Content) < staleResultMin {
			continue
		}
		name := m.ToolName
		if name == "" {
			name = "tool"
		}
		m.Content = fmt.Sprintf("[old %s result omitted to save context (%d bytes); call the tool again if you need it]", name, len(m.Content))
	}
}

// callCounter stops a model that is stuck repeating itself.
type callCounter map[string]int

// allow records a call and reports whether it is still within the limit for
// identical calls.
func (c callCounter) allow(name string, args json.RawMessage) bool {
	key := name + " " + string(args)
	c[key]++
	return c[key] <= maxRepeatedCalls
}

// reset forgets every call. It is used after a file changes, when repeating a
// read is legitimate.
func (c callCounter) reset() { clear(c) }
