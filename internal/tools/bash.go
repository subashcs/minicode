package tools

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	bashTimeout   = 2 * time.Minute // long enough to install a new project's packages
	maxBashOutput = 16 * 1024       // bytes of command output returned to the model
)

type bashInput struct {
	Command string `json:"command"`
}

func bashTool(approver Approver) Tool {
	b := bashRunner{approver}
	return Tool{
		Name:        "bash",
		Description: "Execute a bash command in the current directory and return its output. Use this to run shell commands such as git status or go test. Commands get no keyboard input and are stopped after 2 minutes, so pass non-interactive flags and do not start servers or watchers. Read-only commands run immediately; anything else needs the user's approval and dangerous commands are blocked. If a command is denied or blocked, do not retry it; explain what you wanted to do instead.",
		Parameters: object(map[string]any{
			"command": prop("string", "The bash command to execute."),
		}, "command"),
		Run: handler(b.run),
	}
}

// bashRunner runs shell commands that the guard allows or the user approves.
type bashRunner struct {
	approver Approver
}

func (b bashRunner) run(ctx context.Context, in bashInput) (string, error) {
	if strings.TrimSpace(in.Command) == "" {
		return "", errors.New("command is required")
	}

	verdict, reason := judge(in.Command)
	switch verdict {
	case verdictDeny:
		// Tell the model why, so it picks another approach instead of retrying.
		return "BLOCKED by guard: " + reason + ". This command was not run.", nil
	case verdictAsk:
		if !b.approver.Approve("bash: "+in.Command, reason) {
			return deniedPrefix + "the command was not run. Do not retry it; ask the user how to proceed.", nil
		}
	}
	return runCommand(ctx, in.Command), nil
}

// runCommand runs a command with a timeout and caps the size of its output.
// Failures are reported in the returned text, not as errors, so the model sees
// them and can react.
func runCommand(ctx context.Context, command string) string {
	ctx, cancel := context.WithTimeout(ctx, bashTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.WaitDelay = 2 * time.Second // do not hang on children that keep the pipe open
	out, err := cmd.CombinedOutput()
	text := Truncate(string(out), maxBashOutput)

	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Sprintf("command timed out after %s and was stopped\noutput so far:\n%s", bashTimeout, text)
	case err != nil:
		return fmt.Sprintf("command failed: %v\noutput:\n%s", err, text)
	}
	return strings.TrimSpace(text)
}
