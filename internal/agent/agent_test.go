package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/subashcs/minicode/internal/ollama"
	"github.com/subashcs/minicode/internal/tools"
)

// scriptedModel replies from a fixed script and records what it was sent.
type scriptedModel struct {
	replies []ollama.Message
	errs    []error // returned before replies, one per call
	calls   int
	last    []ollama.Message
}

func (m *scriptedModel) Chat(_ context.Context, req ollama.Request) (ollama.Message, error) {
	m.last = append([]ollama.Message(nil), req.Messages...)
	i := m.calls
	m.calls++
	if i < len(m.errs) && m.errs[i] != nil {
		return ollama.Message{}, m.errs[i]
	}
	reply := m.replies[min(i-countNonNil(m.errs), len(m.replies)-1)]
	if reply.Content != "" && req.OnText != nil {
		req.OnText(reply.Content)
	}
	return reply, nil
}

func countNonNil(errs []error) int {
	n := 0
	for _, e := range errs {
		if e != nil {
			n++
		}
	}
	return n
}

func toolCall(name, args string) ollama.ToolCall {
	return ollama.ToolCall{Function: ollama.FunctionCall{Name: name, Arguments: json.RawMessage(args)}}
}

// run feeds input to an agent and returns what it printed.
func run(t *testing.T, model Chatter, reg *tools.Registry, input string) string {
	t.Helper()
	var out bytes.Buffer
	a := &Agent{Client: model, Tools: reg, Term: NewTerminal(strings.NewReader(input), &out)}
	if err := a.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func echoTool(runs *int) tools.Tool {
	return tools.Tool{
		Name:       "echo",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{"text"}},
		Run: func(_ context.Context, args json.RawMessage) (string, error) {
			*runs++
			return "echoed " + string(args), nil
		},
	}
}

func TestToolResultsFeedTheNextCall(t *testing.T) {
	runs := 0
	model := &scriptedModel{replies: []ollama.Message{
		{Role: ollama.RoleAssistant, ToolCalls: []ollama.ToolCall{toolCall("echo", `{"text":"hi"}`)}},
		{Role: ollama.RoleAssistant, Content: "done"},
	}}
	out := run(t, model, tools.NewRegistry(echoTool(&runs)), "say hi\n")

	if runs != 1 || model.calls != 2 {
		t.Fatalf("runs = %d, model calls = %d", runs, model.calls)
	}
	last := model.last[len(model.last)-1]
	if last.Role != ollama.RoleTool || last.ToolName != "echo" || !strings.Contains(last.Content, "hi") {
		t.Errorf("model's last message = %+v", last)
	}
	if !strings.Contains(out, "Assistant") || !strings.Contains(out, "done") {
		t.Errorf("output = %q", out)
	}
}

func TestRepeatedCallsAreBlocked(t *testing.T) {
	runs := 0
	loop := ollama.Message{Role: ollama.RoleAssistant, ToolCalls: []ollama.ToolCall{toolCall("echo", `{"text":"x"}`)}}
	model := &scriptedModel{replies: []ollama.Message{loop, loop, loop, loop, {Role: ollama.RoleAssistant, Content: "ok"}}}
	out := run(t, model, tools.NewRegistry(echoTool(&runs)), "go\n")

	if runs != maxRepeatedCalls {
		t.Errorf("tool ran %d times, want %d", runs, maxRepeatedCalls)
	}
	if !strings.Contains(out, "repeated call blocked") {
		t.Errorf("output = %q", out)
	}
}

func TestOnlyAnEditThatChangesAFileResetsTheRepeatCount(t *testing.T) {
	// The model echoes twice, edits, then echoes the same thing again.
	for answer, wantRuns := range map[string]int{"y": 3, "n": 2} {
		t.Chdir(t.TempDir())
		runs := 0
		call := func(name, args string) ollama.Message {
			return ollama.Message{Role: ollama.RoleAssistant, ToolCalls: []ollama.ToolCall{toolCall(name, args)}}
		}
		echo := call("echo", `{"text":"x"}`)
		edit := call("edit_file", `{"path":"a.txt","old_str":"","new_str":"x"}`)
		model := &scriptedModel{replies: []ollama.Message{echo, echo, edit, echo, {Role: ollama.RoleAssistant, Content: "ok"}}}

		var out bytes.Buffer
		term := NewTerminal(strings.NewReader("go\n"+answer+"\n"), &out)
		reg := tools.NewRegistry(append(tools.Builtin(term), echoTool(&runs))...)
		if err := (&Agent{Client: model, Tools: reg, Term: term}).Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if runs != wantRuns {
			t.Errorf("answer %q: echo ran %d times, want %d", answer, runs, wantRuns)
		}
	}
}

