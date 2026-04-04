package tools_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost/internal/tools"
)

func mockGeminiGroundingServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(handler)
}

func newTestGoogleSearchTool(apiBase string) *tools.GoogleSearchTool {
	t := tools.NewGoogleSearchTool()
	t.SetAPIBase(apiBase)
	t.SetAPIKey("test-key")
	return t
}

func TestGoogleSearchTool_Name(t *testing.T) {
	t.Parallel()
	tool := tools.NewGoogleSearchTool()
	if tool.Name() != "tool.google_search" {
		t.Errorf("expected name 'tool.google_search', got %q", tool.Name())
	}
}

func TestGoogleSearchTool_ActionCost(t *testing.T) {
	t.Parallel()
	tool := tools.NewGoogleSearchTool()
	if tool.ActionCost() != 5 {
		t.Errorf("expected action cost 5, got %d", tool.ActionCost())
	}
}

func TestGoogleSearchTool_Spec(t *testing.T) {
	t.Parallel()
	spec := tools.NewGoogleSearchTool().Spec()
	if spec.Name != "tool.google_search" {
		t.Errorf("spec name = %q", spec.Name)
	}
	props, ok := spec.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatal("expected properties in parameters")
	}
	if _, ok := props["query"]; !ok {
		t.Error("missing 'query' in properties")
	}
	required, ok := spec.Parameters["required"].([]string)
	if !ok {
		t.Fatal("expected required in parameters")
	}
	if len(required) != 1 || required[0] != "query" {
		t.Errorf("expected required=[query], got %v", required)
	}
}

func TestGoogleSearchTool_MissingQuery(t *testing.T) {
	t.Parallel()
	tool := tools.NewGoogleSearchTool()
	_, err := tool.Execute(context.Background(), map[string]any{})
	if err == nil {
		t.Fatal("expected error for missing query")
	}
	if !strings.Contains(err.Error(), "'query' parameter required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestGoogleSearchTool_EmptyQuery(t *testing.T) {
	t.Parallel()
	tool := tools.NewGoogleSearchTool()
	_, err := tool.Execute(context.Background(), map[string]any{"query": ""})
	if err == nil {
		t.Fatal("expected error for empty query")
	}
}

func TestGoogleSearchTool_SuccessWithGrounding(t *testing.T) {
	t.Parallel()

	resp := map[string]any{
		"candidates": []map[string]any{
			{
				"content": map[string]any{
					"parts": []map[string]any{
						{"text": "Spain won Euro 2024, defeating England 2-1 in the final."},
					},
					"role": "model",
				},
				"groundingMetadata": map[string]any{
					"webSearchQueries": []string{"Euro 2024 winner"},
					"groundingChunks": []map[string]any{
						{"web": map[string]any{"uri": "https://example.com/euro2024", "title": "Euro 2024 Results"}},
						{"web": map[string]any{"uri": "https://example.com/spain", "title": "Spain Football"}},
					},
				},
			},
		},
	}

	server := mockGeminiGroundingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("expected Content-Type application/json, got %s", ct)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("failed to decode request body: %v", err)
		}
		toolsList, ok := body["tools"].([]any)
		if !ok || len(toolsList) == 0 {
			t.Error("expected tools array with google_search")
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	defer server.Close()

	tool := newTestGoogleSearchTool(server.URL)
	result, err := tool.Execute(context.Background(), map[string]any{"query": "Who won Euro 2024?"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("expected exit code 0, got %d: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Spain won Euro 2024") {
		t.Errorf("expected answer text in output, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Sources:") {
		t.Errorf("expected Sources section in output, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "[1] Euro 2024 Results") {
		t.Errorf("expected citation [1] in output, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "[2] Spain Football") {
		t.Errorf("expected citation [2] in output, got: %s", result.Output)
	}
}

func TestGoogleSearchTool_SuccessNoGrounding(t *testing.T) {
	t.Parallel()

	resp := map[string]any{
		"candidates": []map[string]any{
			{
				"content": map[string]any{
					"parts": []map[string]any{
						{"text": "The answer is 42."},
					},
					"role": "model",
				},
			},
		},
	}

	server := mockGeminiGroundingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	defer server.Close()

	tool := newTestGoogleSearchTool(server.URL)
	result, err := tool.Execute(context.Background(), map[string]any{"query": "What is the meaning of life?"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("expected exit code 0, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "The answer is 42.") {
		t.Errorf("expected answer text, got: %s", result.Output)
	}
	if strings.Contains(result.Output, "Sources:") {
		t.Errorf("expected no Sources section when no grounding metadata, got: %s", result.Output)
	}
}

func TestGoogleSearchTool_APIError(t *testing.T) {
	t.Parallel()

	server := mockGeminiGroundingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":500,"message":"internal error"}}`))
	})
	defer server.Close()

	tool := newTestGoogleSearchTool(server.URL)
	result, err := tool.Execute(context.Background(), map[string]any{"query": "test"})
	if err != nil {
		t.Fatalf("unexpected hard error: %v", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected exit code 1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "API error") {
		t.Errorf("expected API error message, got: %s", result.Output)
	}
}

func TestGoogleSearchTool_EmptyCandidates(t *testing.T) {
	t.Parallel()

	server := mockGeminiGroundingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []any{}})
	})
	defer server.Close()

	tool := newTestGoogleSearchTool(server.URL)
	result, err := tool.Execute(context.Background(), map[string]any{"query": "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("expected exit code 0, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "No results") {
		t.Errorf("expected 'No results' message, got: %s", result.Output)
	}
}

func TestGoogleSearchTool_Integration(t *testing.T) {
	apiKey := os.Getenv("GOOGLE_API_KEY")
	if apiKey == "" {
		t.Skip("GOOGLE_API_KEY not set, skipping integration test")
	}

	tool := tools.NewGoogleSearchTool()
	result, err := tool.Execute(context.Background(), map[string]any{"query": "What is the capital of France?"})
	if err != nil {
		t.Fatalf("integration test error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("expected exit code 0, got %d: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(strings.ToLower(result.Output), "paris") {
		t.Errorf("expected 'paris' in output, got: %s", result.Output)
	}
}
