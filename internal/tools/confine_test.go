package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// countingApprover refuses everything and counts how often it was asked.
type countingApprover int

func (c *countingApprover) Approve(string, string) bool {
	*c++
	return false
}

// projectWithLinks moves into a new project that holds a file, a symlink to a
// directory outside it and a dangling symlink. It returns that directory.
func projectWithLinks(t *testing.T) (outside string) {
	t.Helper()
	outside = writeFiles(t, map[string]string{"secret.txt": "top secret\n"})
	t.Chdir(writeFiles(t, map[string]string{"notes.txt": "hello\n"}))
	for link, target := range map[string]string{"link": outside, "dangling": filepath.Join(outside, "new.txt")} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	return outside
}

func TestPathToolsAskOutsideTheProject(t *testing.T) {
	outside := projectWithLinks(t)
	paths := []string{
		filepath.Join(outside, "secret.txt"),
		"link/secret.txt",
		"link/../" + filepath.Base(outside) + "/secret.txt",
		"dangling",
		"..",
	}
	for _, tool := range []string{"read_file", "list_files", "repo_map", "code_search", "edit_file"} {
		for _, path := range paths {
			var asked countingApprover
			args, err := json.Marshal(map[string]string{"path": path, "pattern": "secret", "old_str": "", "new_str": "x"})
			if err != nil {
				t.Fatal(err)
			}
			out, err := NewRegistry(Builtin(&asked)...).Execute(context.Background(), tool, args)
			if err != nil || asked != 1 || !Denied(out) || strings.Contains(out, "top secret") {
				t.Errorf("%s %s: asked %d times, got %q, %v", tool, path, asked, out, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Error("a file was created outside the project without approval")
	}
}

func TestPathToolsDoNotAskInsideTheProject(t *testing.T) {
	projectWithLinks(t)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"notes.txt", "./notes.txt", filepath.Join(wd, "notes.txt")} {
		var asked countingApprover
		args, err := json.Marshal(readFileInput{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		out, err := NewRegistry(Builtin(&asked)...).Execute(context.Background(), "read_file", args)
		if err != nil || asked != 0 || out != "hello\n" {
			t.Errorf("%s: asked %d times, got %q, %v", path, asked, out, err)
		}
	}
}

func TestJudgeAsksAboutLinksLeavingTheProject(t *testing.T) {
	projectWithLinks(t)
	tests := map[string]verdict{
		"cat notes.txt":       verdictAllow,
		"cat link/secret.txt": verdictAsk,
		"ls link":             verdictAsk,
		"cat *":               verdictAsk,
		"cat dangling":        verdictAsk,
		"grep -r x link":      verdictAsk,
	}
	for command, want := range tests {
		if got, reason := judge(command); got != want {
			t.Errorf("judge(%q) = %v (%s), want %v", command, got, reason, want)
		}
	}
}
