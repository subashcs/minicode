package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

const maxCallSummary = 200 // bytes of a command or arguments shown per call

// describeCall says in plain words what a tool call is about to do, so the
// user does not have to read the model's JSON.
func describeCall(name string, args json.RawMessage) string {
	var in struct {
		Path      string `json:"path"`
		Command   string `json:"command"`
		Pattern   string `json:"pattern"`
		Query     string `json:"query"`
		OldStr    string `json:"old_str"`
		NewStr    string `json:"new_str"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	raw := name + " " + clip(string(args))
	if len(args) > 0 && json.Unmarshal(args, &in) != nil {
		return raw
	}
	path := in.Path
	if path == "" {
		path = "."
	}

	switch name {
	case "read_file":
		switch {
		case in.EndLine > 0:
			return fmt.Sprintf("Read %s, lines %d-%d", path, max(in.StartLine, 1), in.EndLine)
		case in.StartLine > 1:
			return fmt.Sprintf("Read %s from line %d", path, in.StartLine)
		}
		return "Read " + path
	case "list_files":
		return "List files in " + path
	case "repo_map":
		return "Map the code in " + path
	case "code_search":
		return fmt.Sprintf("Search %s for %q", path, in.Pattern)
	case "edit_file":
		if in.OldStr == "" {
			return fmt.Sprintf("Write %d lines to %s", strings.Count(strings.TrimSuffix(in.NewStr, "\n"), "\n")+1, path)
		}
		return "Change " + path
	case "bash":
		return "Run: " + clip(in.Command)
	case "web_search":
		return fmt.Sprintf("Search the web for %q", in.Query)
	case "ask_user":
		return "Ask you a question"
	}
	return raw
}

// clip shortens s to fit on a summary line.
func clip(s string) string {
	if len(s) <= maxCallSummary {
		return s
	}
	return strings.ToValidUTF8(s[:maxCallSummary], "") + "..."
}
