package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFiles creates the named files under a new temporary directory.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func execute(t *testing.T, tool string, args any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	// Approve, because temporary directories are outside the project.
	return registry(true).Execute(context.Background(), tool, raw)
}

func TestReadFileLineRanges(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\nfour\n"})
	path := filepath.Join(dir, "a.txt")

	tests := []struct {
		start, end int
		want       string
	}{
		{0, 0, "one\ntwo\nthree\nfour\n"},
		{2, 3, "two\nthree\n... (showing lines 2-3 of 4; for more, call read_file with start_line=4)"},
		{3, 0, "three\nfour\n... (showing lines 3-4 of 4)"},
		{1, 99, "one\ntwo\nthree\nfour\n"},
	}
	for _, tt := range tests {
		got, err := execute(t, "read_file", readFileInput{Path: path, StartLine: tt.start, EndLine: tt.end})
		if err != nil || got != tt.want {
			t.Errorf("lines %d-%d = %q, %v; want %q", tt.start, tt.end, got, err, tt.want)
		}
	}

	for _, bad := range []readFileInput{
		{Path: path, StartLine: 9},
		{Path: path, StartLine: 3, EndLine: 2},
		{Path: path, StartLine: -1},
	} {
		if _, err := execute(t, "read_file", bad); err == nil {
			t.Errorf("lines %d-%d: want an error", bad.StartLine, bad.EndLine)
		}
	}
}

func TestReadFileStopsOnALineAndSaysWhereToContinue(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	dir := writeFiles(t, map[string]string{"long.txt": strings.Repeat(line, 200)})

	got, err := execute(t, "read_file", readFileInput{Path: filepath.Join(dir, "long.txt")})
	if err != nil {
		t.Fatal(err)
	}
	fits := maxReadBytes / len(line)
	want := fmt.Sprintf("(showing lines 1-%d of 200; for more, call read_file with start_line=%d)", fits, fits+1)
	if !strings.HasSuffix(got, want) {
		t.Errorf("got suffix %q, want %q", got[len(got)-120:], want)
	}
}

func TestReadFileCutsAnOverlongLine(t *testing.T) {
	dir := writeFiles(t, map[string]string{"min.js": strings.Repeat("a", maxReadBytes*2) + "\nend\n"})

	got, err := execute(t, "read_file", readFileInput{Path: filepath.Join(dir, "min.js")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > maxReadBytes+200 || !strings.Contains(got, "line 1 is too long") || !strings.Contains(got, "start_line=2") {
		t.Errorf("len %d, suffix %q", len(got), got[len(got)-120:])
	}
}

func TestRepoMap(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"main.go":           "package main\n\ntype App struct {\n}\n\nfunc main() {\n}\n",
		"web/nav.css":       ".nav {\n  color: red;\n}\n@media (max-width: 600px) {\n}\n",
		"web/app.ts":        "const x = 1\nexport function render() {}\nconst load = async () => {}\n",
		"web/index.html":    "<div>\n<nav class=\"top\">\n<div id=\"hero\">\n",
		"logo.png":          "binary",
		"node_modules/a.js": "function hidden() {}\n",
		".cache/state.go":   "func hidden() {}\n",
	})

	got, err := execute(t, "repo_map", repoMapInput{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"main.go (7 lines)", "3: type App struct", "6: func main()",
		"1: .nav", "4: @media (max-width: 600px)",
		"2: export function render()", "3: const load = async () => {}",
		`2: <nav class="top">`, `3: <div id="hero">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("map is missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"logo.png", "hidden", "const x"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("map should not contain %q:\n%s", unwanted, got)
		}
	}
}

// mapOf writes count Go files of 20 functions each, moves into their directory
// so that paths in the map are short, and maps it.
func mapOf(t *testing.T, count int) string {
	t.Helper()
	files := map[string]string{}
	for i := range count {
		files[fmt.Sprintf("f%03d.go", i)] = strings.Repeat("func aReasonablyLongFunctionName(input string) error {}\n", 20)
	}
	t.Chdir(writeFiles(t, files))

	got, err := execute(t, "repo_map", repoMapInput{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > maxMapBytes+200 {
		t.Errorf("map of %d files is %d bytes", count, len(got))
	}
	return got
}

func TestRepoMapFitsItsBudget(t *testing.T) {
	got := mapOf(t, 30)
	for _, want := range []string{"f029.go", "1: func", "+17 more", "some definitions left out"} {
		if !strings.Contains(got, want) {
			t.Errorf("want fewer definitions per file, missing %q:\n%s", want, got)
		}
	}

	one, err := execute(t, "repo_map", repoMapInput{Path: "f000.go"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(one, "20: func") {
		t.Errorf("outline of one file should show every definition:\n%s", one)
	}

	if got := mapOf(t, 100); !strings.Contains(got, "f099.go") || strings.Contains(got, "1: func") {
		t.Errorf("want every file name and no definitions:\n%s", got)
	}
	if got := mapOf(t, 500); !strings.Contains(got, "some entries are missing") {
		t.Errorf("want a note that files are missing:\n%s", got)
	}
}
