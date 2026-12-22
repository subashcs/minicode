package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// confine makes a tool that takes a "path" argument ask before it touches
// anything outside the project.
func confine(approver Approver, t Tool) Tool {
	run := t.Run
	t.Run = func(ctx context.Context, args json.RawMessage) (string, error) {
		var in struct {
			Path string `json:"path"`
		}
		if len(strings.TrimSpace(string(args))) > 0 {
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("decode arguments: %w", err)
			}
		}
		if in.Path != "" {
			target, outside := outsideProject(in.Path)
			action := fmt.Sprintf("%s %s (%s)", t.Name, in.Path, target)
			if outside && !approver.Approve(action, "outside the project directory") {
				return deniedPrefix + in.Path + " is outside the project directory, so it was not accessed. Do not retry or use bash; ask the user how to proceed.", nil
			}
		}
		return run(ctx, args)
	}
	return t
}

// outsideProject reports whether path leads out of the working directory, and
// where it leads. When it cannot tell, it says the path is outside.
func outsideProject(path string) (target string, outside bool) {
	wd, err := os.Getwd()
	if err != nil {
		return "unknown location", true
	}
	root, err := filepath.EvalSymlinks(wd)
	if err != nil {
		return "unknown location", true
	}
	if !filepath.IsAbs(path) {
		// Not filepath.Join, which would apply ".." before following links.
		path = root + string(filepath.Separator) + path
	}
	target, ok := resolve(path)
	if !ok {
		return "a link that cannot be followed", true
	}
	rel, err := filepath.Rel(root, target)
	outside = err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
	return target, outside
}

// resolve returns the location that opening an absolute path would reach. It
// follows symlinks one part at a time, so that ".." after a link applies to the
// link's target, as the operating system does. Parts that do not exist yet are
// kept as they are. ok is false for a link that cannot be followed.
func resolve(path string) (resolved string, ok bool) {
	volume := filepath.VolumeName(path)
	resolved = volume + string(filepath.Separator)
	parts := strings.FieldsFunc(path[len(volume):], func(r rune) bool {
		return r == '/' || r == filepath.Separator
	})
	for _, part := range parts {
		switch part {
		case ".":
		case "..":
			resolved = filepath.Dir(resolved)
		default:
			next := filepath.Join(resolved, part)
			if target, err := filepath.EvalSymlinks(next); err == nil {
				resolved = target
				continue
			}
			if info, err := os.Lstat(next); err == nil && info.Mode()&fs.ModeSymlink != 0 {
				return "", false
			}
			resolved = next
		}
	}
	return resolved, true
}
