package tools

import (
	"testing"
)

func TestBuildCurlCommand_AutoContentType_JSONBody(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"X-API-Key": "secret"},
	}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, `{"key":"val"}`, "")

	if !containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("expected auto Content-Type header for JSON body, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_NoAutoContentType_WhenExplicit(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"Content-Type": "text/plain"},
	}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, `{"key":"val"}`, "")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not override explicit Content-Type, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_NoAutoContentType_NonJSON(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, "plain text body", "")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not add JSON Content-Type for non-JSON body, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_NoAutoContentType_EmptyBody(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "GET", params, "", "")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not add Content-Type for empty body, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_AutoContentType_ArrayBody(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, `[{"a":1}]`, "")

	if !containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("expected auto Content-Type for JSON array body, got:\n%s", cmd)
	}
}

func TestNormalizeHeaderKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{"X-API-Key", "X-API-Key"},
		{"X_API_Key", "X-API-Key"},
		{"Content-Type", "Content-Type"},
		{"Content_Type", "Content-Type"},
		{"Authorization", "Authorization"},
	}
	for _, tc := range tests {
		if got := normalizeHeaderKey(tc.input); got != tc.want {
			t.Errorf("normalizeHeaderKey(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestBuildCurlCommand_HeaderUnderscoreNormalized(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"X_API_Key": "secret"},
	}
	cmd := buildCurlCommand("http://example.com/api", "GET", params, "", "")

	if containsFlag(cmd, "-H", "'X_API_Key: secret'") {
		t.Errorf("underscored header key should be normalized, got:\n%s", cmd)
	}
	if !containsFlag(cmd, "-H", "'X-API-Key: secret'") {
		t.Errorf("expected normalized header key X-API-Key, got:\n%s", cmd)
	}
}

func TestLooksLikeJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  bool
	}{
		{`{"key":"val"}`, true},
		{`[1,2,3]`, true},
		{`  {"spaced":true}`, true},
		{`plain text`, false},
		{``, false},
		{`<html>`, false},
	}
	for _, tc := range tests {
		if got := looksLikeJSON(tc.input); got != tc.want {
			t.Errorf("looksLikeJSON(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestBuildCurlCommand_BodyFile_NoAutoContentType(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, "", "payload.json")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not auto-detect Content-Type for body_file (cannot inspect file), got:\n%s", cmd)
	}
}

// containsFlag checks whether a curl command string contains a -H flag
// followed by the expected quoted value.
func containsFlag(cmd, flag, quotedVal string) bool {
	search := flag + " " + quotedVal
	return len(cmd) > 0 && len(search) > 0 && indexOf(cmd, search) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
