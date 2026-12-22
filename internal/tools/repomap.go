package tools

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	maxMapBytes     = 8 * 1024   // most bytes repo_map returns
	maxMapFiles     = 1000       // most files repo_map looks at
	maxMapSymbols   = 12         // most definitions shown per file
	maxMapFileBytes = 512 * 1024 // larger files are listed but not outlined
	maxSymbolLine   = 300        // longer lines are minified code, not definitions
	maxSymbolBytes  = 80         // most bytes shown of one definition
)

// Each pattern matches a line that starts a definition worth showing. They are
// deliberately simple: a map only has to say where to look.
var (
	goSymbol  = regexp.MustCompile(`^(func|type)\s`)
	jsSymbol  = regexp.MustCompile(`^(export\s+)?(default\s+)?((async\s+)?function\b|(abstract\s+)?class\s|interface\s|enum\s|type\s+\w+.*=)|^export\s+(default|const|let)\s|^(const|let)\s+\w+\s*=\s*(async\s*)?(\(|function\b)`)
	pySymbol  = regexp.MustCompile(`^\s*(async\s+)?(def|class)\s`)
	cssSymbol = regexp.MustCompile(`^[^\s/*}][^{};]*\{`)
	htmlPart  = regexp.MustCompile(`<(title|h1|h2|header|nav|main|section|footer)\b|\sid="`)
	mdHeading = regexp.MustCompile(`^#{1,3}\s`)
)

// symbolPattern returns the pattern for a file, or nil if the file is listed
// by name only. ok is false for files the map leaves out, such as images.
func symbolPattern(path string) (pattern *regexp.Regexp, ok bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return goSymbol, true
	case ".js", ".jsx", ".mjs", ".ts", ".tsx", ".vue", ".svelte", ".astro":
		return jsSymbol, true
	case ".py":
		return pySymbol, true
	case ".css", ".scss", ".less":
		return cssSymbol, true
	case ".html", ".htm":
		return htmlPart, true
	case ".md":
		return mdHeading, true
	case ".json", ".yaml", ".yml", ".toml":
		return nil, true
	}
	return nil, false
}

// skippedDir reports whether a directory holds dependencies, build output or
// tool state rather than the project's own source.
func skippedDir(name string) bool {
	switch name {
	case "node_modules", "vendor", "dist", "build", "out", "coverage", "target", "__pycache__":
		return true
	}
	return strings.HasPrefix(name, ".")
}

type repoMapInput struct {
	Path string `json:"path"`
}

func repoMapTool() Tool {
	return Tool{
		Name: "repo_map",
		Description: "Get an overview of the project: source files with line counts, and their main definitions with line numbers. " +
			"Use it first in a large or unfamiliar project, then read_file with start_line and end_line. Pass a directory to map only that part, or one file to outline it.",
		Parameters: object(map[string]any{
			"path": prop("string", "Optional directory or file to map. Defaults to the current directory."),
		}),
		Run: handler(repoMap),
	}
}

// mappedFile is one entry of the repo map.
type mappedFile struct {
	path    string
	lines   int      // 0 if the file was too large to read
	symbols []string // "line: definition"
}

func repoMap(ctx context.Context, in repoMapInput) (string, error) {
	root := in.Path
	if root == "" {
		root = "."
	}

	var files []mappedFile
	stopped := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil && path == root:
			return err
		case err != nil:
			return nil // leave unreadable entries out of the overview
		case d.IsDir():
			if path != root && skippedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}

		pattern, ok := symbolPattern(path)
		if !ok || !d.Type().IsRegular() {
			return nil
		}
		if len(files) == maxMapFiles {
			stopped = true
			return filepath.SkipAll
		}
		files = append(files, outlineFile(path, d, pattern))
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "No source files found. Use list_files to see everything.", nil
	}

	text := renderMap(files)
	if stopped {
		text += fmt.Sprintf("... (stopped after %d files; map a subdirectory to see more)\n", maxMapFiles)
	}
	return text, nil
}

// outlineFile reads a file and collects the lines pattern matches. A file that
// cannot be read or is too large is returned with its path only.
func outlineFile(path string, d fs.DirEntry, pattern *regexp.Regexp) mappedFile {
	file := mappedFile{path: path}
	info, err := d.Info()
	if err != nil || info.Size() > maxMapFileBytes {
		return file
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return file
	}

	lines := splitLines(string(data))
	file.lines = len(lines)
	for i, line := range lines {
		if pattern == nil || len(line) > maxSymbolLine || !pattern.MatchString(line) {
			continue
		}
		symbol := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), "{"))
		if len(symbol) > maxSymbolBytes {
			symbol = strings.ToValidUTF8(symbol[:maxSymbolBytes], "") + "..."
		}
		file.symbols = append(file.symbols, fmt.Sprintf("%d: %s", i+1, symbol))
	}
	return file
}

// renderMap formats the files within maxMapBytes. It shows fewer definitions
// per file until the map fits, down to file names only, which still show the
// shape of the project.
func renderMap(files []mappedFile) string {
	const hint = "; call repo_map with a subdirectory or a file)\n"
	limits := []int{maxMapSymbols, 6, 3, 1, 0}
	if len(files) == 1 {
		limits = []int{math.MaxInt} // outlining one file: show all of it
	}

	var text string
	for _, perFile := range limits {
		text = formatMap(files, perFile)
		if len(text) > maxMapBytes {
			continue
		}
		if perFile < maxMapSymbols {
			return text + "... (some definitions left out to fit" + hint
		}
		return text
	}
	cut := text[:strings.LastIndexByte(text[:maxMapBytes], '\n')+1]
	return cut + "... (map cut to fit, some entries are missing" + hint
}

// formatMap writes each file with at most perFile of its definitions.
func formatMap(files []mappedFile, perFile int) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString(f.path)
		if f.lines > 0 {
			fmt.Fprintf(&b, " (%d lines)", f.lines)
		}
		b.WriteByte('\n')

		shown := min(perFile, len(f.symbols))
		for _, s := range f.symbols[:shown] {
			fmt.Fprintf(&b, "  %s\n", s)
		}
		if hidden := len(f.symbols) - shown; hidden > 0 && shown > 0 {
			fmt.Fprintf(&b, "  +%d more\n", hidden)
		}
	}
	return b.String()
}
