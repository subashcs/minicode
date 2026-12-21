package tools

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const maxSearchLines = 50 // most matches code_search returns

type codeSearchInput struct {
	Pattern       string `json:"pattern"`
	Path          string `json:"path"`
	FileType      string `json:"file_type"`
	CaseSensitive bool   `json:"case_sensitive"`
}

func codeSearchTool() Tool {
	return Tool{
		Name:        "code_search",
		Description: "Search for code patterns with ripgrep (rg). Use it to find function definitions, variable usage, TODOs or any text in the codebase. It returns file paths and line numbers; follow up with read_file to see the full context.",
		Parameters: object(map[string]any{
			"pattern":        prop("string", "The search pattern or regex."),
			"path":           prop("string", "Optional file or directory to search in. Defaults to the current directory."),
			"file_type":      prop("string", "Optional ripgrep file type to limit the search to, such as 'go', 'js' or 'py'."),
			"case_sensitive": prop("boolean", "Whether the search is case sensitive. Defaults to false."),
		}, "pattern"),
		Run: handler(codeSearch),
	}
}

func codeSearch(ctx context.Context, in codeSearchInput) (string, error) {
	if in.Pattern == "" {
		return "", errors.New("pattern is required")
	}

	args := []string{"--line-number", "--with-filename", "--color=never", "--max-columns=300"}
	if !in.CaseSensitive {
		args = append(args, "--ignore-case")
	}
	if in.FileType != "" {
		args = append(args, "--type", in.FileType)
	}
	target := in.Path
	if target == "" {
		target = "."
	}
	args = append(args, "--", in.Pattern, target)

	out, err := exec.CommandContext(ctx, "rg", args...).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			// ripgrep exits with 1 when nothing matches; that is not an error.
			return "No matches found", nil
		}
		return "", searchError(err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > maxSearchLines {
		return strings.Join(lines[:maxSearchLines], "\n") +
			fmt.Sprintf("\n... (showing first %d of %d matches)", maxSearchLines, len(lines)), nil
	}
	return strings.Join(lines, "\n"), nil
}

// searchError turns a failed ripgrep run into something the model can act on,
// such as the regex error ripgrep printed.
func searchError(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("ripgrep (rg) is not installed")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
			return fmt.Errorf("ripgrep failed: %s", stderr)
		}
	}
	return fmt.Errorf("ripgrep failed: %w", err)
}
