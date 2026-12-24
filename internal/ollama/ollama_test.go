package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatStreamsTextAndToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if !req.Stream || req.Think || req.Options.NumCtx != 4096 || req.Model != "m" {
			t.Errorf("unexpected request: %+v", req)
		}
		fmt.Fprintln(w, `{"message":{"role":"assistant","content":"hello "}}`)
		fmt.Fprintln(w, `{"message":{"role":"assistant","content":"world","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"a"}}}]}}`)
		fmt.Fprintln(w, `{"done":true}`)
	}))
	defer srv.Close()

	var streamed strings.Builder
	client := &Client{Host: srv.URL, Model: "m", NumCtx: 4096}
	reply, err := client.Chat(context.Background(), Request{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		OnText:   func(s string) { streamed.WriteString(s) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Content != "hello world" || streamed.String() != "hello world" {
		t.Errorf("content = %q, streamed = %q", reply.Content, streamed.String())
	}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Function.Name != "read_file" ||
		string(reply.ToolCalls[0].Function.Arguments) != `{"path":"a"}` {
		t.Errorf("tool calls = %+v", reply.ToolCalls)
	}
}

func TestChatErrors(t *testing.T) {
	tests := []struct {
		name      string
		handler   http.HandlerFunc
		retryable bool
	}{
		{"model not found", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
		}, false},
		{"server error", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}, true},
		{"error in stream", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintln(w, `{"error":"out of memory"}`)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()

			_, err := (&Client{Host: srv.URL, Model: "m"}).Chat(context.Background(), Request{})
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("err = %v, want *APIError", err)
			}
			if Retryable(err) != tt.retryable {
				t.Errorf("Retryable = %v, want %v", Retryable(err), tt.retryable)
			}
		})
	}
}

func TestChatUnreachableIsRetryable(t *testing.T) {
	_, err := (&Client{Host: "http://127.0.0.1:1", Model: "m"}).Chat(context.Background(), Request{})
	if err == nil || !Retryable(err) || !strings.Contains(err.Error(), "ollama serve") {
		t.Fatalf("err = %v", err)
	}
}

func TestChatIdleTimeout(t *testing.T) {
	tests := map[string]string{
		"no reply at all":       "",
		"stalls after starting": `{"message":{"content":"hi"}}` + "\n",
	}
	for name, sent := range tests {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if sent != "" {
					fmt.Fprint(w, sent)
					w.(http.Flusher).Flush()
				}
				<-release
			}))
			defer srv.Close()
			defer close(release)

			client := &Client{Host: srv.URL, Model: "m", IdleTimeout: 50 * time.Millisecond}
			_, err := client.Chat(context.Background(), Request{})
			var timeout *TimeoutError
			if !errors.As(err, &timeout) || Retryable(err) {
				t.Fatalf("err = %v, want a *TimeoutError that is not retried", err)
			}
		})
	}
}

func TestNormalizeHost(t *testing.T) {
	tests := map[string]string{
		"":                     DefaultHost,
		"localhost:11434":      "http://localhost:11434",
		"https://example.com/": "https://example.com",
	}
	for in, want := range tests {
		if got := NormalizeHost(in); got != want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", in, got, want)
		}
	}
}
