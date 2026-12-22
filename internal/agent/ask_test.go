package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/subashcs/minicode/internal/tools"
)

func TestAskUserAcceptsANumberOrFreeText(t *testing.T) {
	tests := map[string]string{
		"2\n":       "The user answered: Blog",
		"a shop\n":  "The user answered: a shop",
		"9\n":       "The user answered: 9",
		"\n":        "gave no answer",
		"":          "gave no answer",
		"  1  \n":   "The user answered: Portfolio",
		"Blog ok\n": "The user answered: Blog ok",
	}
	args := json.RawMessage(`{"question":"What is it for?","options":["Portfolio","Blog"]}`)
	for input, want := range tests {
		var out bytes.Buffer
		reg := tools.NewRegistry(tools.AskUser(NewTerminal(strings.NewReader(input), &out)))
		got, err := reg.Execute(context.Background(), "ask_user", args)
		if err != nil || !strings.Contains(got, want) {
			t.Errorf("input %q: got %q, %v; want %q", input, got, err, want)
		}
		if !strings.Contains(out.String(), "2. Blog") {
			t.Errorf("options are not shown: %q", out.String())
		}
	}
}

func TestDescribeCall(t *testing.T) {
	tests := []struct{ name, args, want string }{
		{"read_file", `{"path":"a.go","start_line":5,"end_line":9}`, "Read a.go, lines 5-9"},
		{"list_files", ``, "List files in ."},
		{"edit_file", `{"path":"a.html","old_str":"","new_str":"<p>\n</p>\n"}`, "Write 2 lines to a.html"},
		{"edit_file", `{"path":"a.html","old_str":"x","new_str":"y"}`, "Change a.html"},
		{"bash", `{"command":"go test"}`, "Run: go test"},
		{"other", `{"a":1}`, `other {"a":1}`},
	}
	for _, tt := range tests {
		if got := describeCall(tt.name, json.RawMessage(tt.args)); got != tt.want {
			t.Errorf("describeCall(%s, %s) = %q, want %q", tt.name, tt.args, got, tt.want)
		}
	}
}

func TestApprovalHidesNoTerminalEscapes(t *testing.T) {
	var out bytes.Buffer
	NewTerminal(strings.NewReader("n\n"), &out).Approve("bash: rm x\x1b[2K\rls", "because")
	if strings.Contains(out.String(), "\x1b[2K") || strings.Contains(out.String(), "\r") {
		t.Errorf("escape reached the terminal: %q", out.String())
	}
}
