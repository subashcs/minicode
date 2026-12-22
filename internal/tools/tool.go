// Package tools holds the actions the agent can take: reading, listing,
// editing and searching files, running shell commands and searching the web.
//
// Each tool is a Tool value: a name and JSON schema the model sees, plus a Run
// function. A Registry looks tools up by name and checks the model's arguments
// against the schema before running anything.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// deniedPrefix starts every result that reports the user's refusal.
const deniedPrefix = "DENIED by user: "

// Denied reports whether a tool result says the user refused the action.
func Denied(result string) bool { return strings.HasPrefix(result, deniedPrefix) }

// Approver is asked before a tool does something that could change the user's
// machine. It must return true only on an explicit yes.
type Approver interface {
	Approve(action, reason string) bool
}

// Tool is one capability offered to the model.
type Tool struct {
	Name        string
	Description string
	Parameters  map[string]any // JSON schema of the arguments
	Mutates     bool           // true if a successful run can change files
	Run         func(ctx context.Context, args json.RawMessage) (string, error)
}

// Registry finds tools by name. The zero value is an empty registry.
type Registry struct {
	tools []Tool
	index map[string]int
}

// NewRegistry returns a registry holding the given tools.
func NewRegistry(tools ...Tool) *Registry {
	r := &Registry{tools: tools, index: make(map[string]int, len(tools))}
	for i, t := range tools {
		r.index[t.Name] = i
	}
	return r
}

// All returns every tool, in the order they were registered.
func (r *Registry) All() []Tool { return r.tools }

// Mutates reports whether the named tool can change files.
func (r *Registry) Mutates(name string) bool {
	i, ok := r.index[name]
	return ok && r.tools[i].Mutates
}

// Execute checks args against the named tool's schema and runs it. The errors
// it returns say what was wrong and show the correct usage, so they can be
// handed straight back to the model.
func (r *Registry) Execute(ctx context.Context, name string, args json.RawMessage) (string, error) {
	i, ok := r.index[name]
	if !ok {
		return "", fmt.Errorf("unknown tool %q; available tools: %s", name, strings.Join(r.names(), ", "))
	}
	tool := r.tools[i]
	if err := validate(tool, args); err != nil {
		return "", err
	}
	return tool.Run(ctx, args)
}

func (r *Registry) names() []string {
	names := make([]string, len(r.tools))
	for i, t := range r.tools {
		names[i] = t.Name
	}
	return names
}

// handler adapts a function that takes a typed input into a Tool.Run
// function, decoding the JSON arguments into T first.
func handler[T any](fn func(ctx context.Context, in T) (string, error)) func(context.Context, json.RawMessage) (string, error) {
	return func(ctx context.Context, args json.RawMessage) (string, error) {
		var in T
		if len(strings.TrimSpace(string(args))) > 0 {
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("decode arguments: %w", err)
			}
		}
		return fn(ctx, in)
	}
}

// jsonString encodes v as compact JSON.
func jsonString(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// object builds the JSON schema for a tool's arguments.
func object(props map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// prop builds the JSON schema for a single argument.
func prop(typ, description string) map[string]any {
	return map[string]any{"type": typ, "description": description}
}

// validate checks required arguments and basic types against the tool's
// schema.
func validate(t Tool, raw json.RawMessage) error {
	var got map[string]any
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = json.RawMessage("{}")
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		return fmt.Errorf("arguments must be a JSON object. Usage: %s", usage(t))
	}

	props, _ := t.Parameters["properties"].(map[string]any)
	required, _ := t.Parameters["required"].([]string)
	for _, name := range required {
		if v, ok := got[name]; !ok || v == nil {
			return fmt.Errorf("missing required argument %q. Usage: %s", name, usage(t))
		}
	}

	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys) // report the same problem every time
	for _, k := range keys {
		spec, ok := props[k].(map[string]any)
		if !ok || got[k] == nil {
			continue
		}
		typ, _ := spec["type"].(string)
		if !hasType(typ, got[k]) {
			return fmt.Errorf("argument %q must be of type %s. Usage: %s", k, typ, usage(t))
		}
	}
	return nil
}

// hasType reports whether a decoded JSON value matches a JSON schema type.
func hasType(typ string, v any) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "number":
		_, ok := v.(float64)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	}
	return true
}

// usage renders a tool as a one-line signature, such as read_file(path: string).
// Optional arguments are marked with a "?".
func usage(t Tool) string {
	props, _ := t.Parameters["properties"].(map[string]any)
	required, _ := t.Parameters["required"].([]string)
	isRequired := make(map[string]bool, len(required))
	for _, r := range required {
		isRequired[r] = true
	}

	names := make([]string, 0, len(props))
	for n := range props {
		names = append(names, n)
	}
	sort.Strings(names)

	parts := make([]string, 0, len(names))
	for _, n := range names {
		typ := "any"
		if spec, ok := props[n].(map[string]any); ok {
			if s, ok := spec["type"].(string); ok {
				typ = s
			}
		}
		opt := ""
		if !isRequired[n] {
			opt = "?"
		}
		parts = append(parts, n+opt+": "+typ)
	}
	return t.Name + "(" + strings.Join(parts, ", ") + ")"
}

// Truncate shortens s to at most max bytes and says so, so the model knows the
// text it sees is incomplete.
func Truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	head := strings.ToValidUTF8(s[:max], "")
	return head + fmt.Sprintf("\n... (output truncated, showing first %d of %d bytes)", max, len(s))
}
