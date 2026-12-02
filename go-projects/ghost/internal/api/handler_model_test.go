package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestGetAgentModel_Success(t *testing.T) {
	t.Parallel()
	cp, baseURL := setupTestServer(t)

	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:        "model-test",
		Name:      "model-test",
		Archetype: "test-agent",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	resp, err := http.Get(baseURL + "/api/agents/model-test/model")
	if err != nil {
		t.Fatalf("GET model: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body["is_override"] != false {
		t.Errorf("is_override = %v, want false", body["is_override"])
	}
	if body["provider"] == "" {
		t.Error("provider should not be empty")
	}
}

func TestGetAgentModel_NotFound(t *testing.T) {
	t.Parallel()
	_, baseURL := setupTestServer(t)

	resp, err := http.Get(baseURL + "/api/agents/nonexistent/model")
	if err != nil {
		t.Fatalf("GET model: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestPatchAgentModel_Success(t *testing.T) {
	t.Parallel()
	cp, baseURL := setupTestServer(t)

	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:        "patch-model-test",
		Name:      "patch-model-test",
		Archetype: "test-agent",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	// Patch the model (keep provider as gemini since that's the only one registered)
	payload := `{"model": "gemini-3.1-pro-preview"}`
	req, _ := http.NewRequest(http.MethodPatch, baseURL+"/api/agents/patch-model-test/model", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH model: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body["is_override"] != true {
		t.Errorf("is_override = %v, want true", body["is_override"])
	}
	if body["model"] != "gemini-3.1-pro-preview" {
		t.Errorf("model = %v, want gemini-3.1-pro-preview", body["model"])
	}
}

func TestPatchAgentModel_EmptyBody(t *testing.T) {
	t.Parallel()
	cp, baseURL := setupTestServer(t)

	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:        "empty-patch-test",
		Name:      "empty-patch-test",
		Archetype: "test-agent",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	payload := `{}`
	req, _ := http.NewRequest(http.MethodPatch, baseURL+"/api/agents/empty-patch-test/model", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH model: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestResetAgentModel_Success(t *testing.T) {
	t.Parallel()
	cp, baseURL := setupTestServer(t)

	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:        "reset-model-test",
		Name:      "reset-model-test",
		Archetype: "test-agent",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	// First apply an override
	patchPayload := `{"model": "gemini-3.1-pro-preview"}`
	patchReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/api/agents/reset-model-test/model", strings.NewReader(patchPayload))
	patchReq.Header.Set("Content-Type", "application/json")
	patchResp, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatalf("PATCH model: %v", err)
	}
	_ = patchResp.Body.Close()

	// Now reset
	delReq, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/agents/reset-model-test/model", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE model: %v", err)
	}
	defer func() { _ = delResp.Body.Close() }()

	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", delResp.StatusCode)
	}

	var body map[string]any
	if err := json.NewDecoder(delResp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body["is_override"] != false {
		t.Errorf("is_override = %v, want false after reset", body["is_override"])
	}
}

func TestGlobalModel_RoundTrip(t *testing.T) {
	t.Parallel()
	_, baseURL := setupTestServer(t)

	get := func() map[string]any {
		t.Helper()
		resp, err := http.Get(baseURL + "/api/model/global")
		if err != nil {
			t.Fatalf("GET global: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET global status = %d", resp.StatusCode)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return body
	}

	b0 := get()
	if b0["has_global_override"] != false {
		t.Errorf("initial has_global_override = %v, want false", b0["has_global_override"])
	}

	payload := `{"model": "gemini-3.1-pro-preview"}`
	req, _ := http.NewRequest(http.MethodPatch, baseURL+"/api/model/global", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	patchResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH global: %v", err)
	}
	_ = patchResp.Body.Close()
	if patchResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH global status = %d", patchResp.StatusCode)
	}

	b1 := get()
	if b1["has_global_override"] != true {
		t.Errorf("after patch has_global_override = %v, want true", b1["has_global_override"])
	}
	if b1["model"] != "gemini-3.1-pro-preview" {
		t.Errorf("model = %v, want gemini-3.1-pro-preview", b1["model"])
	}

	delReq, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/model/global", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE global: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE global status = %d", delResp.StatusCode)
	}

	b2 := get()
	if b2["has_global_override"] != false {
		t.Errorf("after delete has_global_override = %v, want false", b2["has_global_override"])
	}
}

func TestPatchAgentModel_InvalidProvider(t *testing.T) {
	t.Parallel()
	cp, baseURL := setupTestServer(t)

	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:        "bad-provider-test",
		Name:      "bad-provider-test",
		Archetype: "test-agent",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	payload := `{"provider": "nonexistent-provider"}`
	req, _ := http.NewRequest(http.MethodPatch, baseURL+"/api/agents/bad-provider-test/model", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH model: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for unknown provider", resp.StatusCode)
	}
}
