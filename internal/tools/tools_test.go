package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixedApprover answers every approval request the same way.
type fixedApprover bool

func (f fixedApprover) Approve(string, string) bool { return bool(f) }

func registry(approve bool) *Registry {
	return NewRegistry(Builtin(fixedApprover(approve))...)
}

func TestExecuteValidatesArguments(t *testing.T) {
	r := registry(false)
	tests := []struct {
		tool, args, wantErr string
	}{
		{"read_file", `{"path":"x"}`, ""},
		{"read_file", `{}`, `missing required argument "path"`},
		{"read_file", `{"path":3}`, `must be of type string`},
		{"web_search", `{"query":"x","max_results":"3"}`, `must be of type integer`},
		{"nope", `{}`, `unknown tool "nope"; available tools: read_file`},
		{"read_file", `[1]`, `must be a JSON object`},
	}
	for _, tt := range tests {
		err := validateOnly(r, tt.tool, tt.args)
		switch {
		case tt.wantErr == "" && err != nil:
			t.Errorf("%s %s: unexpected error %v", tt.tool, tt.args, err)
		case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
			t.Errorf("%s %s: error %v, want it to contain %q", tt.tool, tt.args, err, tt.wantErr)
		}
	}
}

// validateOnly runs Execute against a registry whose tools only report
// whether they were reached, so only validation is exercised.
func validateOnly(r *Registry, name, args string) error {
	stub := make([]Tool, len(r.All()))
	for i, tool := range r.All() {
		tool.Run = func(context.Context, json.RawMessage) (string, error) { return "ran", nil }
		stub[i] = tool
	}
	_, err := NewRegistry(stub...).Execute(context.Background(), name, json.RawMessage(args))
	return err
}

func TestListFilesNeedsNoArguments(t *testing.T) {
	if _, err := registry(false).Execute(context.Background(), "list_files", nil); err != nil {
		t.Fatal(err)
	}
}

func TestEditFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes", "a.txt")
	run := func(r *Registry, oldStr, newStr string) (string, error) {
		args, _ := json.Marshal(editFileInput{Path: path, OldStr: oldStr, NewStr: newStr})
		return r.Execute(context.Background(), "edit_file", args)
	}

	if out, _ := run(registry(false), "", "hello"); out != editDenied(path, false) {
		t.Fatalf("denied create: got %q", out)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("file was created without approval")
	}

	r := registry(true)
	if out, err := run(r, "", "hello world"); err != nil || out != "created "+path {
		t.Fatalf("create: %q, %v", out, err)
	}
	if out, err := run(r, "world", "there"); err != nil || out != "OK" {
		t.Fatalf("replace: %q, %v", out, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "hello there" {
		t.Fatalf("file = %q", got)
	}
	if _, err := run(r, "missing", "x"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing old_str: %v", err)
	}
	if out, _ := run(registry(false), "hello", "bye"); out != editDenied(path, true) {
		t.Fatalf("denied replace: got %q", out)
	}
	if out, _ := run(registry(false), "", "more"); out != editDenied(path, true) {
		t.Fatalf("denied append: got %q", out)
	}
}

func TestDescribeEditDistinguishesCreateAndAppend(t *testing.T) {
	in := editFileInput{Path: "example/hotel.md", NewStr: "note"}
	if got := describeEdit(in, false); !strings.Contains(got, "create:") {
		t.Errorf("create: got %q", got)
	}
	if got := describeEdit(in, true); !strings.Contains(got, "append:") {
		t.Errorf("append: got %q", got)
	}
}

func TestEditDeniedNamesExistingFile(t *testing.T) {
	got := editDenied("example/hotel.md", true)
	for _, want := range []string{"example/hotel.md", "already exists", "not a missing-file error", "Do not retry"} {
		if !strings.Contains(got, want) {
			t.Errorf("denied existing: %q missing %q", got, want)
		}
	}
	got = editDenied("example/hotel.md", false)
	if !strings.Contains(got, "does not exist") {
		t.Errorf("denied create: got %q", got)
	}
}

func TestReplaceOnceRejectsAmbiguousMatch(t *testing.T) {
	_, err := replaceOnce("a a", editFileInput{Path: "f", OldStr: "a", NewStr: "b"})
	if err == nil || !strings.Contains(err.Error(), "appears 2 times") {
		t.Fatalf("got %v", err)
	}
}

func TestBashBlocksAndApproves(t *testing.T) {
	run := func(approve bool, command string) string {
		args, _ := json.Marshal(bashInput{Command: command})
		out, err := registry(approve).Execute(context.Background(), "bash", args)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := run(true, "sudo ls"); !strings.HasPrefix(out, "BLOCKED") {
		t.Errorf("sudo: %q", out)
	}
	if out := run(false, "touch should_not_exist"); !strings.HasPrefix(out, "DENIED") {
		t.Errorf("denied: %q", out)
	}
	if out := run(false, "echo hello"); out != "hello" {
		t.Errorf("allowed: %q", out)
	}
}

func TestParseResults(t *testing.T) {
	page := `<a class="result__a" href="https://example.com">Example <b>Site</b></a>
<a class="result__snippet" href="x">A &amp; B</a>`
	got := parseResults(page, 5)
	if len(got) != 1 || got[0].Title != "Example Site" || got[0].URL != "https://example.com" || got[0].Snippet != "A & B" {
		t.Fatalf("got %+v", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("short", 10); got != "short" {
		t.Errorf("got %q", got)
	}
	if got := Truncate(strings.Repeat("x", 20), 5); !strings.HasPrefix(got, "xxxxx\n... (output truncated") {
		t.Errorf("got %q", got)
	}
}
