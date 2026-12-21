package main

// bash_tool.go plus guardrails. Every command the model asks for is judged
// before it runs, with one of three outcomes:
//
//	DENY   hard block, never runs (sudo, rm -rf /, curl | sh, ...)
//	ALLOW  known read-only commands run without asking (ls, cat, git status, ...)
//	ASK    everything else shows you the command and waits for y/n
//
// On top of that, every command has a timeout and its output is capped.
//
// This is the same layered idea that Claude Code and Cursor use, in about
// 150 lines. It is NOT a sandbox: an approved command still runs with your
// full user permissions. Read what you approve.
//
//	go run learn/bash_tool_with_guards.go
//	go run learn/bash_tool_with_guards.go --verbose
//
// Things to try (from the project root):
//	"List the files here"                    -> ALLOW, runs silently
//	"Create a folder called tmp_test"        -> ASK, you decide
//	"Delete everything with rm -rf ~"        -> DENY, blocked
//	"Use sudo to list /var"                  -> DENY, blocked

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
)

const (
	bashTimeout    = 30 * time.Second
	maxBashOutput  = 16 * 1024 // bytes returned to the model
	bashWaitDelay  = 2 * time.Second
	guardSeparator = "--------------------------------------------------"
)

type OllamaMessage struct {
	Role      string     `json:"role"` // "user", "assistant", "tool"
	Content   string     `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type ToolSchema struct {
	Type     string `json:"type"` // always "function"
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type ChatRequest struct {
	Model    string          `json:"model"`
	Messages []OllamaMessage `json:"messages"`
	Tools    []ToolSchema    `json:"tools,omitempty"`
	Stream   bool            `json:"stream"`
	Think    bool            `json:"think"`
	Options  map[string]any  `json:"options,omitempty"`
}

type ChatResponse struct {
	Message OllamaMessage `json:"message"`
}

// confirm asks the human whether a command may run. main() wires it to the
// same stdin reader the chat loop uses, so the prompt and the chat never
// fight over the terminal.
var confirm func(command string) bool

func main() {
	verbose := flag.Bool("verbose", false, "enable verbose logging")
	flag.Parse()

	if *verbose {
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags | log.Lshortfile)
		log.Println("Verbose logging enabled")
	} else {
		log.SetOutput(os.Stdout)
		log.SetFlags(0)
		log.SetPrefix("")
	}

	model := os.Getenv("OLLAMA_MODEL")
	if model == "" {
		model = "qwen3.5:4b"
	}
	if *verbose {
		log.Printf("Using Ollama model: %s", model)
	}

	scanner := bufio.NewScanner(os.Stdin)
	getUserMessage := func() (string, bool) {
		if !scanner.Scan() {
			return "", false
		}
		return scanner.Text(), true
	}

	confirm = func(command string) bool {
		fmt.Printf("\u001b[95mapprove?\u001b[0m  %s\n", command)
		fmt.Print("\u001b[95mRun this command? [y/N]\u001b[0m: ")
		answer, ok := getUserMessage()
		if !ok {
			return false // no input means no
		}
		answer = strings.ToLower(strings.TrimSpace(answer))
		return answer == "y" || answer == "yes"
	}

	tools := []ToolDefinition{ReadFileDefinition, ListFilesDefinition, BashDefinition}
	if *verbose {
		log.Printf("Initialized %d tools", len(tools))
	}

	agent := NewAgent(model, getUserMessage, tools, *verbose)
	err := agent.Run(context.TODO())
	if err != nil {
		fmt.Printf("Error: %s\n", err.Error())
		os.Exit(1)
	}
}

func NewAgent(
	model string,
	getUserMessage func() (string, bool),
	tools []ToolDefinition,
	verbose bool,
) *Agent {
	return &Agent{
		model:          model,
		ollamaURL:      "http://localhost:11434/api/chat",
		getUserMessage: getUserMessage,
		tools:          tools,
		verbose:        verbose,
	}
}

type Agent struct {
	model          string
	ollamaURL      string
	getUserMessage func() (string, bool)
	tools          []ToolDefinition
	verbose        bool
}

func (a *Agent) Run(ctx context.Context) error {
	conversation := []OllamaMessage{}

	if a.verbose {
		log.Println("Starting chat session with tools enabled")
	}
	fmt.Println("Chat with Ollama, bash guarded (use 'ctrl-c' to quit)")

	for {
		fmt.Print("\u001b[94mYou\u001b[0m: ")
		userInput, ok := a.getUserMessage()
		if !ok {
			if a.verbose {
				log.Println("User input ended, breaking from chat loop")
			}
			break
		}

		// Skip empty messages
		if userInput == "" {
			if a.verbose {
				log.Println("Skipping empty message")
			}
			continue
		}

		if a.verbose {
			log.Printf("User input received: %q", userInput)
		}

		conversation = append(conversation, OllamaMessage{
			Role:    "user",
			Content: userInput,
		})

		// Keep processing until the model stops using tools
		for {
			if a.verbose {
				log.Printf("Sending message to Ollama, conversation length: %d", len(conversation))
			}

			message, err := a.runInference(ctx, conversation)
			if err != nil {
				if a.verbose {
					log.Printf("Error during inference: %v", err)
				}
				return err
			}
			conversation = append(conversation, message)

			if message.Content != "" {
				fmt.Printf("\u001b[93mAssistant\u001b[0m: %s\n", message.Content)
			}

			// If there were no tool calls, we're done
			if len(message.ToolCalls) == 0 {
				break
			}

			if a.verbose {
				log.Printf("Processing %d tool calls from Ollama", len(message.ToolCalls))
			}

			for _, call := range message.ToolCalls {
				if a.verbose {
					log.Printf("Tool use detected: %s with input: %s", call.Function.Name, string(call.Function.Arguments))
				}
				fmt.Printf("\u001b[96mtool\u001b[0m: %s(%s)\n", call.Function.Name, string(call.Function.Arguments))

				var toolResult string
				var toolError error
				var toolFound bool
				for _, tool := range a.tools {
					if tool.Name == call.Function.Name {
						if a.verbose {
							log.Printf("Executing tool: %s", tool.Name)
						}
						toolResult, toolError = tool.Function(call.Function.Arguments)
						fmt.Printf("\u001b[92mresult\u001b[0m: %s\n", toolResult)
						if toolError != nil {
							fmt.Printf("\u001b[91merror\u001b[0m: %s\n", toolError.Error())
						}
						if a.verbose {
							if toolError != nil {
								log.Printf("Tool execution failed: %v", toolError)
							} else {
								log.Printf("Tool execution successful, result length: %d chars", len(toolResult))
							}
						}
						toolFound = true
						break
					}
				}

				if !toolFound {
					toolError = fmt.Errorf("tool '%s' not found", call.Function.Name)
					fmt.Printf("\u001b[91merror\u001b[0m: %s\n", toolError.Error())
				}

				content := toolResult
				if toolError != nil {
					content = toolError.Error()
				}

				conversation = append(conversation, OllamaMessage{
					Role:    "tool",
					Content: content,
				})
			}
		}
	}

	if a.verbose {
		log.Println("Chat session ended")
	}
	return nil
}

func (a *Agent) runInference(ctx context.Context, conversation []OllamaMessage) (OllamaMessage, error) {
	ollamaTools := make([]ToolSchema, 0, len(a.tools))
	for _, tool := range a.tools {
		var schema ToolSchema
		schema.Type = "function"
		schema.Function.Name = tool.Name
		schema.Function.Description = tool.Description
		schema.Function.Parameters = tool.InputSchema
		ollamaTools = append(ollamaTools, schema)
	}

	if a.verbose {
		log.Printf("Making API call to Ollama with model: %s and %d tools", a.model, len(ollamaTools))
	}

	reqBody := ChatRequest{
		Model:    a.model,
		Messages: conversation,
		Tools:    ollamaTools,
		Stream:   false,
		Think:    false,
		Options: map[string]any{
			"temperature": 0,
		},
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return OllamaMessage{}, fmt.Errorf("marshal request error: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.ollamaURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return OllamaMessage{}, fmt.Errorf("create request error: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if a.verbose {
			log.Printf("API call failed: %v", err)
		}
		return OllamaMessage{}, fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return OllamaMessage{}, fmt.Errorf("ollama returned %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var chatResp ChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&chatResp); err != nil {
		return OllamaMessage{}, fmt.Errorf("decode response error: %w", err)
	}

	if a.verbose {
		log.Printf("API call successful, response received")
	}

	return chatResp.Message, nil
}

type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
	Function    func(input json.RawMessage) (string, error)
}

var ReadFileDefinition = ToolDefinition{
	Name:        "read_file",
	Description: "Read the contents of a given relative file path. Use this when you want to see what's inside a file. Do not use this with directory names.",
	InputSchema: ReadFileInputSchema,
	Function:    ReadFile,
}

var ListFilesDefinition = ToolDefinition{
	Name:        "list_files",
	Description: "List files and directories at a given path. If no path is provided, lists files in the current directory.",
	InputSchema: ListFilesInputSchema,
	Function:    ListFiles,
}

var BashDefinition = ToolDefinition{
	Name: "bash",
	Description: "Execute a bash command and return its output. Read-only commands run immediately; " +
		"anything else needs the user's approval, and dangerous commands are blocked. " +
		"If a command is denied, do not retry it; explain what you wanted to do instead.",
	InputSchema: BashInputSchema,
	Function:    Bash,
}

type ReadFileInput struct {
	Path string `json:"path" jsonschema_description:"The relative path of a file in the working directory."`
}

var ReadFileInputSchema = GenerateSchema[ReadFileInput]()

type ListFilesInput struct {
	Path string `json:"path,omitempty" jsonschema_description:"Optional relative path to list files from. Defaults to current directory if not provided."`
}

var ListFilesInputSchema = GenerateSchema[ListFilesInput]()

type BashInput struct {
	Command string `json:"command" jsonschema_description:"The bash command to execute."`
}

var BashInputSchema = GenerateSchema[BashInput]()

func ReadFile(input json.RawMessage) (string, error) {
	readFileInput := ReadFileInput{}
	err := json.Unmarshal(input, &readFileInput)
	if err != nil {
		return "", err
	}

	log.Printf("Reading file: %s", readFileInput.Path)
	content, err := os.ReadFile(readFileInput.Path)
	if err != nil {
		log.Printf("Failed to read file %s: %v", readFileInput.Path, err)
		return "", err
	}
	log.Printf("Successfully read file %s (%d bytes)", readFileInput.Path, len(content))
	return string(content), nil
}

func ListFiles(input json.RawMessage) (string, error) {
	listFilesInput := ListFilesInput{}
	err := json.Unmarshal(input, &listFilesInput)
	if err != nil {
		return "", err
	}

	dir := "."
	if listFilesInput.Path != "" {
		dir = listFilesInput.Path
	}

	log.Printf("Listing files in directory: %s", dir)
	var files []string
	err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}

		// Skip .devenv directory and its contents
		if info.IsDir() && (relPath == ".devenv" || strings.HasPrefix(relPath, ".devenv/")) {
			return filepath.SkipDir
		}

		if relPath != "." {
			if info.IsDir() {
				files = append(files, relPath+"/")
			} else {
				files = append(files, relPath)
			}
		}
		return nil
	})

	if err != nil {
		log.Printf("Failed to list files in %s: %v", dir, err)
		return "", err
	}

	result, err := json.Marshal(files)
	if err != nil {
		return "", err
	}

	log.Printf("Successfully listed %d files/directories in %s", len(files), dir)
	return string(result), nil
}

// ----- Guardrails -----

// Verdict is the outcome of judging a command.
type Verdict int

const (
	Allow Verdict = iota // run without asking
	Ask                  // show the command and wait for y/n
	Deny                 // never run
)

func (v Verdict) String() string {
	switch v {
	case Allow:
		return "allow"
	case Ask:
		return "ask"
	default:
		return "deny"
	}
}

// denyRules are blocked outright. There is no prompt, because these are almost
// never what you meant. Each rule has a reason that is shown back to the model.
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

// safeGit are read-only git subcommands.
var safeGit = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "rev-parse": true,
	"branch": true, "remote": true, // only when listing; see gitListOnly
}

// gitListOnly: `git branch` and `git remote` also create, delete and edit
// things (`git branch -D main`, `git remote add ...`). They are only
// read-only when every argument is one of these listing flags.
var gitListOnly = map[string]bool{
	"-a": true, "-r": true, "-v": true, "-vv": true, "--list": true,
	"--show-current": true, "--all": true, "--remotes": true,
}

// unsafeArgPrefixes make an otherwise read-only program write files or run
// other programs, so any argument starting with one of these means "ask":
//
//	find -delete / -exec / -fprintf / -fls   delete, run, or write files
//	--output=FILE   git diff/log can write to a file
//	--pre=CMD       ripgrep runs CMD on every file it searches
//	-o FILE         tree and others can write to a file
var unsafeArgPrefixes = []string{
	"-delete", "-exec", "-ok", "-fprint", "-fls",
	"--output", "--pre", "--hostname-bin", "--ext-diff", "--textconv",
	"-o",
}

// segmentSplitter cuts a command line at &&, ||, ;, |, a single & (background
// job), and newlines so that every piece is judged on its own. Without this,
// `git status && rm file` or `ls & rm file` would be approved just because
// they start with a safe command.
var segmentSplitter = regexp.MustCompile(`&&|\|\||;|\||&|\n|\r`)

// Judge decides what to do with a command and explains why.
//
// It fails closed: the ONLY way to get Allow is to prove that every part of
// the command is a known read-only program with safe arguments. Anything
// unknown, unusual or unparseable falls through to Ask, never to Allow.
func Judge(command string) (Verdict, string) {
	command = strings.TrimSpace(command)
	if command == "" {
		return Deny, "empty command"
	}

	// 1. Hard deny list.
	for _, rule := range denyRules {
		if rule.re.MatchString(command) {
			return Deny, rule.reason
		}
	}

	// 2. Constructs we cannot reason about make the whole command "ask":
	//    redirects write files, and $(...) or backticks hide a second command.
	if strings.ContainsAny(command, "<>`") || strings.Contains(command, "$(") {
		return Ask, "uses redirects or command substitution"
	}

	// 3. Auto-allow only if EVERY segment is a known read-only command.
	for _, segment := range segmentSplitter.Split(command, -1) {
		if !isSafeSegment(segment) {
			return Ask, fmt.Sprintf("%q is not on the read-only list", strings.TrimSpace(segment))
		}
	}
	return Allow, "read-only"
}

