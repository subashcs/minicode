package tools

// The guard judges every shell command before it runs, with one of three
// verdicts:
//
//	deny   never runs (sudo, rm -rf ~, curl | sh, ...)
//	allow  runs silently, but ONLY when proven read-only
//	ask    shows the command and waits for y/n (the default)
//
// The command is parsed into a syntax tree with a real shell parser, so
// quoting, pipes, `&`, `$(...)`, heredocs and the like are understood instead
// of pattern-matched. Anything the guard does not positively recognise falls
// through to ask, never to allow.

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type verdict int

const (
	verdictAllow verdict = iota
	verdictAsk
	verdictDeny
)

// denyRules block a command outright. They are matched against the raw text
// AND against each parsed command with quotes removed, so `"sudo" ls` or
// `rm -rf "~"` are still caught.
var denyRules = []struct {
	re     *regexp.Regexp
	reason string
}{
	{regexp.MustCompile(`\bsudo\b|\bsu\s`), "privilege escalation is not allowed"},
	{regexp.MustCompile(`\brm\s+(-\S+\s+)*(/|~|\$HOME|\*|\.\.?)(\s|/|$)`), "rm on /, ~, $HOME, *, . or .. is not allowed"},
	{regexp.MustCompile(`\b(mkfs\S*|fdisk|diskutil\s+erase\S*)\b`), "disk formatting is not allowed"},
	{regexp.MustCompile(`\bdd\s+[^|;&]*\bof=`), "dd with an output target is not allowed"},
	{regexp.MustCompile(`\b(shutdown|reboot|halt|poweroff)\b`), "power commands are not allowed"},
	{regexp.MustCompile(`\bchmod\s+(-\S*R\S*|--recursive)\b|\bchown\s+(-\S*R\S*|--recursive)\b`), "recursive chmod/chown is not allowed"},
	{regexp.MustCompile(`\b(curl|wget)\b[^|;&]*\|\s*(sudo\s+)?(ba|z)?sh\b`), "piping downloads into a shell is not allowed"},
	{regexp.MustCompile(`:\(\)\s*\{`), "fork bombs are not allowed"},
	{regexp.MustCompile(`\bgit\s+push\b[^|;&]*(--force\b|\s-f\b)`), "force pushes are not allowed"},
	{regexp.MustCompile(`\bgit\s+(reset\s+--hard|clean\s+-\S*f)`), "git reset --hard / git clean -f destroy work"},
}

// safeCommands are read-only programs that never need approval on their own.
var safeCommands = map[string]bool{
	"ls": true, "pwd": true, "cat": true, "head": true, "tail": true,
	"wc": true, "echo": true, "which": true, "whoami": true, "date": true,
	"grep": true, "rg": true, "find": true, "tree": true, "file": true,
	"stat": true, "du": true, "df": true, "uname": true,
}

// safeGit are read-only git subcommands. `branch` and `remote` also create and
// delete things, so they are only safe when every argument is a listing flag.
var safeGit = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "rev-parse": true,
	"branch": true, "remote": true,
}

var gitListOnly = map[string]bool{
	"-a": true, "-r": true, "-v": true, "-vv": true, "--list": true,
	"--show-current": true, "--all": true, "--remotes": true,
}

// unsafeArgPrefixes make an otherwise read-only program write files or run
// other programs: find -delete/-exec/-fprintf, git diff --output=FILE,
// ripgrep --pre=CMD, tree -o FILE, and so on.
var unsafeArgPrefixes = []string{
	"-delete", "-exec", "-ok", "-fprint", "-fls",
	"--output", "--pre", "--hostname-bin", "--ext-diff", "--textconv",
	"-o",
}

// judge decides what to do with a shell command and says why.
func judge(command string) (verdict, string) {
	command = strings.TrimSpace(command)
	if command == "" {
		return verdictDeny, "empty command"
	}

	// 1. Deny rules on the raw text.
	if reason, ok := denied(command); ok {
		return verdictDeny, reason
	}

	// 2. Parse. If we cannot parse it we cannot reason about it, so ask.
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return verdictAsk, "could not parse as a shell command"
	}
	calls, reason := collectCalls(file)

	// 3. Deny rules again, on every parsed command with quotes removed.
	for _, call := range calls {
		if why, ok := denied(strings.Join(call, " ")); ok {
			return verdictDeny, why
		}
	}

	// 4. Allow only when the whole tree is simple and every command is read-only.
	if reason != "" {
		return verdictAsk, reason
	}
	if len(calls) == 0 {
		return verdictAsk, "no command found"
	}
	for _, call := range calls {
		if !isReadOnly(call) {
			return verdictAsk, fmt.Sprintf("%q is not on the read-only list", strings.Join(call, " "))
		}
	}
	return verdictAllow, "read-only"
}

