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
	maxFileBytes   = 1 << 20 // most bytes read_file returns
	maxListEntries = 1000    // most entries list_files returns
)

// ----- read_file -----

type readFileInput struct {
	Path string `json:"path"`
}

func readFileTool() Tool {
	return Tool{
		Name:        "read_file",
		Description: "Read the contents of a file at a given relative path. Use this to see what is inside a file, and to confirm an edit_file change. If you do not know the path, use list_files or code_search first. Do not use it with directory names.",
		Parameters: object(map[string]any{
			"path": prop("string", "The relative path of the file to read."),
		}, "path"),
		Run: handler(readFile),
	}
}

func readFile(_ context.Context, in readFileInput) (string, error) {
	if in.Path == "" {
		return "", errors.New("path is required")
	}
	f, err := os.Open(in.Path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Read one byte past the limit to learn whether the file was cut short.
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", in.Path, err)
	}
	if len(data) > maxFileBytes {
		return strings.ToValidUTF8(string(data[:maxFileBytes]), "") +
			fmt.Sprintf("\n... (file truncated after %d bytes)", maxFileBytes), nil
	}
	return string(data), nil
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
	return fmt.Sprintf("DENIED by user: %s %s; the file was not changed. This is not a missing-file error. Do not retry with edit_file or bash; ask the user how to proceed.", path, state)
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

// describeEdit summarises an edit for the approval prompt. exists distinguishes
// append from create when old_str is empty.
func describeEdit(in editFileInput, exists bool) string {
	clip := func(s string) string {
		s = strings.ReplaceAll(s, "\n", `\n`)
		if len(s) > 200 {
			s = strings.ToValidUTF8(s[:200], "") + "..."
		}
		return s
	}
	if in.OldStr == "" {
		action := "create"
		if exists {
			action = "append"
		}
		return fmt.Sprintf("edit_file %s\n  %s: %s", in.Path, action, clip(in.NewStr))
	}
	return fmt.Sprintf("edit_file %s\n  replace: %s\n  with:    %s", in.Path, clip(in.OldStr), clip(in.NewStr))
}
