package tools

import (
	"context"
	"errors"
	"strings"
	"unicode"
)

// Asker puts a question to the user. ok is false when the user gave no answer.
type Asker interface {
	Ask(question string, options []string) (answer string, ok bool)
}

type askUserInput struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

// AskUser returns the tool that lets the model ask instead of guessing. It is
// not part of Builtin because it needs someone who can answer.
func AskUser(asker Asker) Tool {
	return Tool{
		Name: "ask_user",
		Description: "Ask the user one question and wait for the answer. Use it before creating something new when the request does not say what it is for or what goes in it. " +
			"Give 2 to 4 short options. Do not use it for a clear request, or for anything you can learn by reading the project.",
		Parameters: object(map[string]any{
			"question": prop("string", "One short question."),
			"options": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "2 to 4 suggested answers. The user can also type their own.",
			},
		}, "question"),
		Run: handler(func(_ context.Context, in askUserInput) (string, error) {
			if strings.TrimSpace(in.Question) == "" {
				return "", errors.New("question is required")
			}
			answer, ok := asker.Ask(in.Question, in.Options)
			if !ok {
				return "The user gave no answer. Choose a sensible default, say what you assumed, and continue.", nil
			}
			return "The user answered: " + answer, nil
		}),
	}
}

// Printable replaces control characters, so that text from a model cannot move
// the cursor or rewrite what the terminal has already shown.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}
