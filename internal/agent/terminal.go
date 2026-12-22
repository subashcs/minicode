package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/subashcs/minicode/internal/tools"
)

const maxDisplayResult = 600 // bytes of a tool result shown to the user

// ANSI colours used for each kind of output.
const (
	colorReset   = "\u001b[0m"
	colorUser    = "\u001b[94m"
	colorAgent   = "\u001b[93m"
	colorTool    = "\u001b[96m"
	colorResult  = "\u001b[92m"
	colorError   = "\u001b[91m"
	colorConfirm = "\u001b[95m"
)

func paint(color, s string) string { return color + s + colorReset }

// Terminal is the agent's console. It reads what the user types, prints the
// conversation in colour and asks for approval. It satisfies tools.Approver.
//
// It reads from a single input, so the chat prompt and the approval prompts
// never compete for the same keystrokes. A Terminal is not safe for
// concurrent use.
type Terminal struct {
	in        *bufio.Scanner
	out       io.Writer
	streaming bool // assistant text is in the middle of a line
}

// NewTerminal returns a Terminal that reads from in and writes to out.
func NewTerminal(in io.Reader, out io.Writer) *Terminal {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	return &Terminal{in: scanner, out: out}
}

// ReadLine returns the next line of input, or false at end of input.
func (t *Terminal) ReadLine() (string, bool) {
	if !t.in.Scan() {
		return "", false
	}
	return t.in.Text(), true
}

// Prompt shows the chat prompt and reads the user's message.
func (t *Terminal) Prompt() (string, bool) {
	fmt.Fprint(t.out, paint(colorUser, "You")+": ")
	return t.ReadLine()
}

// Text prints a chunk of the assistant's streamed reply.
func (t *Terminal) Text(chunk string) {
	if !t.streaming {
		// Skip leading blank tokens so the label is not followed by a gap.
		chunk = strings.TrimLeft(chunk, " \t\r\n")
		if chunk == "" {
			return
		}
		fmt.Fprint(t.out, paint(colorAgent, "Assistant")+": ")
		t.streaming = true
	}
	fmt.Fprint(t.out, chunk)
}

// EndText finishes the line that Text was writing, if any.
func (t *Terminal) EndText() {
	if t.streaming {
		fmt.Fprintln(t.out)
		t.streaming = false
	}
}

// ToolCall says what the model is about to do.
func (t *Terminal) ToolCall(name string, args json.RawMessage) {
	fmt.Fprintf(t.out, "%s %s\n", paint(colorTool, "●"), tools.Printable(describeCall(name, args)))
}

// Ask shows the model's question with numbered options and reads the answer,
// which is an option's number or the user's own words. It reports false for an
// empty line or the end of input. It satisfies tools.Asker.
func (t *Terminal) Ask(question string, options []string) (string, bool) {
	fmt.Fprintf(t.out, "%s: %s\n", paint(colorConfirm, "question"), tools.Printable(question))
	hint := "Your answer (Enter to skip)"
	if len(options) > 0 {
		hint = "Type a number or your own answer (Enter to skip)"
	}
	for i, option := range options {
		fmt.Fprintf(t.out, "  %d. %s\n", i+1, tools.Printable(option))
	}
	fmt.Fprintf(t.out, "%s: ", paint(colorConfirm, hint))

	line, ok := t.ReadLine()
	line = strings.TrimSpace(line)
	if !ok || line == "" {
		return "", false
	}
	if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(options) {
		return options[n-1], true
	}
	return line, true
}

// ToolResult shows a shortened tool result. The model receives the full text.
func (t *Terminal) ToolResult(result string) {
	if len(result) > maxDisplayResult {
		head := strings.ToValidUTF8(result[:maxDisplayResult], "")
		result = head + fmt.Sprintf("\n... (showing first %d of %d bytes)", maxDisplayResult, len(result))
	}
	fmt.Fprintf(t.out, "%s: %s\n", paint(colorResult, "result"), result)
}

// Error shows an error message.
func (t *Terminal) Error(msg string) {
	fmt.Fprintf(t.out, "%s: %s\n", paint(colorError, "error"), msg)
}

// Notice shows a short status message, such as "cancelled".
func (t *Terminal) Notice(msg string) {
	fmt.Fprintln(t.out, paint(colorError, msg))
}

// Approve describes what the agent wants to do and waits for an explicit
// answer: y or yes approves, n or no refuses. Anything else is ignored and the
// question is asked again, because lines left over from a multi-line paste must
// not answer it. End of input means no.
func (t *Terminal) Approve(action, reason string) bool {
	fmt.Fprintf(t.out, "%s: needs approval (%s)\n", paint(colorConfirm, "guard"), reason)
	fmt.Fprintf(t.out, "%s  %s\n", paint(colorConfirm, "approve?"), tools.Printable(action))

	for {
		fmt.Fprintf(t.out, "%s: ", paint(colorConfirm, "Run this? [y/n]"))
		answer, ok := t.ReadLine()
		if !ok {
			fmt.Fprintln(t.out)
			return false
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
		fmt.Fprintln(t.out, paint(colorConfirm, "Please answer y or n (other input is ignored)."))
	}
}