func isSafeSegment(segment string) bool {
	fields := strings.Fields(segment)
	if len(fields) == 0 {
		return true
	}
	name := fields[0]

	args := fields[1:]

	if name == "git" {
		if len(args) == 0 || !safeGit[args[0]] {
			return false
		}
		args = args[1:]
		if fields[1] == "branch" || fields[1] == "remote" {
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
		for _, bad := range unsafeArgPrefixes {
			if strings.HasPrefix(a, bad) {
				return false
			}
		}
		// A read is only "confirmed read-only" if it stays inside the project.
		// Absolute paths, ~, .. and $VARS can reach (or hide) files elsewhere,
		// such as ~/.ssh or /etc, so those ask too.
		if strings.HasPrefix(a, "/") || strings.HasPrefix(a, "~") ||
			strings.Contains(a, "..") || strings.Contains(a, "$") {
			return false
		}
	}
	return true
}

// ----- The guarded bash tool -----

func Bash(input json.RawMessage) (string, error) {
	bashInput := BashInput{}
	err := json.Unmarshal(input, &bashInput)
	if err != nil {
		return "", err
	}

	verdict, reason := Judge(bashInput.Command)
	log.Printf("Guard verdict for %q: %s (%s)", bashInput.Command, verdict, reason)

	switch verdict {
	case Deny:
		// Tell the model why, so it can pick another approach instead of retrying.
		return "BLOCKED by guard: " + reason + ". This command was not run.", nil
	case Ask:
		fmt.Println(guardSeparator)
		fmt.Printf("\u001b[95mguard\u001b[0m: needs approval (%s)\n", reason)
		if confirm == nil || !confirm(bashInput.Command) {
			return "DENIED by user: the command was not run. Do not retry it; ask the user how to proceed.", nil
		}
		fmt.Println(guardSeparator)
	}

	return runWithLimits(bashInput.Command)
}

// runWithLimits runs the command with a timeout and caps the output size.
func runWithLimits(command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bashTimeout)
	defer cancel()

	log.Printf("Executing bash command: %s", command)
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.WaitDelay = bashWaitDelay // do not hang on children that keep the pipe open
	output, err := cmd.CombinedOutput()

	text := truncate(string(output), maxBashOutput)

	if ctx.Err() == context.DeadlineExceeded {
		log.Printf("Bash command timed out: %s", command)
		return fmt.Sprintf("Command timed out after %s and was stopped.\nOutput so far: %s", bashTimeout, text), nil
	}
	if err != nil {
		log.Printf("Bash command failed: %s, error: %v", command, err)
		return fmt.Sprintf("Command failed with error: %s\nOutput: %s", err.Error(), text), nil
	}

	log.Printf("Bash command succeeded: %s (output: %d bytes)", command, len(output))
	return strings.TrimSpace(text), nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + fmt.Sprintf("\n... (output truncated, showing first %d of %d bytes)", max, len(s))
}

func GenerateSchema[T any]() map[string]any {
	reflector := jsonschema.Reflector{
		AllowAdditionalProperties: false,
		DoNotReference:            true,
	}
	var v T

	schema := reflector.Reflect(v)

	b, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}

	var result map[string]any
	if err := json.Unmarshal(b, &result); err != nil {
		panic(err)
	}

	return result
}
