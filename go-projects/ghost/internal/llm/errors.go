package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// ErrorKind classifies an LLM API failure for structured logging and
// user-facing message selection.
type ErrorKind string

const (
	ErrKindTimeout    ErrorKind = "timeout"
	ErrKindRateLimit  ErrorKind = "rate_limit"
	ErrKindAuth       ErrorKind = "auth"
	ErrKindServer     ErrorKind = "server_error"
	ErrKindBadRequest ErrorKind = "bad_request"
	ErrKindNetwork    ErrorKind = "network"
	ErrKindUnknown    ErrorKind = "unknown"
)

// LLMError is a structured error returned by LLM providers. It carries
// classification metadata for logging and a safe user-facing message that
// never leaks secrets or internal implementation details.
type LLMError struct {
	Provider   string
	Model      string
	Kind       ErrorKind
	StatusCode int    // 0 for transport-level errors
	Message    string // internal technical message, safe for logs (no secrets)
	Cause      error  // original unwrapped error
}

func (e *LLMError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("%s [%s]: %s (HTTP %d)", e.Provider, e.Model, e.Message, e.StatusCode)
	}
	return fmt.Sprintf("%s [%s]: %s", e.Provider, e.Model, e.Message)
}

func (e *LLMError) Unwrap() error { return e.Cause }

// UserMessage returns a short, friendly message suitable for showing to
// end-users in a chat interface. It never contains secrets, URLs, or
// stack traces.
func (e *LLMError) UserMessage() string {
	switch e.Kind {
	case ErrKindTimeout:
		return "I ran into a temporary issue while processing your request. Please try again in a moment."
	case ErrKindRateLimit:
		return "I'm currently at capacity. Please try again in a few minutes."
	case ErrKindAuth, ErrKindServer, ErrKindNetwork:
		return "I encountered a technical issue. The team has been notified."
	case ErrKindBadRequest:
		return "Something went wrong with the request. Please try again or rephrase."
	default:
		return "I encountered an unexpected error. Please try again."
	}
}

// LogAttrs returns structured slog attributes for this error.
func (e *LLMError) LogAttrs() []slog.Attr {
	attrs := []slog.Attr{
		slog.String("provider", e.Provider),
		slog.String("model", e.Model),
		slog.String("error_kind", string(e.Kind)),
		slog.String("error", e.Message),
	}
	if e.StatusCode != 0 {
		attrs = append(attrs, slog.Int("status_code", e.StatusCode))
	}
	return attrs
}

// classifyTransportError determines the ErrorKind for a transport-level
// (pre-response) HTTP client failure.
func classifyTransportError(err error) ErrorKind {
	if err == nil {
		return ErrKindUnknown
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return ErrKindTimeout
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return ErrKindTimeout
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return ErrKindTimeout
		}
		return ErrKindNetwork
	}
	if isConnectionRefused(err) {
		return ErrKindNetwork
	}
	return ErrKindNetwork
}

// classifyStatusCode determines the ErrorKind from an HTTP status code.
func classifyStatusCode(code int) ErrorKind {
	switch {
	case code == 429:
		return ErrKindRateLimit
	case code == 401 || code == 403:
		return ErrKindAuth
	case code >= 400 && code < 500:
		return ErrKindBadRequest
	case code >= 500:
		return ErrKindServer
	default:
		return ErrKindUnknown
	}
}

func isConnectionRefused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "connection refused")
}

// ChatRequestContainsAudio reports whether any message includes inline audio.
func ChatRequestContainsAudio(req *types.ChatRequest) bool {
	for _, m := range req.Messages {
		if len(m.Audio) > 0 {
			return true
		}
	}
	return false
}

// ErrAudioUnsupported is returned when the provider cannot pass inline audio to the model.
func ErrAudioUnsupported(provider, model string) *LLMError {
	return &LLMError{
		Provider: provider,
		Model:    model,
		Kind:     ErrKindBadRequest,
		Message:  "inline audio is not supported for this provider; use Gemini or send transcribed text",
	}
}

// redactURL removes sensitive query parameters (key, token, api_key) from a
// URL string so it can be safely logged.
func redactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "[unparseable-url]"
	}
	q := u.Query()
	for _, param := range []string{"key", "token", "api_key", "apikey"} {
		if q.Has(param) {
			q.Set(param, "REDACTED")
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// newTransportError builds an LLMError for a transport-level failure
// (e.g. timeout, DNS, connection refused).
func newTransportError(provider, model, message string, cause error) *LLMError {
	return &LLMError{
		Provider: provider,
		Model:    model,
		Kind:     classifyTransportError(cause),
		Message:  message,
		Cause:    cause,
	}
}

// newStatusError builds an LLMError for an HTTP non-200 response.
func newStatusError(provider, model string, statusCode int, respBody string) *LLMError {
	msg := fmt.Sprintf("HTTP %d", statusCode)
	if respBody != "" {
		if len(respBody) > 300 {
			respBody = respBody[:300] + "..."
		}
		msg += ": " + respBody
	}
	return &LLMError{
		Provider:   provider,
		Model:      model,
		Kind:       classifyStatusCode(statusCode),
		StatusCode: statusCode,
		Message:    msg,
	}
}