func TestBadArgumentsAreReportedToTheModel(t *testing.T) {
	runs := 0
	model := &scriptedModel{replies: []ollama.Message{
		{Role: ollama.RoleAssistant, ToolCalls: []ollama.ToolCall{toolCall("echo", `{}`)}},
		{Role: ollama.RoleAssistant, Content: "sorry"},
	}}
	run(t, model, tools.NewRegistry(echoTool(&runs)), "go\n")

	if runs != 0 {
		t.Error("tool ran despite missing argument")
	}
	last := model.last[len(model.last)-1]
	if !strings.Contains(last.Content, `missing required argument "text"`) {
		t.Errorf("model was told %q", last.Content)
	}
}

func TestFailedTurnIsDroppedAndSessionContinues(t *testing.T) {
	model := &scriptedModel{
		errs:    []error{&ollama.APIError{Status: 404, Message: "model not found"}},
		replies: []ollama.Message{{Role: ollama.RoleAssistant, Content: "back"}},
	}
	out := run(t, model, tools.NewRegistry(), "first\nsecond\n")

	if !strings.Contains(out, "model not found") || !strings.Contains(out, "back") {
		t.Errorf("output = %q", out)
	}
	// The failed turn ("first") must not linger in the history.
	for _, m := range model.last {
		if m.Content == "first" {
			t.Error("failed turn is still in the conversation")
		}
	}
}

func TestRetriesTransientErrors(t *testing.T) {
	model := &scriptedModel{
		errs:    []error{errors.New("connection reset")},
		replies: []ollama.Message{{Role: ollama.RoleAssistant, Content: "recovered"}},
	}
	out := run(t, model, tools.NewRegistry(), "hi\n")
	if !strings.Contains(out, "(retrying)") || !strings.Contains(out, "recovered") {
		t.Errorf("output = %q", out)
	}
}

func TestCompactStubsOldToolResults(t *testing.T) {
	conv := newConversation("system")
	big := strings.Repeat("x", 1000)
	for range 10 {
		conv.add(ollama.Message{Role: ollama.RoleTool, Content: big, ToolName: "read_file"})
	}
	conv.compact()

	stubs := 0
	for _, m := range conv.messages {
		if strings.HasPrefix(m.Content, "[old read_file result omitted") {
			stubs++
		}
	}
	if want := 10 - keepRecentResults; stubs != want {
		t.Errorf("stubbed %d results, want %d", stubs, want)
	}
}

func TestRollback(t *testing.T) {
	conv := newConversation("system")
	mark := conv.mark()
	conv.add(ollama.Message{Role: ollama.RoleUser, Content: "x"})
	conv.rollback(mark)
	if len(conv.messages) != 1 {
		t.Errorf("len = %d", len(conv.messages))
	}
}

func TestSystemPromptTreatsDenialAsRefusal(t *testing.T) {
	for _, want := range []string{"DENIED", "not a missing file", "Do not switch to bash", "Do not claim the change succeeded"} {
		if !strings.Contains(systemPrompt, want) {
			t.Errorf("system prompt missing %q", want)
		}
	}
}

func TestTerminalApprove(t *testing.T) {
	tests := map[string]bool{
		"y\n":                    true,
		"YES\n":                  true,
		"n\n":                    false,
		"No\n":                   false,
		"":                       false,
		"\n":                     false, // blank, then end of input
		"\n\ny\n":                true,  // pasted blank lines do not answer
		"Read riddle.txt\ny\n":   true,  // leftover pasted text does not answer
		"Read riddle.txt\nn\n":   false,
		"Read riddle.txt\n\n":    false, // never auto-approves
		"maybe\nyes please\ny\n": true,
	}
	for input, want := range tests {
		var out bytes.Buffer
		term := NewTerminal(strings.NewReader(input), &out)
		if got := term.Approve("do it", "because"); got != want {
			t.Errorf("Approve with input %q = %v, want %v", input, got, want)
		}
	}
}
