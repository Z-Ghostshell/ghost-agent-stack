package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"testing"
)

func TestClassifyTransportError_Timeout(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"context.DeadlineExceeded", context.DeadlineExceeded},
		{"wrapped deadline", fmt.Errorf("outer: %w", context.DeadlineExceeded)},
		{"url.Error with timeout", &url.Error{Op: "Post", URL: "https://example.com", Err: &timeoutErr{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyTransportError(tt.err); got != ErrKindTimeout {
				t.Errorf("classifyTransportError(%v) = %q, want %q", tt.err, got, ErrKindTimeout)
			}
		})
	}
}

func TestClassifyTransportError_Network(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"connection refused", errors.New("dial tcp 127.0.0.1:8080: connection refused")},
		{"net.OpError", &net.OpError{Op: "dial", Err: errors.New("no route to host")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyTransportError(tt.err); got != ErrKindNetwork {
				t.Errorf("classifyTransportError(%v) = %q, want %q", tt.err, got, ErrKindNetwork)
			}
		})
	}
}

func TestClassifyTransportError_Nil(t *testing.T) {
	if got := classifyTransportError(nil); got != ErrKindUnknown {
		t.Errorf("classifyTransportError(nil) = %q, want %q", got, ErrKindUnknown)
	}
}

func TestClassifyStatusCode(t *testing.T) {
	tests := []struct {
		code int
		want ErrorKind
	}{
		{429, ErrKindRateLimit},
		{401, ErrKindAuth},
		{403, ErrKindAuth},
		{400, ErrKindBadRequest},
		{404, ErrKindBadRequest},
		{422, ErrKindBadRequest},
		{500, ErrKindServer},
		{502, ErrKindServer},
		{503, ErrKindServer},
		{200, ErrKindUnknown},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("status_%d", tt.code), func(t *testing.T) {
			if got := classifyStatusCode(tt.code); got != tt.want {
				t.Errorf("classifyStatusCode(%d) = %q, want %q", tt.code, got, tt.want)
			}
		})
	}
}

func TestLLMError_UserMessage(t *testing.T) {
	tests := []struct {
		kind ErrorKind
		want string
	}{
		{ErrKindTimeout, "I ran into a temporary issue while processing your request. Please try again in a moment."},
		{ErrKindRateLimit, "I'm currently at capacity. Please try again in a few minutes."},
		{ErrKindAuth, "I encountered a technical issue. The team has been notified."},
		{ErrKindServer, "I encountered a technical issue. The team has been notified."},
		{ErrKindNetwork, "I encountered a technical issue. The team has been notified."},
		{ErrKindBadRequest, "Something went wrong with the request. Please try again or rephrase."},
		{ErrKindUnknown, "I encountered an unexpected error. Please try again."},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			e := &LLMError{Kind: tt.kind}
			if got := e.UserMessage(); got != tt.want {
				t.Errorf("UserMessage() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLLMError_Error(t *testing.T) {
	e := &LLMError{
		Provider:   "gemini",
		Model:      "gemini-3-flash",
		Kind:       ErrKindTimeout,
		Message:    "request failed after 120s",
		StatusCode: 0,
	}
	got := e.Error()
	want := "gemini [gemini-3-flash]: request failed after 120s"
	if got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	e.StatusCode = 429
	got = e.Error()
	want = "gemini [gemini-3-flash]: request failed after 120s (HTTP 429)"
	if got != want {
		t.Errorf("Error() with status = %q, want %q", got, want)
	}
}

func TestLLMError_Unwrap(t *testing.T) {
	cause := errors.New("underlying")
	e := &LLMError{Cause: cause}
	if !errors.Is(e, cause) {
		t.Error("errors.Is should find the cause via Unwrap")
	}
}

func TestRedactURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{
			"gemini key param",
			"https://generativelanguage.googleapis.com/v1beta/models/gemini-3-flash:generateContent?key=AIzaSyABCDEF",
			"https://generativelanguage.googleapis.com/v1beta/models/gemini-3-flash:generateContent?key=REDACTED",
		},
		{
			"multiple sensitive params",
			"https://example.com/api?key=secret&token=abc&other=keep",
			"https://example.com/api?key=REDACTED&other=keep&token=REDACTED",
		},
		{
			"no sensitive params",
			"https://api.openai.com/v1/chat/completions",
			"https://api.openai.com/v1/chat/completions",
		},
		{
			"unparseable",
			"://bad-url",
			"[unparseable-url]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactURL(tt.url); got != tt.want {
				t.Errorf("redactURL(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestNewTransportError(t *testing.T) {
	cause := context.DeadlineExceeded
	e := newTransportError("gemini", "gemini-3-flash", "request failed after 120s", cause)
	if e.Provider != "gemini" || e.Model != "gemini-3-flash" {
		t.Error("wrong provider/model")
	}
	if e.Kind != ErrKindTimeout {
		t.Errorf("Kind = %q, want %q", e.Kind, ErrKindTimeout)
	}
	if e.StatusCode != 0 {
		t.Errorf("StatusCode = %d, want 0", e.StatusCode)
	}
	if !errors.Is(e, cause) {
		t.Error("should unwrap to cause")
	}
}

func TestNewStatusError(t *testing.T) {
	e := newStatusError("openai", "gpt-4", 429, `{"error":"rate limited"}`)
	if e.Kind != ErrKindRateLimit {
		t.Errorf("Kind = %q, want %q", e.Kind, ErrKindRateLimit)
	}
	if e.StatusCode != 429 {
		t.Errorf("StatusCode = %d, want 429", e.StatusCode)
	}
}

func TestNewStatusError_TruncatesBody(t *testing.T) {
	longBody := make([]byte, 500)
	for i := range longBody {
		longBody[i] = 'x'
	}
	e := newStatusError("anthropic", "claude-4", 500, string(longBody))
	if len(e.Message) > 320 {
		t.Errorf("Message too long: %d chars, expected truncation", len(e.Message))
	}
}

func TestLLMError_LogAttrs(t *testing.T) {
	e := &LLMError{
		Provider:   "gemini",
		Model:      "gemini-3-flash",
		Kind:       ErrKindTimeout,
		StatusCode: 0,
		Message:    "request failed",
	}
	attrs := e.LogAttrs()
	if len(attrs) != 4 {
		t.Errorf("expected 4 attrs without status_code, got %d", len(attrs))
	}

	e.StatusCode = 500
	attrs = e.LogAttrs()
	if len(attrs) != 5 {
		t.Errorf("expected 5 attrs with status_code, got %d", len(attrs))
	}
}

// timeoutErr implements net.Error with Timeout() = true for testing.
type timeoutErr struct{}

func (e *timeoutErr) Error() string   { return "i/o timeout" }
func (e *timeoutErr) Timeout() bool   { return true }
func (e *timeoutErr) Temporary() bool { return true }
