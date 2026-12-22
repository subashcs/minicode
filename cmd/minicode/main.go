// Minicode is a minimalist coding agent optimized to run with local LLMs.
//
// It talks to an Ollama model and can read, list, search and edit files, run
// shell commands and search the web. Shell commands and file edits are
// guarded: only commands proven read-only run silently, and everything else
// waits for your y/n.
//
// Run it from the directory you want it to work in:
//
//	minicode
//	minicode -model gemma3:4b -verbose
//	minicode -version
//
// To run from a source checkout instead:
//
//	go run ./cmd/minicode
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strconv"

	"github.com/subashcs/minicode/internal/agent"
	"github.com/subashcs/minicode/internal/ollama"
	"github.com/subashcs/minicode/internal/tools"
)

const (
	defaultModel  = "qwen3.5:4b"
	defaultNumCtx = 16384 // Ollama's own default is small and silently drops early messages
)

// version is set at release time with -ldflags "-X main.version=v1.2.3".
// Builds made with `go install` or `go build` fall back to the module version.
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "minicode:", err)
		os.Exit(1)
	}
}

func run() error {
	model := flag.String("model", "", "Ollama model to use (default: $OLLAMA_MODEL or "+defaultModel+")")
	numCtx := flag.Int("num-ctx", 0, "context window to request from Ollama (default: $OLLAMA_NUM_CTX or "+strconv.Itoa(defaultNumCtx)+")")
	verbose := flag.Bool("verbose", false, "log requests and tool calls to stderr")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("minicode", buildVersion())
		return nil
	}

	client := &ollama.Client{
		Host:   ollama.NormalizeHost(os.Getenv("OLLAMA_HOST")),
		Model:  firstNonEmpty(*model, os.Getenv("OLLAMA_MODEL"), defaultModel),
		NumCtx: contextSize(*numCtx),
	}

	term := agent.NewTerminal(os.Stdin, os.Stdout)
	a := &agent.Agent{
		Client: client,
		Tools:  tools.NewRegistry(append(tools.Builtin(term), tools.AskUser(term))...),
		Term:   term,
	}
	if *verbose {
		a.Log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go interruptOnCtrlC(ctx, a)

	warnAboutMissingPrograms()
	fmt.Printf("Minicode using %s (ctrl-c cancels a running request, or quits when idle)\n", client.Model)
	return a.Run(ctx)
}

// interruptOnCtrlC cancels the agent's running turn on ctrl-c, and quits when
// the agent is idle. It returns when ctx is cancelled, which run does on exit.
func interruptOnCtrlC(ctx context.Context, a *agent.Agent) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)

	for {
		select {
		case <-signals:
			if !a.Interrupt() {
				fmt.Println()
				os.Exit(0)
			}
		case <-ctx.Done():
			return
		}
	}
}

// buildVersion returns the release version, or the module version when the
// binary was built with `go install`.
func buildVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

// warnAboutMissingPrograms tells the user up front about programs the tools
// shell out to, instead of letting the model hit the error mid-task.
func warnAboutMissingPrograms() {
	for _, p := range []struct{ name, tool string }{
		{"bash", "the bash tool"},
		{"rg", "code_search (install ripgrep)"},
	} {
		if _, err := exec.LookPath(p.name); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %s not found in PATH; %s will not work\n", p.name, p.tool)
		}
	}
}

// contextSize picks the context window: the flag, then $OLLAMA_NUM_CTX, then
// the default.
func contextSize(flagValue int) int {
	if flagValue > 0 {
		return flagValue
	}
	if n, err := strconv.Atoi(os.Getenv("OLLAMA_NUM_CTX")); err == nil && n > 0 {
		return n
	}
	return defaultNumCtx
}

// firstNonEmpty returns the first argument that is not empty.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
