package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// maxReadBytes is the most file content one read_file call returns. It is
	// below the agent's cap on tool results, so the footer is never cut off.
	maxReadBytes   = 8 * 1024
	maxScanBytes   = 8 << 20 // most bytes of a file read_file looks at
	maxListEntries = 1000    // most entries list_files returns
)

// ----- read_file -----

type readFileInput struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"` // counted from 1; 0 means the first line
	EndLine   int    `json:"end_line"`   // inclusive; 0 means the last line
}

func readFileTool() Tool {
	return Tool{
		Name: "read_file",
		Description: "Read a file, or a range of its lines, at a given relative path. Use this to see what is inside a file, and to confirm an edit_file change. " +
			"For a long file, pass start_line and end_line to read only the part you need; a final \"... (showing lines\" note is not part of the file. " +
			"If you do not know the path, use repo_map, list_files or code_search first. Do not use it with directory names.",
		Parameters: object(map[string]any{
			"path":       prop("string", "The relative path of the file to read."),
			"start_line": prop("integer", "Optional first line to read, counting from 1."),
			"end_line":   prop("integer", "Optional last line to read, inclusive."),
		}, "path"),
		Run: handler(readFile),
	}
}

func readFile(_ context.Context, in readFileInput) (string, error) {
	if in.Path == "" {
		return "", errors.New("path is required")
	}
	if in.StartLine < 0 || in.EndLine < 0 {
		return "", errors.New("start_line and end_line count from 1")
	}
	if in.EndLine != 0 && in.EndLine < in.StartLine {
		return "", fmt.Errorf("end_line %d is before start_line %d", in.EndLine, in.StartLine)
	}

	f, err := os.Open(in.Path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Read one byte past the limit to learn whether the file was cut short.
	data, err := io.ReadAll(io.LimitReader(f, maxScanBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", in.Path, err)
	}
	cut := len(data) > maxScanBytes
	if cut {
		data = data[:maxScanBytes]
	}

	text, err := selectLines(splitLines(string(data)), in.StartLine, in.EndLine)
	if err != nil {
		return "", err
	}
	if cut {
		text += fmt.Sprintf("\n... (only the first %d bytes of this file can be read)", maxScanBytes)
	}
	return text, nil
}

// splitLines splits s into lines that keep their newline, so joining them
// gives back s exactly.
func splitLines(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// selectLines returns lines first to last, counted from 1, stopping early at
// maxReadBytes. Zero means the start or end of the file. Unless the result is
// the whole file, a footer says which lines it holds and how to get the rest.
func selectLines(lines []string, first, last int) (string, error) {
	total := len(lines)
	first = max(first, 1)
	if last == 0 || last > total {
		last = total
	}
	if total == 0 {
		return "", nil
	}
	if first > total {
		return "", fmt.Errorf("start_line %d is past the end of the file, which has %d lines", first, total)
	}

	var b strings.Builder
	shown := first - 1 // number of the last line written
	for _, line := range lines[first-1 : last] {
		if b.Len()+len(line) > maxReadBytes {
			break
		}
		b.WriteString(line)
		shown++
	}

	note := ""
	if shown < first { // one line alone is over the limit, as in minified files
		b.WriteString(strings.ToValidUTF8(lines[first-1][:maxReadBytes], ""))
		shown = first
		note = fmt.Sprintf("; line %d is too long and was cut", first)
	}
	if first == 1 && shown == total && note == "" {
		return b.String(), nil
	}
	if shown < total {
		note += fmt.Sprintf("; for more, call read_file with start_line=%d", shown+1)
	}
	return fmt.Sprintf("%s\n... (showing lines %d-%d of %d%s)", strings.TrimSuffix(b.String(), "\n"), first, shown, total, note), nil
}

// ----- list_files -----

type listFilesInput struct {
	Path string `json:"path"`
}

func listFilesTool() Tool {
	return Tool{
		Name:        "list_files",
		Description: "List files and directories at a given path. If no path is provided, lists the current directory. Skips .git and .devenv. Use this first when you do not know where a file is.",
		Parameters: object(map[string]any{
			"path": prop("string", "Optional relative path to list. Defaults to the current directory."),
		}),
		Run: handler(listFiles),
	}
}

func listFiles(_ context.Context, in listFilesInput) (string, error) {
	dir := in.Path
	if dir == "" {
		dir = "."
	}

	files := []string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == ".devenv" {
				return filepath.SkipDir
			}
			rel += "/"
		}
		if len(files) == maxListEntries {
			files = append(files, fmt.Sprintf("... (stopped after %d entries; list a subdirectory to see more)", maxListEntries))
			return filepath.SkipAll
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return "", err
	}
	return jsonString(files)
}

// ----- edit_file -----

// editDenied tells the model the user refused. It names the path and whether
// the file already exists, so a small model does not treat the denial as a
// missing file and retry with bash.
func editDenied(path string, exists bool) string {
	state := "does not exist"
	if exists {
		state = "already exists"
	}
	return fmt.Sprintf(deniedPrefix+"%s %s; the file was not changed. This is not a missing-file error. Do not retry with edit_file or bash; ask the user how to proceed.", path, state)
}

type editFileInput struct {
	Path   string `json:"path"`
	OldStr string `json:"old_str"`
	NewStr string `json:"new_str"`
}

func editFileTool(approver Approver) Tool {
	e := editor{approver}
	return Tool{
		Name: "edit_file",
		Description: "Make edits to a text file. Replaces old_str with new_str in the file. old_str must match exactly and appear only once. " +
			"If old_str is empty and the file exists, new_str is appended to it. If old_str is empty and the file does not exist, the file is created with new_str. " +
			"old_str and new_str must be different. Use read_file first to get the exact text to replace, and read_file again afterwards to confirm the change. " +
			"If the result starts with DENIED, the user refused. That is not a missing file. Do not retry with bash.",
		Parameters: object(map[string]any{
			"path":    prop("string", "The path to the file."),
			"old_str": prop("string", "Text to search for. Must match exactly and occur exactly once. Leave empty to append or create."),
			"new_str": prop("string", "Text to replace old_str with."),
		}, "path", "old_str", "new_str"),
		Mutates: true,
		Run:     handler(e.edit),
	}
}

// editor applies edits once the user approves them.
type editor struct {
	approver Approver
}

func (e editor) edit(_ context.Context, in editFileInput) (string, error) {
	if in.Path == "" {
		return "", errors.New("path is required")
	}
	if in.OldStr == in.NewStr {
		return "", errors.New("old_str and new_str must be different")
	}

	content, err := os.ReadFile(in.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist) && in.OldStr == "":
		return e.create(in)
	case err != nil:
		return "", err
	}

	updated, err := replaceOnce(string(content), in)
	if err != nil {
		return "", err
	}
	if !e.approver.Approve(describeEdit(in, true), "modifies an existing file") {
		return editDenied(in.Path, true), nil
	}
	if err := os.WriteFile(in.Path, []byte(updated), 0o644); err != nil {
		return "", err
	}
	return "OK", nil
}

// create writes a new file, creating parent directories as needed.
func (e editor) create(in editFileInput) (string, error) {
	if !e.approver.Approve(describeEdit(in, false), "creates a new file") {
		return editDenied(in.Path, false), nil
	}
	if dir := filepath.Dir(in.Path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(in.Path, []byte(in.NewStr), 0o644); err != nil {
		return "", err
	}
	return "created " + in.Path, nil
}

// replaceOnce returns content with in.OldStr replaced by in.NewStr. An empty
// OldStr appends. OldStr must match exactly one place.
func replaceOnce(content string, in editFileInput) (string, error) {
	if in.OldStr == "" {
		return content + in.NewStr, nil
	}
	switch n := strings.Count(content, in.OldStr); {
	case n == 0:
		return "", fmt.Errorf("old_str not found in %s", in.Path)
	case n > 1:
		return "", fmt.Errorf("old_str appears %d times in %s; make it unique", n, in.Path)
	}
	return strings.Replace(content, in.OldStr, in.NewStr, 1), nil
}

// describeEdit shows an edit for the approval prompt. exists distinguishes
// append from create when old_str is empty.
func describeEdit(in editFileInput, exists bool) string {
	if in.OldStr == "" {
		action := "create"
		if exists {
			action = "append"
		}
		return fmt.Sprintf("edit_file %s\n  %s: %d lines\n%s", in.Path, action, len(splitLines(in.NewStr)), preview(in.NewStr, "+"))
	}
	return fmt.Sprintf("edit_file %s\n  replace:\n%s\n  with:\n%s", in.Path, preview(in.OldStr, "-"), preview(in.NewStr, "+"))
}

// preview marks the first lines of s, and says how many are not shown.
func preview(s, mark string) string {
	const maxLines, maxLine = 12, 120

	lines := splitLines(s)
	var b strings.Builder
	for i, line := range lines {
		if i == maxLines {
			fmt.Fprintf(&b, "    ... %d more lines\n", len(lines)-i)
			break
		}
		line = strings.TrimSuffix(line, "\n")
		if len(line) > maxLine {
			line = strings.ToValidUTF8(line[:maxLine], "") + "..."
		}
		fmt.Fprintf(&b, "    %s %s\n", mark, line)
	}
	return strings.TrimSuffix(b.String(), "\n")
}