// denied reports whether text matches a deny rule, and which one.
func denied(text string) (reason string, ok bool) {
	for _, rule := range denyRules {
		if rule.re.MatchString(text) {
			return rule.reason, true
		}
	}
	return "", false
}

// collectCalls walks the syntax tree. It returns every simple command as a
// list of literal words, plus the first reason the command is not "simple".
// Only `&&`, `||`, `|` and plain commands are considered simple. Redirects,
// background jobs, variables, `$(...)`, loops, functions, subshells and
// anything else make it not simple. The walk goes on after a reason is
// found so that nested commands are still collected for the deny rules.
func collectCalls(file *syntax.File) (calls [][]string, reason string) {
	note := func(r string) {
		if reason == "" {
			reason = r
		}
	}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case nil:
			return false
		case *syntax.File, *syntax.BinaryCmd, *syntax.Word, *syntax.Lit,
			*syntax.SglQuoted, *syntax.DblQuoted, *syntax.Comment:
			// plain structure, fine
		case *syntax.Stmt:
			if x.Background || x.Coprocess {
				note("runs a background job")
			}
			if len(x.Redirs) > 0 {
				note("uses redirects or heredocs (can write files)")
			}
		case *syntax.CallExpr:
			if len(x.Assigns) > 0 {
				note("sets environment variables")
			}
			words := make([]string, 0, len(x.Args))
			for _, w := range x.Args {
				s, ok := literalWord(w)
				if !ok {
					note("uses variables, substitutions or escapes")
				}
				words = append(words, s)
			}
			calls = append(calls, words)
		default:
			note("uses " + strings.TrimPrefix(fmt.Sprintf("%T", n), "*syntax."))
		}
		return true
	})
	return calls, reason
}

// literalWord returns a word's text with quotes removed, or false when bash
// could turn the word into something else (variables, substitutions, $'..'
// strings, backslash escapes, brace expansion or a glob that matches "..").
func literalWord(w *syntax.Word) (string, bool) {
	var sb strings.Builder
	braces, glob := false, false // seen outside quotes, where bash expands them
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			braces = braces || strings.Contains(p.Value, "{")
			glob = glob || strings.ContainsAny(p.Value, "*?[")
			sb.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return sb.String(), false
			}
			sb.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				lit, ok := q.(*syntax.Lit)
				if !ok {
					return sb.String(), false
				}
				sb.WriteString(lit.Value)
			}
		default:
			return sb.String(), false
		}
	}
	s := sb.String()
	return s, !braces && !(glob && matchesParent(s)) && !strings.Contains(s, `\`)
}

// matchesParent reports whether a glob such as .* or .? could expand to "..".
func matchesParent(word string) bool {
	for _, part := range strings.Split(word, "/") {
		if strings.HasPrefix(part, ".") && strings.ContainsAny(part, "*?[") {
			return true
		}
	}
	return false
}

// isReadOnly reports whether one parsed command is provably read-only and
// stays inside the project.
func isReadOnly(words []string) bool {
	if len(words) == 0 {
		return false
	}
	name, args := words[0], words[1:]

	if name == "git" {
		if len(args) == 0 || !safeGit[args[0]] {
			return false
		}
		sub := args[0]
		args = args[1:]
		if sub == "branch" || sub == "remote" {
			for _, a := range args {
				if !gitListOnly[a] {
					return false
				}
			}
		}
	} else if !safeCommands[name] {
		return false
	}

	for _, a := range args {
		if name == "file" && compilesMagic(a) {
			return false
		}
		for _, bad := range unsafeArgPrefixes {
			if strings.HasPrefix(a, bad) {
				return false
			}
		}
		// Absolute paths, ~, .. and links can reach files outside the project.
		if strings.HasPrefix(a, "/") || strings.HasPrefix(a, "~") || strings.Contains(a, "..") {
			return false
		}
		if strings.HasPrefix(a, "-") {
			// A flag can carry a path, as in --file=/etc/passwd.
			if strings.ContainsAny(a, "/~") {
				return false
			}
			_, a, _ = strings.Cut(a, "=")
		}
		if a != "" && linksOutside(a) {
			return false
		}
	}
	return true
}

// compilesMagic reports whether an argument makes file(1) write a compiled
// magic file: -C, also bundled as in -bC, or --compile and its abbreviations.
func compilesMagic(arg string) bool {
	if strings.HasPrefix(arg, "--") {
		return strings.HasPrefix(arg, "--c")
	}
	return strings.HasPrefix(arg, "-") && strings.Contains(arg, "C")
}

// linksOutside reports whether a word, or anything it matches as a glob, leads
// out of the project through a symlink.
func linksOutside(word string) bool {
	matches, err := filepath.Glob(word)
	if err != nil || len(matches) == 0 {
		matches = []string{word}
	}
	for _, m := range matches {
		if _, outside := outsideProject(m); outside {
			return true
		}
	}
	return false
}
